package org

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"google.golang.org/api/essentialcontacts/v1"
	"google.golang.org/api/option"
)

// recordingReader answers how many Essential Contacts the organization has, or refuses as
// the API does; it records each read, with the project it is billed to, and each close.
type recordingReader struct {
	contacts int
	err      error
	calls    *[]string
}

func (r *recordingReader) OrganizationContacts(_ context.Context, organizationID, billedTo string) (int, error) {
	*r.calls = append(*r.calls, "read organizations/"+organizationID+" billed to "+billedTo)

	return r.contacts, r.err
}

func (r *recordingReader) Close() error {
	*r.calls = append(*r.calls, "close")

	return nil
}

// TestContactsNotice: the notice reads the root organization's Essential Contacts, billed
// to the root project, and says what it found in one line: a notice when there is none, a
// count when there are some, and why when the read could not be made. A hosting
// organization's placement, or one without an organization, reads nothing and says
// nothing; one that does not record the root project yet says so and reads nothing.
func TestContactsNotice(t *testing.T) {
	t.Parallel()

	const notRead = "The organization's Essential Contacts were not read (%s): the read is billed to the root project imr-root-gbl-core-54b1, where the apply enables the Essential Contacts API. To look yourself, as an Organization Administrator: the Google Cloud console, IAM & Admin, Essential Contacts, with the organization selected. Nothing waits on it.\n"
	tests := []struct {
		name string
		// arrange changes the root organization's placement; reader is the reader the
		// opener answers, openErr the opener's failure; noOpener passes no opener at all.
		arrange   func(p *Placement)
		reader    recordingReader
		openErr   error
		noOpener  bool
		wantOut   string
		wantCalls []string
	}{
		{
			name:    "a hosting organization reads nothing",
			arrange: func(p *Placement) { p.Kind = "" },
		},
		{
			name:    "a placement without an organization reads nothing",
			arrange: func(p *Placement) { p.OrganizationID = "" },
		},
		{
			name:    "the root project is not recorded yet",
			arrange: func(p *Placement) { p.ProjectNumbers = nil },
			wantOut: "The organization's Essential Contacts were not read: the read is billed to the root project, which placement.json does not record yet. bedrock org bootstrap reads them at its end.\n",
		},
		{
			name:     "no reader is wired",
			noOpener: true,
			wantOut:  fmt.Sprintf(notRead, "no contact reader is wired"),
		},
		{
			name:      "the reader cannot be opened",
			openErr:   errors.Wrap(errors.New("google: could not find default credentials"), "essentialcontacts.NewService()"),
			wantOut:   fmt.Sprintf(notRead, "google: could not find default credentials"),
			wantCalls: []string{"open"},
		},
		{
			name:      "the read is refused",
			reader:    recordingReader{err: errors.Wrap(errors.New("googleapi: Error 403: Essential Contacts API has not been used in project imr-root-gbl-core-54b1 before or it is disabled., accessNotConfigured"), "essentialcontacts.OrganizationsContactsListCall.Pages(): organizations/123456789012")},
			wantOut:   fmt.Sprintf(notRead, "googleapi: Error 403: Essential Contacts API has not been used in project imr-root-gbl-core-54b1 before or it is disabled., accessNotConfigured"),
			wantCalls: []string{"open", "read organizations/123456789012 billed to imr-root-gbl-core-54b1", "close"},
		},
		{
			name:      "no contact: the notice",
			wantOut:   "Notice: the organization 123456789012 has no Essential Contact, the address Google sends its notices about the organization to (security, billing, legal, suspension). An Organization Administrator adds one: README.md, \"Bootstrapped by one command\", step 2. Nothing waits on it.\n",
			wantCalls: []string{"open", "read organizations/123456789012 billed to imr-root-gbl-core-54b1", "close"},
		},
		{
			name:      "one contact",
			reader:    recordingReader{contacts: 1},
			wantOut:   "The organization 123456789012 has 1 Essential Contact, where Google sends its notices about the organization.\n",
			wantCalls: []string{"open", "read organizations/123456789012 billed to imr-root-gbl-core-54b1", "close"},
		},
		{
			name:      "three contacts",
			reader:    recordingReader{contacts: 3},
			wantOut:   "The organization 123456789012 has 3 Essential Contacts, where Google sends its notices about the organization.\n",
			wantCalls: []string{"open", "read organizations/123456789012 billed to imr-root-gbl-core-54b1", "close"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := &Placement{
				Prefix: "imr", Kind: RootKind, OrganizationID: "123456789012",
				Projects: map[string]string{RootProjectKey: "imr-root-gbl-core-54b1"}, ProjectNumbers: map[string]string{RootProjectKey: "100000000001"},
			}
			if tt.arrange != nil {
				tt.arrange(p)
			}
			var calls []string
			reader := tt.reader
			reader.calls = &calls
			open := func(context.Context) (ContactReader, error) {
				calls = append(calls, "open")
				if tt.openErr != nil {
					return nil, tt.openErr
				}

				return &reader, nil
			}
			if tt.noOpener {
				open = nil
			}
			var out bytes.Buffer
			ContactsNotice(context.Background(), p, open, &out)
			if out.String() != tt.wantOut {
				t.Errorf("ContactsNotice() printed\n%q\nwant\n%q", out.String(), tt.wantOut)
			}
			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("calls %q, want %q", calls, tt.wantCalls)
			}
		})
	}
}

