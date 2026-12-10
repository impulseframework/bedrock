// contacts.go reads how many Essential Contacts the Google Cloud organization has, for
// the notice bedrock org preflight and bedrock org bootstrap print when it has none:
// Google sends its notices about the organization and everything under it (security,
// billing, legal, suspension) to those addresses. It reads and never writes: an
// Organization Administrator adds the contact by hand (README.md, "Bootstrapped by one
// command", step 2), and bedrock writes no contact and no policy on the organization.

package org

import (
	"context"
	"fmt"
	"io"

	"github.com/go-playground/errors/v5"
	"google.golang.org/api/essentialcontacts/v1"
	"google.golang.org/api/option"
)

// ContactReader reads the Essential Contacts set on an organization. NewContactReader is
// the real one, over the Essential Contacts API; tests pass a fake.
type ContactReader interface {
	// OrganizationContacts is the number of Essential Contacts set on the organization
	// itself (its numeric id).
	OrganizationContacts(ctx context.Context, organizationID string) (int, error)
	// Close releases the connection.
	Close() error
}

// ContactReaderFunc opens a ContactReader whose reads are billed to the project.
type ContactReaderFunc func(ctx context.Context, project string) (ContactReader, error)

// contactReader is the ContactReader over the Essential Contacts API.
type contactReader struct {
	service *essentialcontacts.Service
}

// newContactsService is the Essential Contacts service's constructor, as NewContactReader
// calls it: Google's own, which nothing but a test assigns. NewContactReader opens with
// the process's default credentials, which a test has none of: a test of it puts a
// function in the constructor's place that records the options it is called with, and
// opens the service at a server of the test's own.
var newContactsService = essentialcontacts.NewService

// NewContactReader opens the Essential Contacts client with Application Default
// Credentials, billing its reads to the project (the quota project): the root project,
// where the apply enables the API. The project is the client's, not a header on the call:
// Google's client sets that header on every request from its own quota project, which
// without this option is the one the environment or the credentials file names, over
// whatever the call set. Without credentials the open fails and says so.
func NewContactReader(ctx context.Context, project string) (ContactReader, error) {
	service, err := newContactsService(ctx, option.WithQuotaProject(project))
	if err != nil {
		return nil, errors.Wrap(err, "essentialcontacts.NewService()")
	}

	return &contactReader{service: service}, nil
}

// OrganizationContacts lists the organization's contacts page by page and adds them up,
// each request billed to the project the reader was opened with.
func (c *contactReader) OrganizationContacts(ctx context.Context, organizationID string) (int, error) {
	call := c.service.Organizations.Contacts.List("organizations/" + organizationID)
	contacts := 0
	err := call.Pages(ctx, func(resp *essentialcontacts.GoogleCloudEssentialcontactsV1ListContactsResponse) error {
		contacts += len(resp.Contacts)

		return nil
	})
	if err != nil {
		return 0, errors.Wrapf(err, "essentialcontacts.OrganizationsContactsListCall.Pages(): organizations/%s", organizationID)
	}

	return contacts, nil
}

// Close releases nothing: the REST client holds no connection of its own.
func (*contactReader) Close() error {
	return nil
}

// ContactsNotice reads how many Essential Contacts a root organization's Google Cloud
// organization has, and says so in one line: with none, a notice that names the README
// step an Organization Administrator follows to add one. It is a notice, not a check: it
// answers nothing and stops nothing, and a read that could not be made is one line too.
// The read is billed to the root project, so it is made once the placement records the
// project's number (a first bootstrap reads at its end, after making it). A hosting
// organization's placement, or one without an organization, reads and says nothing.
func ContactsNotice(ctx context.Context, p *Placement, open ContactReaderFunc, w io.Writer) {
	if !p.IsRoot() || p.OrganizationID == "" {
		return
	}
	if p.ProjectNumbers[RootProjectKey] == "" {
		fmt.Fprintln(w, "The organization's Essential Contacts were not read: the read is billed to the root project, which placement.json does not record yet. bedrock org bootstrap reads them at its end.")

		return
	}
	project := p.Projects[RootProjectKey]
	if open == nil {
		contactsNotRead(w, "no contact reader is wired", project)

		return
	}
	reader, err := open(ctx, project)
	if err != nil {
		contactsNotRead(w, errors.Cause(err), project)

		return
	}
	defer reader.Close()
	contacts, err := reader.OrganizationContacts(ctx, p.OrganizationID)
	switch {
	case err != nil:
		contactsNotRead(w, errors.Cause(err), project)
	case contacts == 0:
		fmt.Fprintf(w, "Notice: the organization %s has no Essential Contact, the address Google sends its notices about the organization to (security, billing, legal, suspension). An Organization Administrator adds one: README.md, \"Bootstrapped by one command\", step 2. Nothing waits on it.\n", p.OrganizationID)
	case contacts == 1:
		fmt.Fprintf(w, "The organization %s has 1 Essential Contact, where Google sends its notices about the organization.\n", p.OrganizationID)
	default:
		fmt.Fprintf(w, "The organization %s has %d Essential Contacts, where Google sends its notices about the organization.\n", p.OrganizationID, contacts)
	}
}

// contactsNotRead says the organization's Essential Contacts were not read, why, and
// where to look instead.
func contactsNotRead(w io.Writer, cause any, project string) {
	fmt.Fprintf(w, "The organization's Essential Contacts were not read (%v): the read is billed to the root project %s, where the apply enables the Essential Contacts API. To look yourself, as an Organization Administrator: the Google Cloud console, IAM & Admin, Essential Contacts, with the organization selected. Nothing waits on it.\n", cause, project)
}