// TestNewContactReaderBillsTheReadToTheProjectNamed: NewContactReader opens the Essential
// Contacts service with no option, so with the process's default credentials, and its
// read lists the organization's contacts page by page, adding up every page, each request
// carrying the project named in the header that names a call's quota project. The
// service's constructor is the package's variable, which holds a function here that
// records the options it is called with and opens the service at a server of the test's
// own; the server answers the list in two pages.
func TestNewContactReaderBillsTheReadToTheProjectNamed(t *testing.T) {
	// The constructor swapped below is the package's and the variable the process's, so
	// the test runs alone: t.Setenv forbids t.Parallel.
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "no-credentials.json"))

	type list struct {
		path, billedTo, pageToken string
	}
	var (
		mu    sync.Mutex
		lists []list
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		token := r.URL.Query().Get("pageToken")
		lists = append(lists, list{path: r.URL.Path, billedTo: r.Header.Get("X-Goog-User-Project"), pageToken: token})
		page := map[string]any{
			"contacts": []map[string]any{
				{"name": "organizations/123456789012/contacts/1", "email": "security@imp.example"},
				{"name": "organizations/123456789012/contacts/2", "email": "billing@imp.example"},
			},
			"nextPageToken": "page-2",
		}
		if token == "page-2" {
			page = map[string]any{"contacts": []map[string]any{{"name": "organizations/123456789012/contacts/3", "email": "legal@imp.example"}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(page)
	}))
	t.Cleanup(srv.Close)

	library := newContactsService
	var opened [][]option.ClientOption
	newContactsService = func(ctx context.Context, opts ...option.ClientOption) (*essentialcontacts.Service, error) {
		opened = append(opened, opts)

		return library(ctx, option.WithEndpoint(srv.URL), option.WithoutAuthentication(), option.WithHTTPClient(srv.Client()))
	}
	t.Cleanup(func() {
		newContactsService = library
	})

	reader, err := NewContactReader(t.Context())
	if err != nil {
		t.Fatalf("NewContactReader() = %v", err)
	}
	t.Cleanup(func() {
		_ = reader.Close()
	})
	if diff := cmp.Diff([][]option.ClientOption{nil}, opened, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("NewContactReader() opened the Essential Contacts service other than once, with no option (-want +got):\n%s", diff)
	}
	contacts, err := reader.OrganizationContacts(t.Context(), "123456789012", "imr-root-gbl-core-54b1")
	if err != nil || contacts != 3 {
		t.Errorf("OrganizationContacts() = %d, %v, want 3 across the two pages", contacts, err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []list{
		{path: "/v1/organizations/123456789012/contacts", billedTo: "imr-root-gbl-core-54b1"},
		{path: "/v1/organizations/123456789012/contacts", billedTo: "imr-root-gbl-core-54b1", pageToken: "page-2"},
	}
	if diff := cmp.Diff(want, lists, cmp.AllowUnexported(list{})); diff != "" {
		t.Errorf("the read arrived other than in two pages, each billed to the project named (-want +got):\n%s", diff)
	}
}
