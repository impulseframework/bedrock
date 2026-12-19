package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/bedrock/internal/create"
	"github.com/impulseframework/bedrock/internal/create/createtest"
	"github.com/impulseframework/bedrock/internal/deploy"
	"github.com/impulseframework/bedrock/internal/derive"
	"github.com/impulseframework/bedrock/internal/domain"
	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/github/githubtest"
	"github.com/impulseframework/bedrock/internal/org"
	"github.com/impulseframework/bedrock/internal/release"
	rootorg "github.com/impulseframework/bedrock/internal/root"
	"github.com/impulseframework/bedrock/internal/root/roottest"
)

const orgFixture = "../org/testdata/imp"

// orgOrganization is the fixture's GitHub organization, which an application's module
// path must name for register to read its repository from it.
const orgOrganization = "imp-example"

// appCheckout makes an application checkout for register: a directory whose go.mod
// names the module github.com/<organization>/<repository>, or no go.mod for an empty
// module path.
func appCheckout(t *testing.T, module string) string {
	t.Helper()

	dir := t.TempDir()
	if module == "" {
		return dir
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+module+"\n\ngo 1.26\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

// orgRepo copies the fixture organization's placement into a temporary directory,
// without its bedrock pin.
func orgRepo(t *testing.T) string {
	t.Helper()

	return fixtureRepo(t, orgFixture)
}

// fixtureRepo copies a fixture organization's placement into a temporary directory,
// without its bedrock pin: the commands refuse a placement pinned to another bedrock
// than the one running, and the tests run as the head commit.
func fixtureRepo(t *testing.T, fixture string) string {
	t.Helper()

	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join(fixture, "placement.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "placement.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	editPlacement(t, dir, func(p *org.Placement) {
		p.BedrockVersion, p.BedrockSHA256 = "", ""
	})

	return dir
}

// editPlacement changes the organization's placement in the directory.
func editPlacement(t *testing.T, dir string, edit func(p *org.Placement)) {
	t.Helper()

	file := filepath.Join(dir, "placement.json")
	p, err := org.ReadPlacement(file)
	if err != nil {
		t.Fatal(err)
	}
	edit(p)
	if err := p.Write(file); err != nil {
		t.Fatal(err)
	}
}

// orgDeps are the org commands' seams in tests: no cloud client answers, the owner and
// API key reports run without credentials, and the running bedrock is a commit installed
// with go install, which an application's first placement can pin.
func orgDeps(dir string) deps {
	return deps{domains: noCloudDomains, secrets: noSecretManager, projects: noProjects, org: &orgClients{policies: noPolicies, keys: noKeys, registrations: noRegistrations, permissions: noPermissions, contacts: noContacts}, cwd: dir, interactive: never, version: installedHead}
}

// installedHead is the running bedrock as go install builds the head commit.
func installedHead() build {
	return build{version: headVersion, kind: buildInstalled}
}

// noPolicies refuses to open an IAM policy reader, as a run without Google credentials.
func noPolicies(context.Context) (org.PolicyReader, error) {
	return nil, errors.New("no Google credentials in this test")
}

// noKeys refuses to open an API key lister, as a run without Google credentials.
func noKeys(context.Context, string) (org.KeyLister, error) {
	return nil, errors.New("no Google credentials in this test")
}

// noRegistrations refuses to open a Cloud Domains registration reader, as a run without
// Google credentials.
func noRegistrations(context.Context, string) (domain.RegistrationReader, error) {
	return nil, errors.New("no Google credentials in this test")
}

// noPermissions refuses to open a permission tester, as a run without Google credentials.
func noPermissions(context.Context) (org.PermissionTester, error) {
	return nil, errors.New("no Google credentials in this test")
}

// noContacts refuses to open an Essential Contacts reader, as a run without Google
// credentials.
func noContacts(context.Context, string) (org.ContactReader, error) {
	return nil, errors.New("no Google credentials in this test")
}

// runOrg runs an org command over the test seams and returns its exit code and output.
func runOrg(t *testing.T, args ...string) (code int, out string) {
	t.Helper()

	out, err := execute(orgDeps(""), "", args...)
	if err != nil {
		var exit exitError
		if !asExit(err, &exit) {
			t.Fatalf("Execute(%v) error = %v", args, err)
		}
		code = exit.code
	}

	return code, out
}

// unauthorizeConnection clears the two Cloud Build values the fixture placement
// records, as a placement stands before the browser step in the boot project.
func unauthorizeConnection(t *testing.T, dir string) {
	t.Helper()

	editPlacement(t, dir, func(p *org.Placement) {
		p.CloudBuildInstallationID, p.CloudBuildTokenSecretVersion = "", ""
	})
}

// fakePolicyReader answers every project's and folder's IAM policy from one map each; a
// project or folder it lacks has no bindings. The organization's folder is found when
// folder names it, with children listed under it.
type fakePolicyReader struct {
	byProject map[string][]org.Binding
	byFolder  map[string][]org.Binding
	folder    string
	children  []org.Folder
}

func (f *fakePolicyReader) ProjectPolicy(_ context.Context, project string) ([]org.Binding, error) {
	return f.byProject[project], nil
}

func (f *fakePolicyReader) OrganizationFolder(context.Context, string, string) (string, error) {
	return f.folder, nil
}

func (f *fakePolicyReader) ChildFolders(context.Context, string) ([]org.Folder, error) {
	return f.children, nil
}

func (f *fakePolicyReader) FolderPolicy(_ context.Context, folder string) ([]org.Binding, error) {
	return f.byFolder[folder], nil
}

func (*fakePolicyReader) Close() error {
	return nil
}

// TestOrgCheckLeftovers: org check lists each grant a hand apply left a person
// with, with its place: a person's Owner on a project, a person's Folder Admin or Folder
// Editor on a folder under the organization's, and every role the break-glass account
// holds on the organization's folder but Folder Admin, the one it keeps. It says what it
// does when it has no credentials or the seed has not made the folder yet; none of it
// fails the check.
func TestOrgCheckLeftovers(t *testing.T) {
	t.Parallel()

	const (
		tst       = "imp-tst-gbl-core-1a2b"
		account   = "user:seed@imp.example"
		trimmed   = `; it is temporary, removed once the apply trigger applies the layers (0-bootstrap/README.md, "Recovery, by hand").`
		organized = "111111111111"
		terraform = "222222222222"
	)
	tests := []struct {
		name     string
		policies org.PolicyReaderFunc
		wantOut  []string
		absent   []string
	}{
		{
			name: "each leftover grant is reported with its place; a service account and the kept Folder Admin are not",
			policies: func(context.Context) (org.PolicyReader, error) {
				return &fakePolicyReader{
					byProject: map[string][]org.Binding{
						tst: {{Role: "roles/owner", Members: []string{account, "serviceAccount:imp-tst-gbl-tofu@imp-tst-gbl-core-1a2b.iam.gserviceaccount.com"}}},
					},
					folder: organized,
					byFolder: map[string][]org.Binding{
						organized: {
							{Role: "roles/resourcemanager.folderAdmin", Members: []string{account}},
							{Role: "roles/resourcemanager.projectCreator", Members: []string{account}},
						},
						terraform: {
							{Role: "roles/resourcemanager.folderAdmin", Members: []string{account}},
							{Role: "roles/resourcemanager.folderEditor", Members: []string{account}},
						},
					},
					children: []org.Folder{{ID: terraform, Name: "terraform"}},
				}, nil
			},
			wantOut: []string{
				"project tst (" + tst + "): " + account + " holds roles/owner, the creator's grant from an apply by hand" + trimmed,
				"folder imp (" + organized + "): " + account + " holds roles/resourcemanager.projectCreator, a grant for a hand apply of 1-org" + trimmed,
				"folder terraform (" + terraform + "): " + account + " holds roles/resourcemanager.folderAdmin, the creator's grant from an apply by hand" + trimmed,
				"folder terraform (" + terraform + "): " + account + " holds roles/resourcemanager.folderEditor, the creator's grant from an apply by hand" + trimmed,
				"owned file(s) match the placement",
			},
			absent: []string{
				"folder imp (" + organized + "): " + account + " holds roles/resourcemanager.folderAdmin",
				"serviceAccount:imp-tst-gbl-tofu",
				"No grant of a hand apply is left",
			},
		},
		{
			name: "a principal outside the organization on its folder is listed as such; its own identities are not",
			policies: func(context.Context) (org.PolicyReader, error) {
				return &fakePolicyReader{
					folder: organized,
					byFolder: map[string][]org.Binding{organized: {
						{Role: "roles/resourcemanager.folderAdmin", Members: []string{account, "serviceAccount:imp-boot-gbl-tofu@imp-boot-gbl-core-a1b2.iam.gserviceaccount.com"}},
						{Role: "roles/resourcemanager.projectCreator", Members: []string{"serviceAccount:imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com"}},
					}},
				}, nil
			},
			wantOut: []string{
				"folder imp (" + organized + "): serviceAccount:imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com holds roles/resourcemanager.projectCreator, and is outside this organization (not the break-glass account, not an identity in one of its projects); nothing of the organization's grants to an outsider on its folder, and a root organization's creating identity takes its own grants off at the creation's end, so this one is to remove, or to explain in JOURNAL.md.",
				"owned file(s) match the placement",
			},
			absent: []string{"imp-boot-gbl-tofu", "No grant of a hand apply is left", "it is temporary"},
		},
		{
			name: "nothing left but the kept Folder Admin",
			policies: func(context.Context) (org.PolicyReader, error) {
				return &fakePolicyReader{
					folder:   organized,
					byFolder: map[string][]org.Binding{organized: {{Role: "roles/resourcemanager.folderAdmin", Members: []string{account}}}},
				}, nil
			},
			wantOut: []string{
				"No grant of a hand apply is left: nobody holds roles/owner on a project, nobody Folder Admin or Folder Editor on a folder under the organization's, the break-glass account holds nothing on a project or a folder here beyond the roles it keeps (Folder Admin on the organization's folder and, in a root organization, BigQuery Admin and Service Usage Consumer on the root project), and nothing on the organization's folder is granted to a principal outside the organization.",
				"owned file(s) match the placement",
			},
			absent: []string{"Leftover grants not checked"},
		},
		{
			name: "before the creation there is no folder to read",
			policies: func(context.Context) (org.PolicyReader, error) {
				return &fakePolicyReader{}, nil
			},
			wantOut: []string{
				"Leftover grants not checked on the folders: no folder named imp under organization 123456789012 (the creation makes it).",
				"owned file(s) match the placement",
			},
		},
		{
			name:     "without credentials the check says what it would do",
			policies: noPolicies,
			wantOut: []string{
				"Leftover grants not checked (no Google credentials in this test): org check lists each grant a hand apply left a person with (a person's roles/owner on a project, a person's Folder Admin or Folder Editor on a folder under the organization's, and the break-glass account's roles beyond the ones it keeps: Folder Admin on the organization's folder and, in a root organization, BigQuery Admin and Service Usage Consumer on the root project) and each grant on the organization's folder to a principal outside the organization (neither the break-glass account nor an identity in one of its projects), when it runs with Google credentials that read the projects' and folders' IAM policies (gcloud auth application-default login).",
				"owned file(s) match the placement",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			d := orgDeps(dir)
			d.org = &orgClients{policies: tt.policies, keys: noKeys, permissions: noPermissions}
			out, err := execute(d, "", "org", "check", "--dir", dir)
			if err != nil {
				t.Fatalf("Execute() error = %v; output:\n%s", err, out)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(out, absent) {
					t.Errorf("output carries %q:\n%s", absent, out)
				}
			}
		})
	}
}

// fakeKeyLister answers the API keys of the one project it was opened for from one map;
// a project the map lacks has none, and a list of any other project is refused, as one
// lister shared between projects would be.
type fakeKeyLister struct {
	project   string
	byProject map[string][]org.APIKey
}

func (f *fakeKeyLister) ProjectKeys(_ context.Context, project string) ([]org.APIKey, error) {
	if project != f.project {
		return nil, errors.Newf("the lister opened for %s was asked for the keys of %s", f.project, project)
	}

	return f.byProject[project], nil
}

func (*fakeKeyLister) Close() error {
	return nil
}

// TestOrgCheckAPIKeys: org check lists each API key in an environment project that
// carries no API restriction, with the project and what to do (Firebase's browser key is
// bedrock org apply's to restrict; any other key is a person's), names none when every
// key is restricted or there are none, and says what it does when it has no credentials;
// none of it fails the check. It opens a lister for each environment project the
// placement records, with that project, and lists that project's keys through it alone.
func TestOrgCheckAPIKeys(t *testing.T) {
	t.Parallel()

	const (
		tst = "imp-tst-gbl-core-1a2b"
		prd = "imp-prd-gbl-core-5e6f"
	)
	lister := func(byProject map[string][]org.APIKey) org.KeyListerFunc {
		return func(_ context.Context, project string) (org.KeyLister, error) {
			return &fakeKeyLister{project: project, byProject: byProject}, nil
		}
	}
	tests := []struct {
		name    string
		keys    org.KeyListerFunc
		wantOut []string
		absent  []string
		// firstOnly is set where the first open fails: no later project is opened.
		firstOnly bool
	}{
		{
			name: "the browser key restricted to the sign-in APIs",
			keys: lister(map[string][]org.APIKey{tst: {{Name: "projects/" + tst + "/locations/global/keys/0f1e", DisplayName: org.FirebaseBrowserKey, APITargets: org.SignInAPIs}}}),
			wantOut: []string{
				"Every API key in the environment projects carries an API restriction.",
				"owned file(s) match the placement",
			},
			absent: []string{"carries no API restriction, so"},
		},
		{
			name: "the browser key unrestricted",
			keys: lister(map[string][]org.APIKey{prd: {{Name: "projects/" + prd + "/locations/global/keys/0f1e", DisplayName: org.FirebaseBrowserKey}}}),
			wantOut: []string{
				`prd (imp-prd-gbl-core-5e6f): the API key "Browser key (auto created by Firebase)" (projects/imp-prd-gbl-core-5e6f/locations/global/keys/0f1e) carries no API restriction, so it answers every API in the project that accepts an API key; bedrock org apply restricts it to identitytoolkit.googleapis.com and securetoken.googleapis.com after each apply of 2-env: start the apply trigger for that environment (gcloud builds triggers run imp-boot-uc1-layers-apply --region=us-central1 --project=imp-boot-gbl-core-a1b2 --branch=master --substitutions=_LAYER=2-env,_ENVIRONMENT=prd) to restrict it now (2-env/README.md, Identity Platform).`,
				"owned file(s) match the placement",
			},
			absent: []string{"Every API key in the environment projects carries an API restriction."},
		},
		{
			name: "another key unrestricted",
			keys: lister(map[string][]org.APIKey{tst: {{Name: "projects/" + tst + "/locations/global/keys/9a8b", DisplayName: "a key made by hand"}}}),
			wantOut: []string{
				`tst (imp-tst-gbl-core-1a2b): the API key "a key made by hand" (projects/imp-tst-gbl-core-1a2b/locations/global/keys/9a8b) carries no API restriction, so it answers every API in the project that accepts an API key; no layer declares it: restrict it to the APIs it is for, or delete it.`,
				"owned file(s) match the placement",
			},
		},
		{
			name:    "no keys",
			keys:    lister(nil),
			wantOut: []string{"Every API key in the environment projects carries an API restriction.", "owned file(s) match the placement"},
		},
		{
			name: "without credentials the check says what it would do",
			keys: noKeys,
			wantOut: []string{
				"API keys not checked (no Google credentials in this test): org check lists each API key in an environment project that carries no API restriction, when it runs with Google credentials that list the projects' API keys (gcloud auth application-default login).",
				"owned file(s) match the placement",
			},
			firstOnly: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			p, err := org.ReadPlacement(filepath.Join(dir, "placement.json"))
			if err != nil {
				t.Fatal(err)
			}
			want := []string{p.Projects["tst"], p.Projects["stg"], p.Projects["prd"]}
			if tt.firstOnly {
				want = want[:1]
			}
			var opened []string
			keys := func(ctx context.Context, project string) (org.KeyLister, error) {
				opened = append(opened, project)

				return tt.keys(ctx, project)
			}
			d := orgDeps(dir)
			d.org = &orgClients{policies: noPolicies, keys: keys, permissions: noPermissions}
			out, err := execute(d, "", "org", "check", "--dir", dir)
			if err != nil {
				t.Fatalf("Execute() error = %v; output:\n%s", err, out)
			}
			if !slices.Equal(opened, want) {
				t.Errorf("org check opened API key listers for %v, want one for each environment project, in order: %v", opened, want)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			for _, a := range tt.absent {
				if strings.Contains(out, a) {
					t.Errorf("output carries %q:\n%s", a, out)
				}
			}
		})
	}
}

// fakeRegistrationReader answers every registration from one map; a domain it lacks is not
// registered.
type fakeRegistrationReader struct {
	byDomain map[string]domain.RegistrationStatus
}

func (f *fakeRegistrationReader) Registration(_ context.Context, _, name string) (*domain.RegistrationStatus, error) {
	s, ok := f.byDomain[name]
	if !ok {
		return &domain.RegistrationStatus{Domain: name}, nil
	}
	s.Domain, s.Found = name, true

	return &s, nil
}

func (*fakeRegistrationReader) Close() error {
	return nil
}

// TestOrgCheckRegistrations: org check reports, before anything else, each domain 2-net
// registers as Cloud Domains holds it in the network project, a registrant mailbox waiting
// on its verification first; it says so when 2-net registers none, and says what it does
// when it cannot reach Cloud Domains; none of it fails the check.
func TestOrgCheckRegistrations(t *testing.T) {
	t.Parallel()

	const registrations = "registrant_contact = {\n  email = \"hostmaster@imp.example\"\n}\n\nregistrations = {\n  \"imp.app\" = {\n    yearly_price_usd = 14\n    notices          = [\"HSTS_PRELOADED\"]\n  }\n  \"imp.dev\" = {\n    yearly_price_usd = 12\n    notices          = [\"HSTS_PRELOADED\"]\n  }\n}\n"
	created := time.Now().Add(-48 * time.Hour)
	expires := time.Now().Add(365 * 24 * time.Hour)
	reader := func(byDomain map[string]domain.RegistrationStatus) domain.RegistrationReaderFunc {
		return func(_ context.Context, project string) (domain.RegistrationReader, error) {
			if project != "imp-net-gbl-core-9c0d" {
				return nil, errors.Newf("opened for %s, not the network project", project)
			}

			return &fakeRegistrationReader{byDomain: byDomain}, nil
		}
	}
	tests := []struct {
		name          string
		registrations string
		reader        domain.RegistrationReaderFunc
		// wantFirst is the output's first line; wantOut are lines it holds anywhere.
		wantFirst string
		wantOut   []string
	}{
		{
			name:          "an unverified registrant mailbox comes before anything else",
			registrations: registrations,
			reader: reader(map[string]domain.RegistrationStatus{
				"imp.app": {State: "ACTIVE", Created: created, Expires: expires},
				"imp.dev": {State: "ACTIVE", Created: created, Expires: expires, Issues: []string{domain.IssueUnverifiedEmail}},
			}),
			wantFirst: "In the registrant's mailbox (hostmaster@imp.example, registrant_contact.email in 2-net/terraform.tfvars): the registration of imp.dev waits on the registrar's verification mail; follow its link by " + created.Add(15*24*time.Hour).Format("2006-01-02") + ", fifteen days after the registration on " + created.Format("2006-01-02") + ", or the domain is suspended.",
			wantOut: []string{
				"imp.app: ACTIVE, expires on " + expires.Format("2006-01-02") + ".",
				"imp.dev: ACTIVE, expires on " + expires.Format("2006-01-02") + ".",
				"owned file(s) match the placement",
			},
		},
		{
			name:      "2-net registers none",
			reader:    noRegistrations,
			wantFirst: "No domain is registered through 2-net (registrations in 2-net/terraform.tfvars lists none).",
			wantOut:   []string{"owned file(s) match the placement"},
		},
		{
			name:          "Cloud Domains out of reach: the check says what it would do",
			registrations: registrations,
			reader:        noRegistrations,
			wantFirst:     "Registrations not checked (no Google credentials in this test): org check reports each domain 2-net registers (registrations in 2-net/terraform.tfvars), its state and expiry date, a registrant mailbox waiting on its verification first, when it runs with Google credentials that read the network project's Cloud Domains registrations (roles/domains.viewer; gcloud auth application-default login).",
			wantOut:       []string{"owned file(s) match the placement"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			if tt.registrations != "" {
				path := filepath.Join(dir, "2-net", "terraform.tfvars")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				data = bytes.Replace(data, []byte("registrations = {}\n"), []byte(tt.registrations), 1)
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			d := orgDeps(dir)
			d.org = &orgClients{policies: noPolicies, keys: noKeys, registrations: tt.reader, permissions: noPermissions}
			out, err := execute(d, "", "org", "check", "--dir", dir)
			if err != nil {
				t.Fatalf("Execute() error = %v; output:\n%s", err, out)
			}
			if first, _, _ := strings.Cut(out, "\n"); first != tt.wantFirst {
				t.Errorf("first line = %q, want %q", first, tt.wantFirst)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

// TestOrgCheckZoneReplacement: while zoneReplacement is set in the placement, org check
// names it and what is left to do, as information; the layers rendered with it match, so
// the check stays clean; without it nothing is said.
func TestOrgCheckZoneReplacement(t *testing.T) {
	t.Parallel()

	const notice = "zoneReplacement is set in placement.json: 2-net's apps zone and parked zones are rendered without prevent_destroy, so a plan may destroy them and create them again on other name servers. Make the change that recreates the zone (a new appsDomain, then bedrock org render), point what pointed at the old name servers at the new ones as bedrock domain check prints, then clear zoneReplacement and run bedrock org render to write the rule back; bedrock domain check says when the domain points at the zone (2-net/README.md, \"Making a zone again\").\n"
	tests := []struct {
		name            string
		zoneReplacement bool
		wantNotice      bool
	}{
		{name: "set: named, with what is left to do", zoneReplacement: true, wantNotice: true},
		{name: "not set: nothing said"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			path := filepath.Join(dir, "placement.json")
			p, err := org.ReadPlacement(path)
			if err != nil {
				t.Fatal(err)
			}
			p.ZoneReplacement = tt.zoneReplacement
			if err := p.Write(path); err != nil {
				t.Fatal(err)
			}
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			code, out := runOrg(t, "org", "check", "--dir", dir)
			if code != 0 {
				t.Fatalf("org check: exit %d, want 0:\n%s", code, out)
			}
			if strings.Contains(out, notice) != tt.wantNotice {
				t.Errorf("output carries the notice: %v, want %v:\n%s", !tt.wantNotice, tt.wantNotice, out)
			}
			if !strings.Contains(out, "owned file(s) match the placement") {
				t.Errorf("output lacks the match line:\n%s", out)
			}
		})
	}
}

// grantedTester holds every permission asked about except those it lacks.
type grantedTester struct {
	lacks []string
}

func (g grantedTester) held(permissions []string) []string {
	var held []string
	for _, p := range permissions {
		if !slices.Contains(g.lacks, p) {
			held = append(held, p)
		}
	}

	return held
}

func (g grantedTester) OrganizationPermissions(_ context.Context, _ string, permissions []string) ([]string, error) {
	return g.held(permissions), nil
}

func (g grantedTester) BillingAccountPermissions(_ context.Context, _ string, permissions []string) ([]string, error) {
	return g.held(permissions), nil
}

func (grantedTester) Close() error {
	return nil
}

// countedContacts answers how many Essential Contacts the organization has, and records
// each read with the project it was opened to bill.
type countedContacts struct {
	contacts int
	billedTo string
	calls    *[]string
}

func (c countedContacts) OrganizationContacts(_ context.Context, organizationID string) (int, error) {
	*c.calls = append(*c.calls, "read "+organizationID+" billed to "+c.billedTo)

	return c.contacts, nil
}

func (countedContacts) Close() error {
	return nil
}

// TestOrgPreflight: org preflight reads the organization and the billing account from
// the placement at the repository root, prints one line per role and exits 1 when a role
// is missing or the permissions could not be checked. When every role is held it reads
// the organization's Essential Contacts, billed to the root project, and prints a notice
// when there is none, a count when there are some, and why when the read was not made,
// exiting 0 all the same; when a role is missing or the check did not run it reads
// nothing.
func TestOrgPreflight(t *testing.T) {
	t.Parallel()

	held := func(context.Context) (org.PermissionTester, error) {
		return grantedTester{}, nil
	}
	const read = "read 123456789012 billed to imr-root-gbl-core-c3d4"
	tests := []struct {
		name        string
		permissions org.PermissionTesterFunc
		// contacts is how many Essential Contacts the organization has; unreadable makes
		// the reader refuse to open instead.
		contacts   int
		unreadable bool
		wantCode   int
		wantOut    []string
		wantAbsent []string
		// wantCalls are the opens of the contact reader and its reads.
		wantCalls []string
	}{
		{
			name:        "every role held",
			permissions: held,
			wantOut: []string{
				"Organization Administrator (roles/resourcemanager.organizationAdmin), on organization 123456789012: holds resourcemanager.organizations.getIamPolicy, resourcemanager.organizations.setIamPolicy",
				"Billing Account Administrator (roles/billing.admin), on billing account 012345-6789AB-CDEF01: holds billing.accounts.getIamPolicy, billing.accounts.setIamPolicy, billing.budgets.create, billing.budgets.list, billing.resourceAssociations.create",
				"These credentials hold every permission bedrock org bootstrap needs",
				"\nNotice: the organization 123456789012 has no Essential Contact, the address Google sends its notices about the organization to (security, billing, legal, suspension). An Organization Administrator adds one: README.md, \"Bootstrapped by one command\", step 2. Nothing waits on it.\n",
			},
			wantAbsent: []string{"Folder Creator ("},
			wantCalls:  []string{"open", read},
		},
		{
			name:        "every role held and two contacts",
			permissions: held,
			contacts:    2,
			wantOut:     []string{"\nThe organization 123456789012 has 2 Essential Contacts, where Google sends its notices about the organization.\n"},
			wantAbsent:  []string{"Notice:"},
			wantCalls:   []string{"open", read},
		},
		{
			name:        "every role held and the contacts not read",
			permissions: held,
			unreadable:  true,
			wantOut:     []string{"\nThe organization's Essential Contacts were not read (no Google credentials in this test): the read is billed to the root project imr-root-gbl-core-c3d4, where the apply enables the Essential Contacts API."},
			wantAbsent:  []string{"Notice:"},
		},
		{
			name: "a role missing exits 1",
			permissions: func(context.Context) (org.PermissionTester, error) {
				return grantedTester{lacks: []string{"resourcemanager.organizations.setIamPolicy"}}, nil
			},
			wantCode: 1,
			wantOut: []string{
				"Organization Administrator (roles/resourcemanager.organizationAdmin), on organization 123456789012: missing resourcemanager.organizations.setIamPolicy",
				"1 of 2 role(s) missing",
			},
			wantAbsent: []string{"Essential Contact"},
		},
		{
			name:        "no credentials exits 1 and says so",
			permissions: noPermissions,
			wantCode:    1,
			wantOut:     []string{"Permissions not checked (no Google credentials in this test): the preflight asks Google"},
			wantAbsent:  []string{"Essential Contact"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := rootRepo(t)
			d := orgDeps(dir)
			var calls []string
			contacts := func(_ context.Context, project string) (org.ContactReader, error) {
				calls = append(calls, "open")

				return countedContacts{contacts: tt.contacts, billedTo: project, calls: &calls}, nil
			}
			if tt.unreadable {
				contacts = noContacts
			}
			d.org = &orgClients{policies: noPolicies, keys: noKeys, permissions: tt.permissions, contacts: contacts}
			out, err := execute(d, "", "org", "preflight", "--dir", dir)
			code := 0
			if err != nil {
				var exit exitError
				if !asExit(err, &exit) {
					t.Fatalf("Execute() error = %v; output:\n%s", err, out)
				}
				code = exit.code
			}
			if code != tt.wantCode {
				t.Errorf("exit = %d, want %d; output:\n%s", code, tt.wantCode, out)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(out, absent) {
					t.Errorf("output shows %q:\n%s", absent, out)
				}
			}
			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("the contact reader: %q, want %q", calls, tt.wantCalls)
			}
		})
	}
}

// TestOrgPreflightHosting: a hosting organization has no preflight, since its root
// organization creates it; the command refuses with its kind named, before any
// permission is asked about.
func TestOrgPreflightHosting(t *testing.T) {
	t.Parallel()

	dir := orgRepo(t)
	d := orgDeps(dir)
	d.org = &orgClients{policies: noPolicies, keys: noKeys, permissions: func(context.Context) (org.PermissionTester, error) {
		t.Error("the permissions were asked about for a hosting organization")

		return grantedTester{}, nil
	}}
	_, err := execute(d, "", "org", "preflight", "--dir", dir)
	want := "the imp organization is a hosting organization (kind in placement.json, left out), which its root organization creates from its record as the creating identity bedrock org bootstrap granted: bedrock org preflight is a root organization's command, run in its repository; nothing is bootstrapped by hand for a hosting organization"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("org preflight error = %v, want %q", err, want)
	}
}

// TestOrgRegisterNeedsAuthorization: the first application is registered after the root
// organization's Cloud Build authorization is in the placement (the creation copies it), so
// register refuses while either connection value is unset, and changes nothing.
func TestOrgRegisterNeedsAuthorization(t *testing.T) {
	t.Parallel()

	dir := orgRepo(t)
	if code, out := runOrg(t, "org", "new", dir); code != 0 {
		t.Fatalf("org new: %d %s", code, out)
	}
	unauthorizeConnection(t, dir)
	_, err := execute(orgDeps(dir), "", "org", "register", "quill", "--dir", dir, appCheckout(t, "github.com/"+orgOrganization+"/quill"))
	want := `placement.json leaves cloudBuildInstallationId and cloudBuildTokenSecretVersion unset: the root organization's Cloud Build authorization, which the creation copies into this placement, comes before the first application (0-bootstrap/README.md, "Created by the root organization"); record both and register again`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Execute() error = %v, want %q", err, want)
	}
	placement, err := os.ReadFile(filepath.Join(dir, "placement.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(placement), `"quill"`) {
		t.Errorf("placement.json changed on a refusal:\n%s", placement)
	}
}

func TestOrgCommands(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		steps    func(t *testing.T, dir string) (code int, out string)
		wantCode int
		wantOut  []string
	}{
		{
			name: "new renders the layers and prints the hand steps",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()

				return runOrg(t, "org", "new", dir)
			},
			wantOut: []string{
				"Rendered the imp foundation", "68 owned file(s)", "seeded .gitignore, 0-bootstrap/terraform.tfvars",
				"A hosting organization is created by its root organization (imr, root.organization in\nplacement.json), from that organization's repository, by pull request; nothing here is seeded\nor applied by hand",
				"0. In the Workspace Admin console, before the record: one team group per environment, named\n     in placement.json (teamGroups",
				"its role groups, each in the Workspace whose people it holds: here\n     (<group prefix><role>@imp.example) for this organization's own people, and in a customer's own\n     Admin console, made by the customer, for a customer's people.",
				"Each is created with\n     \"Who can view members\" set so that its members can",
				"On GitHub, nothing: the organization imp-example, its Bot Account (imp-bot), the release, deployer\n     and infrastructure apps with their keys and the Cloud Build authorization are the root\n     organization's",
				"the root organization's root project imr-root-gbl-core-c3d4, one secret per app, and every run here reads\n     each secret's alias current",
				"1. In a terminal, in the root organization's repository: bedrock org create imp, which\n     writes the record (organizations/imp/placement.json)",
				"2. The merge, as the root organization's creating identity: the organization's folder at\n     the organization root (123456789012), the terraform folder under it, the boot project\n     imp-boot-gbl-core-<suffix>, the boot identity imp-boot-gbl-tofu with its roles on the\n     organization's folder and on the boot project, the break-glass account's (seed@imp.example) Folder Admin on it and the state\n     bucket imp-boot-gbl-state-<suffix>",
				"the repository imp-example/imp-impulse-infrastructure with the rendered\n     foundation as its first push",
				"bucket imp-boot-gbl-state-<suffix>; the organization's folder added to the folders the\n     root organization's spend budget counts, which that organization's apply keeps; the first",
				"and nobody applies by hand.\nFrom then on the two Cloud Build triggers in the boot project",
				"From then on the two Cloud Build triggers in the boot project (imp-boot-uc1-layers-plan and imp-boot-uc1-layers-apply)\napply every layer: a pull request plans the layers it touches as their plan identities and\nposts the plans on it",
				"bedrock org check lists\nany grant on the organization's folder to a principal outside the organization.",
				"Pinned bedrock " + headVersion + " in ",
				"\nAfter the first apply of 2-net: bedrock domain check prints what the apps domain, and each vanity domain, still needs, and where (for a vanity domain kept at its DNS provider, the records to add there).\n",
			},
		},
		{
			name: "check is clean after new, the triggers' file among the owned files and no workflow",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				if _, err := os.Stat(filepath.Join(dir, "0-bootstrap", "cloud-build.tf")); err != nil {
					t.Errorf("org new wrote no triggers: %v", err)
				}
				if _, err := os.Stat(filepath.Join(dir, ".github")); !os.IsNotExist(err) {
					t.Errorf("org new wrote a .github directory: %v", err)
				}

				return runOrg(t, "org", "check", "--dir", dir)
			},
			wantOut: []string{"68 owned file(s) match the placement"},
		},
		{
			name: "register adds an application, renders the values and prints the sequence",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				code, out := runOrg(t, "org", "register", "quill", "--dir", dir, appCheckout(t, "github.com/"+orgOrganization+"/quill-service"))
				placement, err := os.ReadFile(filepath.Join(dir, "placement.json"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(placement), "{\n      \"code\": \"quill\",\n      \"repository\": \"quill-service\"\n    }") {
					t.Errorf("placement.json lacks quill with its repository:\n%s", placement)
				}
				repositories, err := os.ReadFile(filepath.Join(dir, "1-org", "applications.auto.tfvars"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(repositories), "\n  quill  = \"quill-service\"\n}") {
					t.Errorf("1-org/applications.auto.tfvars lacks quill's repository:\n%s", repositories)
				}
				hosts, err := os.ReadFile(filepath.Join(dir, "2-net", "applications.auto.tfvars"))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(hosts), "quill") {
					t.Errorf("2-net/applications.auto.tfvars carries quill's hosts at its identities:\n%s", hosts)
				}
				if !strings.Contains(string(placement), "\"registration\": {\n    \"quill\": {\n      \"prd\": \"identities\",\n      \"stg\": \"identities\",\n      \"tst\": \"identities\"\n    }\n  }") {
					t.Errorf("placement.json does not record quill at its identities:\n%s", placement)
				}
				if code, out := runOrg(t, "org", "check", "--dir", dir); code != 0 {
					t.Errorf("org check after register: %d %s", code, out)
				}

				return code, out
			},
			wantOut: []string{
				"Registered quill-service under the code quill in", "at its identities, placed in tst, stg, prd; rendered", "1-org/public-invokers.auto.tfvars among them", "Register through the Cloud Build triggers, as pull requests into master",
				"1. This render, quill-service at its identities: its repository", "the same apply then runs 2-env\n     once more, each environment in order",
				"2. bedrock org register quill --next, then the pull request it renders: the public-invoker\n     tag (1-org), the registry grants (2-shr) and the database admins (2-spn)",
				"4. bedrock org register quill --next once more, then the pull request it renders: the\n     hostnames (2-net)",
				"\n  5. After 2-net's apply: bedrock domain check, which passes when the apps domain and each vanity domain resolve to their zones, or, for a vanity domain kept at its DNS provider, when the records it prints are there.\n",
			},
		},
		{
			name: "render says what the triggers still lack",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				path := filepath.Join(dir, "placement.json")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				edited := strings.Replace(string(data), `"projectNumbers": {"boot": "100000000001", "tst": "100000000002", "stg": "100000000003", "prd": "100000000004"},`, "", 1)
				edited = strings.Replace(edited, `    "boot": "imp-boot-gbl-core-a1b2",`, "", 1)
				if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}

				return runOrg(t, "org", "render", "--dir", dir)
			},
			wantOut: []string{"68 owned file(s) written", "The triggers cannot run every layer yet: record projects.boot in placement.json and run bedrock org render."},
		},
		{
			name: "render says what the triggers' runs still lack: the pin and the authorization",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				editPlacement(t, dir, func(p *org.Placement) {
					p.BedrockVersion, p.BedrockSHA256 = "", ""
					p.CloudBuildInstallationID, p.CloudBuildTokenSecretVersion = "", ""
				})

				return runOrg(t, "org", "render", "--dir", dir)
			},
			wantOut: []string{
				"placement.json pins no bedrock (bedrockVersion), and the triggers' runs fetch the pinned one: run bedrock upgrade in this repository, which records the pin and renders.\n",
				"0-bootstrap renders the Cloud Build connection and the triggers once placement.json records cloudBuildInstallationId and cloudBuildTokenSecretVersion, the root organization's Cloud Build authorization, which the creation copies from its placement (0-bootstrap/README.md, \"Created by the root organization\").\n",
			},
		},
		{
			name: "new says when the running bedrock cannot be pinned",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				d := orgDeps(dir)
				d.version = func() build {
					return build{version: develVersion, kind: buildDevel}
				}
				out, err := execute(d, "", "org", "new", dir)
				if err != nil {
					t.Fatalf("org new error = %v; output:\n%s", err, out)
				}

				return 0, out
			},
			wantOut: []string{"This bedrock is (devel), which no placement can pin: ", "placement.json pins no bedrock yet, and the triggers' runs need one; bedrock upgrade in the repository records a release or an installed commit and renders with it.\n"},
		},
		{
			name: "render refuses a placement pinned to another bedrock",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				editPlacement(t, dir, func(p *org.Placement) {
					p.BedrockVersion, p.BedrockSHA256 = "v0.5.0", strings.Repeat("0", 64)
				})
				_, err := execute(orgDeps(dir), "", "org", "render", "--dir", dir)
				if err == nil {
					t.Fatal("org render ran on a placement pinned to another bedrock")
				}

				return 0, err.Error()
			},
			wantOut: []string{"placement.json pins bedrock v0.5.0 and this is bedrock " + headVersion + ": install the pinned one (https://github.com/impulseframework/bedrock/releases/tag/v0.5.0) or move the pin (bedrock upgrade)"},
		},
		{
			name: "check reports a hand edit",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				path := filepath.Join(dir, "2-shr", "registry.tf")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append([]byte("# edited by hand\n"), data...), 0o600); err != nil {
					t.Fatal(err)
				}

				return runOrg(t, "org", "check", "--dir", dir)
			},
			wantCode: 1,
			wantOut:  []string{"2-shr/registry.tf: line 1 differs", "1 finding(s) against the 68 owned file(s) the placement renders"},
		},
		{
			name: "check reports a .tf file added by hand",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				if err := os.WriteFile(filepath.Join(dir, "2-env", "extra.tf"), []byte("# by hand\n"), 0o600); err != nil {
					t.Fatal(err)
				}

				return runOrg(t, "org", "check", "--dir", dir)
			},
			wantCode: 1,
			wantOut: []string{
				"2-env/extra.tf: not rendered by bedrock: every .tf file of a layer comes from the placement, and a file added by hand would run as the layer's identity; move what it declares into the placement, or remove it\n",
				"1 finding(s) against the 68 owned file(s) the placement renders\n",
			},
		},
		{
			name: "render keeps the seeded values",
			steps: func(t *testing.T, dir string) (int, string) {
				t.Helper()
				if code, out := runOrg(t, "org", "new", dir); code != 0 {
					t.Fatalf("org new: %d %s", code, out)
				}
				values := filepath.Join(dir, "2-spn", "terraform.tfvars")
				if err := os.WriteFile(values, []byte("processing_units = 200\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				code, out := runOrg(t, "org", "render", "--dir", dir)
				data, err := os.ReadFile(values)
				if err != nil {
					t.Fatal(err)
				}
				if string(data) != "processing_units = 200\n" {
					t.Errorf("render rewrote the seeded values: %q", data)
				}

				return code, out
			},
			wantOut: []string{"68 owned file(s) written"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			code, out := tt.steps(t, dir)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d:\n%s", code, tt.wantCode, out)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

// TestOrgRegisterPlacement: register makes the application's first placement from the
// organization's placement, the running bedrock and the checkout's module path, writing
// it into the checkout, and reads back through derive as render reads it; it refuses,
// changing nothing, a missing checkout, one whose module is not a repository of the
// organization, one that already holds a placement, an organization whose projects are
// not all recorded, and a bedrock no placement can pin.
func TestOrgRegisterPlacement(t *testing.T) {
	t.Parallel()

	src, sum := releaseServer(t)
	tests := []struct {
		name string
		// running is the bedrock running register; edit changes the organization's
		// placement before it; checkout is the second argument: "none" for none, "new"
		// for a checkout whose module names the organization's repository, "held" for one
		// already holding a placement, "absent" for a path that does not exist, "vanity"
		// for a module outside the organization, "nomod" for a checkout without a go.mod.
		running  build
		edit     func(p *org.Placement)
		checkout string
		wantPin  [2]string
		wantOut  []string
		wantErr  string
	}{
		{
			name:     "written into the checkout, pinned to an installed commit",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "new",
			wantPin:  [2]string{headVersion, ""},
			wantOut:  []string{"Wrote ", "quill-service's first placement, pinned to bedrock " + headVersion + ": commit it in the application's repository"},
		},
		{
			name:     "written into the checkout, pinned to a release with its checksum",
			running:  build{version: "v0.4.0", kind: buildStamped},
			checkout: "new",
			wantPin:  [2]string{"v0.4.0", sum},
			wantOut:  []string{"Wrote ", "quill-service's first placement, pinned to bedrock v0.4.0: commit it in the application's repository"},
		},
		{
			name:     "no checkout",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "none",
			wantErr:  "register quill needs the application's checkout as its second argument: its go.mod names the repository, and its first placement is written there",
		},
		{
			name:     "a checkout that holds a placement already",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "held",
			wantErr:  "exists: register writes an application's first placement and never overwrites one",
		},
		{
			name:     "a checkout that is not there",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "absent",
			wantErr:  "the second argument is the application's checkout, whose go.mod names its repository and where register writes its first placement (infrastructure/placement.json)",
		},
		{
			name:     "a checkout whose module is not a repository of the organization",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "vanity",
			wantErr:  `the module path "example.com/acme/quill" (`,
		},
		{
			name:     "a checkout without a go.mod",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "nomod",
			wantErr:  "no go.mod at",
		},
		{
			name:     "the environments' project numbers not recorded",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "new",
			edit: func(p *org.Placement) {
				p.ProjectNumbers = map[string]string{"boot": "100000000001", "tst": "100000000002"}
			},
			wantErr: "placement.json records no project id and number for stg and prd yet: record 1-org's project_ids and project_numbers outputs there (projects, projectNumbers)",
		},
		{
			name:     "no state bucket recorded",
			running:  build{version: headVersion, kind: buildInstalled},
			checkout: "new",
			edit: func(p *org.Placement) {
				p.StateBucket = ""
			},
			wantErr: "placement.json records no stateBucket yet",
		},
		{
			name:     "a build from a checkout",
			running:  build{version: headVersion + "+dirty", kind: buildCheckout},
			checkout: "new",
			wantErr:  "this bedrock is " + headVersion + "+dirty, which no placement can pin, and an application's first placement pins the bedrock that writes it: register with a released bedrock",
		},
		{
			name:     "a devel build",
			running:  build{version: develVersion, kind: buildDevel},
			checkout: "new",
			wantErr:  "this bedrock is (devel), which no placement can pin",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			editPlacement(t, dir, func(p *org.Placement) {
				p.BedrockVersion, p.BedrockSHA256 = "", ""
			})
			orgFile := filepath.Join(dir, "placement.json")
			if tt.edit != nil {
				p, err := org.ReadPlacement(orgFile)
				if err != nil {
					t.Fatal(err)
				}
				tt.edit(p)
				if err := p.Write(orgFile); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(orgFile)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"org", "register", "quill", "--dir", dir}
			var checkout string
			switch tt.checkout {
			case "new", "held":
				checkout = appCheckout(t, "github.com/"+orgOrganization+"/quill-service")
				args = append(args, checkout)
			case "vanity":
				checkout = appCheckout(t, "example.com/acme/quill")
				args = append(args, checkout)
			case "nomod":
				checkout = appCheckout(t, "")
				args = append(args, checkout)
			case "absent":
				checkout = filepath.Join(t.TempDir(), "quill")
				args = append(args, checkout)
			}
			if tt.checkout == "vanity" {
				tt.wantErr += filepath.Join(checkout, "go.mod") + ") is not a repository of the " + orgOrganization + " GitHub organization (github.com/" + orgOrganization + "/<repository>): a vanity import path is not supported"
			}
			held := []byte("{\"prefix\": \"mine\"}\n")
			if tt.checkout == "held" {
				if err := os.MkdirAll(filepath.Join(checkout, "infrastructure"), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(checkout, "infrastructure", "placement.json"), held, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			d := orgDeps(dir)
			d.version = func() build {
				return tt.running
			}
			d.releases = func() *release.Source {
				return src
			}
			out, err := execute(d, "", args...)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Execute() error = %v, wantErr %q; output:\n%s", err, tt.wantErr, out)
				}
				after, err := os.ReadFile(orgFile)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(before, after) {
					t.Errorf("placement.json changed on a refusal:\n%s", after)
				}
				if tt.checkout == "held" {
					if got, err := os.ReadFile(filepath.Join(checkout, "infrastructure", "placement.json")); err != nil || !bytes.Equal(got, held) {
						t.Errorf("the checkout's placement changed on a refusal: %s %v", got, err)
					}
				}

				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v; output:\n%s", err, out)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			p, err := derive.ReadPlacement(filepath.Join(checkout, "infrastructure", "placement.json"))
			if err != nil {
				t.Fatalf("derive.ReadPlacement() error = %v", err)
			}
			want := &derive.Placement{
				Prefix: "imp", Environments: []string{"tst", "stg", "prd"}, ProductionEnvironment: "prd",
				Regions:    []derive.Region{{Name: "us-central1", Code: "uc1"}, {Name: "us-west3", Code: "uw3"}},
				AppsDomain: "apps.imp.example", HostedDomain: "imp.example", StateBucket: "imp-boot-gbl-state-a1b2",
				PlaceholderImage: derive.PlaceholderImage, DefaultBranch: "master", Code: "quill", Repository: "quill-service", ReleaseApp: "imp-release",
				BedrockVersion: tt.wantPin[0], BedrockSHA256: tt.wantPin[1],
				Labels: map[string]string{"bedrock-lab": "true"}, Seed: []string{"tst"},
				Projects: map[string]derive.Project{
					"tst": {ID: "imp-tst-gbl-core-1a2b", Number: "100000000002"},
					"stg": {ID: "imp-stg-gbl-core-3c4d", Number: "100000000003"},
					"prd": {ID: "imp-prd-gbl-core-5e6f", Number: "100000000004"},
				},
			}
			if !reflect.DeepEqual(p, want) {
				t.Errorf("the first placement =\n%+v\nwant\n%+v", p, want)
			}
		})
	}
}

// TestOrgRegisterThenRender: an application registered into its checkout renders from the
// placement register wrote and passes bedrock check, with no file copied from another
// application: render seeds release-please's files, the manifest at 0.0.0.
func TestOrgRegisterThenRender(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// app is the application registered, a fixture under ../derive/testdata; others
		// are the applications the organization holds before it. persona is written into
		// the registered placement by hand, as the persona provider's block is until
		// the provider's registration of the application hands it over: beacon's keepers auth
		// registers the persona method, which the block names the provider for.
		app     string
		others  []string
		persona *derive.PersonaPlacement
	}{
		{name: "harbor, a Google directory auth", app: "harbor", others: []string{"beacon"}},
		{name: "beacon, a password auth beside the persona method, the organization's first", app: "beacon", persona: &derive.PersonaPlacement{Issuer: "https://persona.impulseframework.dev/persona", ClientID: "beacon"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			orgFile := filepath.Join(dir, "placement.json")
			p, err := org.ReadPlacement(orgFile)
			if err != nil {
				t.Fatal(err)
			}
			// The fixtures' modules are github.com/impulseframework/<app>, which register
			// reads the repository from.
			p.GithubOrganization = "impulseframework"
			p.Applications = nil
			for _, other := range tt.others {
				p.Applications = append(p.Applications, org.Application{Code: other, Repository: other})
			}
			if err := p.Write(orgFile); err != nil {
				t.Fatal(err)
			}
			app := copyRepo(t, filepath.Join("..", "derive", "testdata", tt.app))
			if out, err := execute(orgDeps(dir), "", "org", "register", tt.app, "--dir", dir, app); err != nil {
				t.Fatalf("org register error = %v; output:\n%s", err, out)
			}
			if tt.persona != nil {
				registered := filepath.Join(app, "infrastructure", placementFile)
				p, err := derive.ReadPlacement(registered)
				if err != nil {
					t.Fatal(err)
				}
				p.Persona = tt.persona
				if err := derive.WritePlacement(registered, p); err != nil {
					t.Fatal(err)
				}
			}
			d := deps{interactive: never, version: installedHead, cwd: app}
			out, err := execute(d, "", renderCommand)
			if err != nil {
				t.Fatalf("render error = %v; output:\n%s", err, out)
			}
			for _, want := range []string{"Rendered the " + tt.app + " stack into ", "Seeded release-please-config.json into ", "Seeded .release-please-manifest.json into "} {
				if !strings.Contains(out, want) {
					t.Errorf("render output lacks %q:\n%s", want, out)
				}
			}
			if out, err := execute(d, "", checkCommand); err != nil || !strings.Contains(out, "owned file(s) match the code") {
				t.Errorf("check error = %v; output:\n%s", err, out)
			}
			manifest, err := os.ReadFile(filepath.Join(app, ".release-please-manifest.json"))
			if err != nil || string(manifest) != "{\n  \".\": \"0.0.0\"\n}\n" {
				t.Errorf("the manifest = %q (%v), want 0.0.0", manifest, err)
			}
		})
	}
}

func TestOrgNewRefusal(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "placement.json"), []byte(`{"prefix": "impulse"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d := deps{domains: noCloudDomains, secrets: noSecretManager, projects: noProjects, cwd: dir, interactive: never}
	if _, err := execute(d, "", "org", "new", dir); err == nil || !strings.Contains(err.Error(), "prefix") {
		t.Errorf("org new error = %v, want a refusal naming the prefix", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "1-org")); !os.IsNotExist(err) {
		t.Errorf("org new wrote layers from a refused placement: %v", err)
	}
}

func TestOrgRegisterRefusal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		app     string
		wantErr string
	}{
		{name: "an application registered already", app: "harbor", wantErr: `application "harbor" is registered already`},
		{name: "a code of the wrong shape", app: "Harbor", wantErr: `application code "Harbor" is not 1 to 6 lowercase letters and digits starting with a letter`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			d := deps{domains: noCloudDomains, secrets: noSecretManager, projects: noProjects, cwd: dir, interactive: never}
			checkout := appCheckout(t, "github.com/"+orgOrganization+"/harbor-again")
			if _, err := execute(d, "", "org", "register", tt.app, "--dir", dir, checkout); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Execute() error = %v, wantErr %q", err, tt.wantErr)
			}
			placement, err := os.ReadFile(filepath.Join(dir, "placement.json"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(placement), `"code": "harbor"`) != 1 || strings.Contains(string(placement), "harbor-again") || strings.Contains(string(placement), "Harbor") {
				t.Errorf("placement.json changed on a refusal:\n%s", placement)
			}
		})
	}
}

// TestOrgRegisterNext: register --next moves a registration on once the state the step
// needs is in the bucket, renders what the step may apply, and refuses before: the grants
// wait for 2-env's state to hold the identities in every environment, the completion for
// the stack's state in every environment, and a registration in full has no step left.
func TestOrgRegisterNext(t *testing.T) {
	t.Parallel()

	envState := func(apps ...string) string {
		entries := make([]string, 0, len(apps))
		for _, app := range apps {
			entries = append(entries, fmt.Sprintf(`%q: {"apply_identity_email": "imp-tst-gbl-%s-tofu@imp-tst-gbl-core-1a2b.iam.gserviceaccount.com"}`, app, app))
		}

		return `{"outputs": {"applications": {"value": {` + strings.Join(entries, ", ") + `}}}}`
	}
	// stackState is the stack's state in an environment: the hostnames it serves (the
	// completion records them) and its net_hosts entries.
	stackState := func(env string) string {
		host := "quill-" + env + ".apps.imp.example"
		if env == "prd" {
			host = "quill.apps.imp.example"
		}

		stem := "projects/imp-" + env + "-gbl-core-0000/global/backendServices/imp-" + env + "-gbl-quill"

		return fmt.Sprintf(`{"outputs": {"hostnames": {"value": [%q]}, "net_hosts": {"value": {%q: %q, %q: %q}}}}`, host, host, stem+"-backend", org.NextHostname(host), stem+"-next-backend")
	}
	const (
		bucket  = "imp-boot-gbl-state-a1b2"
		host    = `"quill-tst.apps.imp.example"`
		invoker = `tst = "serviceAccount:imp-tst-gbl-quill-tofu@imp-tst-gbl-core-1a2b.iam.gserviceaccount.com"`
	)
	type step struct {
		// objects are added to the store before the run.
		objects map[string]string
		args    []string
		// wantCode and wantOut are the run's; wantFiles and wantAbsent are lines the
		// rendered files must and must not carry after it.
		wantCode   int
		wantOut    []string
		wantFiles  map[string][]string
		wantAbsent map[string][]string
	}
	tests := []struct {
		name string
		// workflows are the paths GitHub lists for the repository; pushed gives it a
		// default branch, so it is not empty; noRepo leaves the repository off the
		// stand-in, so the list is not found.
		workflows []string
		pushed    bool
		noRepo    bool
		steps     []step
	}{
		{
			name:      "the grants wait for the identities, the completion for the stacks",
			workflows: []string{".github/workflows/ci.yml", ".github/workflows/operations.yml"},
			pushed:    true,
			steps: []step{
				{
					args: []string{"org", "register", "quill", "--next"}, wantCode: 1,
					wantOut: []string{"quill-portal's identities are not in 2-env tst's state yet: merge the registration's pull request and start the apply trigger with 2-env (the sequence's step 2) before moving on"},
				},
				{
					objects: map[string]string{"2-env/tst/default.tfstate": envState("harbor", "quill"), "2-env/stg/default.tfstate": envState("quill")},
					args:    []string{"org", "register", "quill", "--next"}, wantCode: 1,
					wantOut: []string{"quill-portal's identities are not in 2-env prd's state yet"},
				},
				{
					objects: map[string]string{"2-env/prd/default.tfstate": envState("quill")},
					args:    []string{"org", "register", "quill", "--next"},
					wantOut: []string{
						"Moved quill-portal's registration to its grants in", "The pull request now carries 1-org/public-invokers.auto.tfvars, 2-shr/applications.auto.tfvars\nand 2-spn/applications.auto.tfvars",
						"After its merge and apply: quill-portal's own stack,\napplied for the first time in each environment through its operations workflow, which GitHub lists: Actions,\noperations, Run workflow, with the action apply and the environment, tst, stg, prd in that order (or\ngh workflow run operations.yml --repo imp-example/quill-portal -f action=apply -f environment=<env>; its\ninfrastructure/README.md, Applying). Then\nbedrock org register quill --next.\n",
					},
					wantFiles:  map[string][]string{"1-org/public-invokers.auto.tfvars": {invoker}, "placement.json": {"\"quill\": {\n      \"prd\": \"grants\",\n      \"stg\": \"grants\",\n      \"tst\": \"grants\"\n    }"}},
					wantAbsent: map[string][]string{"2-net/applications.auto.tfvars": {host}},
				},
				{
					args: []string{"org", "register", "quill", "--next"}, wantCode: 1,
					wantOut: []string{"quill-portal's stack has no state in tst yet (3-app/quill/tst): its first apply there comes first (the sequence's step 4, as the grants step's output said) before moving on"},
				},
				{
					objects: map[string]string{"3-app/quill/tst/default.tfstate": stackState("tst"), "3-app/quill/stg/default.tfstate": stackState("stg"), "3-app/quill/prd/default.tfstate": `{"outputs": {}}`},
					args:    []string{"org", "register", "quill", "--next"}, wantCode: 1,
					wantOut: []string{"quill-portal's stack has no state in prd yet"},
				},
				{
					// A stack whose state carries no net_hosts output cannot complete: the
					// organization records what is served and invents nothing.
					objects: map[string]string{"3-app/quill/prd/default.tfstate": `{"outputs": {"hostnames": {"value": ["quill.apps.imp.example"]}}}`},
					args:    []string{"org", "register", "quill", "--next"}, wantCode: 1,
					wantOut: []string{"quill-portal's stack state in prd (3-app/quill/prd) has no net_hosts output: apply the stack there (the operations workflow's apply action) before recording its hostnames"},
				},
				{
					objects:    map[string]string{"3-app/quill/prd/default.tfstate": stackState("prd")},
					args:       []string{"org", "register", "quill", "--next"},
					wantOut:    []string{"Completed quill-portal's registration in", "its hostnames recorded from its stack's state (tst: quill-tst.apps.imp.example; stg: quill-stg.apps.imp.example; prd: quill.apps.imp.example)", "The pull request now carries 2-net/applications.auto.tfvars and 1-org/applications.auto.tfvars:\nthe hostnames"},
					wantFiles:  map[string][]string{"2-net/applications.auto.tfvars": {host, `"quill-next.apps.imp.example"`}, "1-org/public-invokers.auto.tfvars": {invoker}, "placement.json": {`"hostnames": {`, `"quill-stg.apps.imp.example"`}},
					wantAbsent: map[string][]string{"placement.json": {"registration"}},
				},
				{
					args: []string{"org", "register", "quill", "--next"}, wantCode: 1,
					wantOut: []string{`application "quill" is registered in full: there is no step left`},
				},
			},
		},
		{
			name:      "the apply action once the merge lists the operations workflow GitHub does not list yet",
			workflows: []string{".github/workflows/ci.yml"},
			pushed:    true,
			steps: []step{{
				objects: map[string]string{"2-env/tst/default.tfstate": envState("quill"), "2-env/stg/default.tfstate": envState("quill"), "2-env/prd/default.tfstate": envState("quill")},
				args:    []string{"org", "register", "quill", "--next"},
				wantOut: []string{
					"Moved quill-portal's registration to its grants in",
					"After its merge and apply: quill-portal's own stack,\napplied for the first time in each environment. GitHub does not list its operations workflow yet: the push to master that adds or\nchanges the workflow's file (the merge of the stack rendered at this bedrock) runs the\nworkflow's registered job, which lists it, and the first apply then starts through the\nworkflow's apply action: Actions,\noperations, Run workflow, with the action apply and the environment, tst, stg, prd in that order (or\ngh workflow run operations.yml --repo imp-example/quill-portal -f action=apply -f environment=<env>; its\ninfrastructure/README.md, Applying). Then\nbedrock org register quill --next.\n",
				},
				wantFiles: map[string][]string{"placement.json": {"\"quill\": {\n      \"prd\": \"grants\",\n      \"stg\": \"grants\",\n      \"tst\": \"grants\"\n    }"}},
			}},
		},
		{
			name: "the first push comes first while the repository is empty",
			steps: []step{{
				objects: map[string]string{"2-env/tst/default.tfstate": envState("quill"), "2-env/stg/default.tfstate": envState("quill"), "2-env/prd/default.tfstate": envState("quill")},
				args:    []string{"org", "register", "quill", "--next"},
				wantOut: []string{
					"Moved quill-portal's registration to its grants in",
					"After its merge and apply: quill-portal's own stack,\napplied for the first time in each environment. The repository is empty: the application's first push comes first, to master, the default\nbranch the stack trigger builds, with its stack rendered there (bedrock render) from its\nfirst placement.json. That push runs the operations workflow's registered job, which lists\nthe workflow, and the stack's first apply then starts through the workflow's apply action:\nActions,\noperations, Run workflow, with the action apply and the environment, tst, stg, prd in that order (or\ngh workflow run operations.yml --repo imp-example/quill-portal -f action=apply -f environment=<env>; its\ninfrastructure/README.md, Applying). Then\nbedrock org register quill --next.\n",
				},
				wantFiles: map[string][]string{"placement.json": {"\"quill\": {\n      \"prd\": \"grants\",\n      \"stg\": \"grants\",\n      \"tst\": \"grants\"\n    }"}},
			}},
		},
		{
			name:   "a workflow list that cannot be read moves nothing",
			noRepo: true,
			steps: []step{{
				objects: map[string]string{"2-env/tst/default.tfstate": envState("quill"), "2-env/stg/default.tfstate": envState("quill"), "2-env/prd/default.tfstate": envState("quill")},
				args:    []string{"org", "register", "quill", "--next"}, wantCode: 1,
				wantOut:   []string{"reading imp-example/quill-portal's workflows, which decide how the stack's first apply starts; nothing moved", "answered 404: Not Found"},
				wantFiles: map[string][]string{"placement.json": {"\"quill\": {\n      \"prd\": \"identities\",\n      \"stg\": \"identities\",\n      \"tst\": \"identities\"\n    }"}},
			}},
		},
		{
			name: "a checkout with --next is refused",
			steps: []step{{
				args: []string{"org", "register", "quill", "../quill", "--next"}, wantCode: 1,
				wantOut: []string{"--next moves a registration on and writes no first placement: leave the checkout out"},
			}},
		},
		{
			name: "an application not registered is refused",
			steps: []step{{
				args: []string{"org", "register", "nobody", "--next"}, wantCode: 1,
				wantOut: []string{`application "nobody" is not registered (bedrock org register nobody)`},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			if code, out := runOrg(t, "org", "register", "quill", "--dir", dir, appCheckout(t, "github.com/"+orgOrganization+"/quill-portal")); code != 0 {
				t.Fatalf("org register: %d %s", code, out)
			}
			store := &memoryStore{objects: map[string]string{}}
			server := githubtest.New(t)
			if !tt.noRepo {
				repo := &githubtest.Repo{Workflows: tt.workflows}
				if tt.pushed {
					repo.Refs = map[string]github.Object{"refs/heads/master": {Type: "commit", SHA: "c1"}}
				}
				server.AddRepo(orgOrganization, "quill-portal", repo)
			}
			d := orgDeps(dir)
			d.deploy = &deploy.Clients{Storage: store.open}
			d.github = func(context.Context) (*github.Client, error) {
				return server.Client(), nil
			}
			for i, st := range tt.steps {
				for object, data := range st.objects {
					store.objects["gs://"+bucket+"/"+object] = data
				}
				args := append(append([]string{}, st.args...), "--dir", dir)
				// A refusal is the command's error, which the root prints and exits 1 on.
				out, err := execute(d, "", args...)
				code := 0
				if err != nil {
					code = 1
					out += err.Error()
				}
				if code != st.wantCode {
					t.Fatalf("step %d: code = %d, want %d; output:\n%s", i, code, st.wantCode, out)
				}
				for _, want := range st.wantOut {
					if !strings.Contains(out, want) {
						t.Errorf("step %d: output lacks %q:\n%s", i, want, out)
					}
				}
				for path, lines := range st.wantFiles {
					data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
					if err != nil {
						t.Fatal(err)
					}
					for _, line := range lines {
						if !strings.Contains(string(data), line) {
							t.Errorf("step %d: %s lacks %q:\n%s", i, path, line, data)
						}
					}
				}
				for path, lines := range st.wantAbsent {
					data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
					if err != nil {
						t.Fatal(err)
					}
					for _, line := range lines {
						if strings.Contains(string(data), line) {
							t.Errorf("step %d: %s carries %q", i, path, line)
						}
					}
				}
				if st.wantCode == 0 {
					if code, out := runOrg(t, "org", "check", "--dir", dir); code != 0 {
						t.Errorf("step %d: org check: %d %s", i, code, out)
					}
				}
			}
		})
	}
}

// destroyTofu is tofu in org destroy's tests: it records every command by the layer it
// ran in and answers each layer's state list: 1-org's with the repository, a folder, the
// network project and an environment's, or, with netOutOfState, with the folders alone,
// as a destroy that stopped after the projects went leaves it. destroying, when set, runs
// as 1-org's destroy starts, the command that deletes the organization's projects: a test
// reads there what stood by then. applied, when set, runs once 1-org's apply has passed,
// the one that lifts the protections.
type destroyTofu struct {
	ran           []string
	netOutOfState bool
	destroying    func()
	applied       func()
}

func (f *destroyTofu) Run(_ context.Context, c deploy.Command, _ io.Writer) error {
	f.ran = append(f.ran, filepath.Base(c.Dir)+": "+c.String())
	if f.destroying != nil && filepath.Base(c.Dir) == "1-org" && c.Args[0] == "destroy" {
		f.destroying()
	}
	if f.applied != nil && filepath.Base(c.Dir) == "1-org" && c.Args[0] == "apply" {
		f.applied()
	}

	return nil
}

func (f *destroyTofu) Output(_ context.Context, c deploy.Command, _ io.Writer) ([]byte, error) {
	f.ran = append(f.ran, filepath.Base(c.Dir)+": "+c.String())
	switch {
	case c.Args[1] == "pull":
		return []byte(`{"version": 4}`), nil
	case filepath.Base(c.Dir) == "1-org" && f.netOutOfState:
		return []byte("google_folder.this[\"shared\"]\ngoogle_folder.this[\"tst\"]\n"), nil
	case filepath.Base(c.Dir) == "1-org":
		return []byte("github_repository.infrastructure\ngoogle_folder.this[\"shared\"]\nmodule.project[\"net\"].module.project-factory.google_project.main\nmodule.project[\"tst\"].module.project-factory.google_project.main\n"), nil
	case filepath.Base(c.Dir) == "2-net":
		return []byte("google_clouddomains_registration.this[\"example.dev\"]\ngoogle_dns_managed_zone.apps\n"), nil
	default:
		return []byte("module.boot_project.module.project-factory.google_project.main\n"), nil
	}
}

// destroyRepo is the fixture organization's placement with the two outer layers' files
// the destroy reads (the variables declaring destroy, the backend) and, when asked, a
// network placement registering a domain.
func destroyRepo(t *testing.T, registered bool) string {
	t.Helper()

	dir := orgRepo(t)
	files := map[string]string{
		"0-bootstrap/variables.tf":  "variable \"destroy\" {\n  type    = bool\n  default = false\n}\n",
		"0-bootstrap/initialize.tf": "terraform {\n  backend \"gcs\" {}\n}\n",
		"1-org/variables.tf":        "variable \"destroy\" {\n  type    = bool\n  default = false\n}\n",
		"JOURNAL.md":                "# Journal\n",
	}
	if registered {
		files["2-net/terraform.tfvars"] = "registrations = {\n  \"example.dev\" = {\n    yearly_price_usd = 12\n  }\n}\n"
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func TestOrgDestroy(t *testing.T) {
	t.Parallel()

	const (
		warning    = "bedrock org destroy deletes every project of the imp organization"
		netProject = "imp-net-gbl-core-9c0d"
		appsZone   = "imp-net-gbl-dns-apps"
		vanityZone = "imp-net-gbl-dns-example-dev"
		zonesAhead = "Deleted the zone imp-net-gbl-dns-apps (apps.imp.example) ahead of the project: its name servers are free for a zone of the name at once, where a zone deleted with its project holds them until the project purges, thirty days later."
		// The billing account's Billing Account User: the organization's two identities,
		// another organization's whose prefix begins with this one's, and a person.
		billingAccount = "billingAccounts/012345-6789AB-CDEF01"
		bootMember     = "serviceAccount:imp-boot-gbl-tofu@imp-boot-gbl-core-a1b2.iam.gserviceaccount.com"
		orgMember      = "serviceAccount:imp-org-gbl-tofu@imp-boot-gbl-core-a1b2.iam.gserviceaccount.com"
		otherMember    = "serviceAccount:impx-org-gbl-tofu@impx-boot-gbl-core-e5f6.iam.gserviceaccount.com"
		personMember   = "user:owner@imp.example"
		billingOff     = "Took the boot and org identities' Billing Account User off billing account 012345-6789AB-CDEF01."
		billingRefused = "if " + bootMember + " and " + orgMember + " still hold Billing Account User there, it is taken off in the Billing console."
		journalEnd     = "Google holds them for 30 days, their ids never return. The GitHub repositories stay.\n"
		// stillCounted is the epilogue's line on the root organization's spend budget.
		stillCounted = "The root organization's spend budget still counts the organization's folder: its apply takes the folder out once the organization's entry is out of that organization's placement.json (hostingOrganizations).\n"
		refused      = "googleapi: Error 403: The caller does not have permission, forbidden"
	)
	tests := []struct {
		name       string
		registered bool
		bootGone   bool
		netGone    bool
		// netUnread runs the destroy as an account that may read the boot project and not
		// the network project, which stands with its zones.
		netUnread bool
		// netUnreadLater is a network project the account reads when the destroy begins
		// and may not read once 1-org's apply has passed: its grant ran out in between.
		netUnreadLater bool
		// noNetProject takes the network project out of placement.json (projects.net).
		noNetProject bool
		// netOutOfState is 1-org's state without the network project, the folders still in
		// it: a destroy run earlier deleted the projects and stopped at a folder.
		netOutOfState bool
		interactive   func() bool
		in            string
		args          []string
		wantErr       string
		wantOut       []string
		wantAbsent    []string
		wantRan       int
		// wantUnchanged asks that tofu changed nothing: no state rm, no plan, no apply and no
		// destroy ran, in any layer.
		wantUnchanged bool
		wantJournal   string
		// wantZonesGone are the zone deletions made by API, in order, each before 1-org's
		// destroy deletes the network project; none when the zones are not the command's
		// to delete that way.
		wantZonesGone []string
		// billingUsers are the members of Billing Account User on the billing account
		// before the run; refuse is a call of the Google seam refused.
		billingUsers []string
		refuse       string
		// wantBillingUsers are that role's members after the run, and by the time 1-org's
		// destroy deletes the projects; wantRevoke the members of the one change of the
		// role, joined with "+", none when the role is not to be changed.
		wantBillingUsers []string
		wantRevoke       string
		// oldBudget seeds the spend budget an earlier release made on the organization's
		// folder, which the destroy leaves standing.
		oldBudget bool
	}{
		{
			name:        "refuses without a terminal and without --yes",
			interactive: never,
			wantErr:     "asks for the prefix typed back at the terminal, and this run has none: --yes stands in for it",
			wantOut: []string{
				warning, "imp-tst-gbl-core-1a2b (tst): every application's tst services, jobs, secrets, records and files, and the tst Spanner instance",
				"Also gone: the folders, the boot and org identities' Billing Account User on the billing account, the custom roles and the tags, the org policies, the entitlements, the audit log sink, and on GitHub the rulesets and the operations environments. The repositories stay, with their code, pull requests and releases.",
			},
		},
		{
			name:             "takes the two identities' Billing Account User off the billing account first, before anything is destroyed, and no one else's",
			interactive:      never,
			args:             []string{"--yes"},
			billingUsers:     []string{bootMember, otherMember, orgMember, personMember},
			wantOut:          []string{billingOff + "\n", "Destroyed 1-org.", "Deleted the imp organization's projects; a line went into JOURNAL.md."},
			wantRan:          12,
			wantZonesGone:    []string{"zone " + netProject + "/" + appsZone, "zone " + netProject + "/" + vanityZone},
			wantJournal:      journalEnd,
			wantBillingUsers: []string{otherMember, personMember},
			wantRevoke:       bootMember + "+" + orgMember,
		},
		{
			name:             "says there is nothing to take off when neither identity holds the role, and changes nothing",
			interactive:      never,
			args:             []string{"--yes"},
			billingUsers:     []string{otherMember, personMember},
			wantOut:          []string{"The boot and org identities hold no Billing Account User on billing account 012345-6789AB-CDEF01: nothing to take off.", "Destroyed 1-org."},
			wantRan:          12,
			wantZonesGone:    []string{"zone " + netProject + "/" + appsZone, "zone " + netProject + "/" + vanityZone},
			wantJournal:      journalEnd,
			wantBillingUsers: []string{otherMember, personMember},
		},
		{
			name:        "a run again with the identities deleted takes them off as Google spells them then, and no other organization's",
			bootGone:    true,
			interactive: never,
			args:        []string{"--yes"},
			billingUsers: []string{
				"deleted:" + bootMember + "?uid=104729384756102938475",
				"deleted:" + orgMember + "?uid=118273645501928374650",
				"deleted:" + otherMember + "?uid=120394857610293847561",
				"serviceAccount:imp-boot-gbl-tofu@imp-boot-gbl-core-zzzz.iam.gserviceaccount.com",
			},
			wantOut: []string{billingOff + "\nThe boot project imp-boot-gbl-core-a1b2 is gone already"},
			wantBillingUsers: []string{
				"deleted:" + otherMember + "?uid=120394857610293847561",
				"serviceAccount:imp-boot-gbl-tofu@imp-boot-gbl-core-zzzz.iam.gserviceaccount.com",
			},
			wantRevoke: "deleted:" + bootMember + "?uid=104729384756102938475+deleted:" + orgMember + "?uid=118273645501928374650",
		},
		{
			name:          "a billing account policy it may not read is said with both members and where they go, and the destroy goes on",
			interactive:   never,
			args:          []string{"--yes"},
			billingUsers:  []string{bootMember, orgMember},
			refuse:        "BillingAccountMembers",
			wantOut:       []string{"The policy of billing account 012345-6789AB-CDEF01 could not be read (" + refused + "): " + billingRefused, "Destroyed 0-bootstrap.", "Deleted the imp organization's projects; a line went into JOURNAL.md."},
			wantRan:       12,
			wantZonesGone: []string{"zone " + netProject + "/" + appsZone, "zone " + netProject + "/" + vanityZone},
			wantJournal:   journalEnd,
			// The members stand: the policy went unread.
			wantBillingUsers: []string{bootMember, orgMember},
		},
		{
			name:             "a billing account policy it may not change is said with both members and where they go, and the destroy goes on",
			interactive:      never,
			args:             []string{"--yes"},
			billingUsers:     []string{bootMember, orgMember},
			refuse:           "RevokeBillingAccount",
			wantOut:          []string{"The policy of billing account 012345-6789AB-CDEF01 could not be changed (" + refused + "): " + billingRefused, "Destroyed 0-bootstrap.", "Deleted the imp organization's projects; a line went into JOURNAL.md."},
			wantRan:          12,
			wantZonesGone:    []string{"zone " + netProject + "/" + appsZone, "zone " + netProject + "/" + vanityZone},
			wantJournal:      journalEnd,
			wantBillingUsers: []string{bootMember, orgMember},
			wantRevoke:       bootMember + "+" + orgMember,
		},
		{
			name:             "stops when something else than the prefix is typed",
			interactive:      always,
			in:               "no\n",
			wantOut:          []string{"Type the prefix (imp) to go on; anything else stops:", "Stopped: nothing was deleted."},
			billingUsers:     []string{bootMember, orgMember},
			wantBillingUsers: []string{bootMember, orgMember},
		},
		{
			name:          "destroys when the prefix is typed, writes the journal, and leaves an earlier release's spend budget on the folder standing",
			interactive:   always,
			in:            "imp\n",
			wantOut:       []string{warning, zonesAhead, "Deleted the zone imp-net-gbl-dns-example-dev (example.dev) ahead of the project", "Took github_repository.infrastructure out of 1-org's state", "Destroyed 1-org.", "Destroyed 0-bootstrap.", "Deleted the imp organization's projects; a line went into JOURNAL.md.", stillCounted + "To start over: the organization's entry out of the root organization's placement.json"},
			wantRan:       12,
			wantZonesGone: []string{"zone " + netProject + "/" + appsZone, "zone " + netProject + "/" + vanityZone},
			wantJournal:   "bedrock org destroy deleted the organization's projects (imp-boot-gbl-core-a1b2, imp-shr-gbl-core-7a8b, imp-net-gbl-core-9c0d, imp-spn-gbl-core-2e3f, imp-tst-gbl-core-1a2b, imp-stg-gbl-core-3c4d, imp-prd-gbl-core-5e6f): Google holds them for 30 days, their ids never return. The GitHub repositories stay.\n",
			oldBudget:     true,
		},
		{
			name:        "a run again with the boot project gone destroys no layer and says so",
			bootGone:    true,
			interactive: never,
			args:        []string{"--yes"},
			wantOut:     []string{"The boot project imp-boot-gbl-core-a1b2 is gone already, and with it the state bucket and every layer's state (Google holds the project for 30 days): the layers were destroyed on an earlier run, whose line the journal has, and nothing is left to destroy."},
			wantAbsent:  []string{"ahead of the project"},
		},
		{
			name:        "a run again with the network project gone asks Cloud DNS nothing and goes on",
			netGone:     true,
			interactive: never,
			args:        []string{"--yes"},
			wantOut:     []string{"The network project imp-net-gbl-core-9c0d is gone already: no zone is left to delete ahead of it.", "Destroyed 1-org.", "Destroyed 0-bootstrap.", "Deleted the imp organization's projects; a line went into JOURNAL.md."},
			wantAbsent:  []string{"Deleted the zone"},
			wantRan:     12,
			wantJournal: "Google holds them for 30 days, their ids never return. The GitHub repositories stay.\n",
		},
		{
			name:          "refuses a network project the account may not read while 1-org's state holds it, before anything of 1-org changes: no zone goes with its project and no protection is lifted",
			netUnread:     true,
			interactive:   never,
			args:          []string{"--yes"},
			wantErr:       "the account this destroy runs as may not read the network project imp-net-gbl-core-9c0d, or the project no longer exists (Google refuses it resourcemanager.projects.get there, and answers a project that is not there the same way), while 1-org's state still holds it, so the destroy cannot tell whether the project's zones still stand and stops with nothing of 1-org changed: run it again as an account that holds Owner on the organization's folder, as the break-glass account does for the run; a project that is gone for good (Google purges a deleted one after thirty days) is taken out of 1-org's state first (tofu state rm 'module.project[\"net\"]' in 1-org)",
			wantAbsent:    []string{"is gone already", "Deleted the zone", "Destroyed 1-org."},
			wantRan:       2,
			wantUnchanged: true,
		},
		{
			name:           "a read refused only once the apply has passed stops before the project goes and says the protection is lifted",
			netUnreadLater: true,
			interactive:    never,
			args:           []string{"--yes"},
			wantErr:        "so the destroy cannot tell whether the project's zones still stand and stops before 1-org's destroy deletes the project, after the apply that lifted the protection of 1-org's projects and folders, which stays lifted until 1-org's next apply: run it again as an account that holds Owner on the organization's folder",
			wantAbsent:     []string{"is gone already", "Deleted the zone", "Destroyed 1-org."},
			wantRan:        5,
		},
		{
			name:          "refuses a placement that records no network project while 1-org's state holds one, before anything of 1-org changes",
			noNetProject:  true,
			interactive:   never,
			args:          []string{"--yes"},
			wantErr:       "placement.json records no network project (projects.net) while 1-org's state still holds one, so the destroy cannot delete the network project's zones ahead of it and stops with nothing of 1-org changed: record the project's id under projects.net and run the destroy again",
			wantAbsent:    []string{"is gone already", "Deleted the zone", "Destroyed 1-org."},
			wantRan:       2,
			wantUnchanged: true,
		},
		{
			// Google answers a project that no longer exists (purged thirty days after its
			// deletion) as it answers one the caller may not read. A destroy picked up then,
			// 1-org's state holding the folders and not the project, reads no project.
			name:          "a run again whose 1-org state no longer holds the network project reads none, refused or not, and finishes",
			netUnread:     true,
			netOutOfState: true,
			interactive:   never,
			args:          []string{"--yes"},
			wantOut:       []string{"1-org's state holds no network project (a destroy run earlier deleted it, its zones first, or 1-org never made it): this run reads none and deletes no zone by API.", "Destroyed 1-org.", "Destroyed 0-bootstrap.", "Deleted the imp organization's projects; a line went into JOURNAL.md."},
			wantAbsent:    []string{"is gone already", "Deleted the zone", "may not read"},
			wantRan:       11,
			wantJournal:   "Google holds them for 30 days, their ids never return. The GitHub repositories stay.\n",
		},
		{
			name:          "the same run with no network project recorded finishes too",
			noNetProject:  true,
			netOutOfState: true,
			interactive:   never,
			args:          []string{"--yes"},
			wantOut:       []string{"1-org's state holds no network project", "Destroyed 1-org.", "Destroyed 0-bootstrap."},
			wantAbsent:    []string{"is gone already", "Deleted the zone", "records no network project"},
			wantRan:       11,
			wantJournal:   "Google holds them for 30 days, their ids never return. The GitHub repositories stay.\n",
		},
		{
			name:        "keeps the network project when the layer registers a domain, with --yes",
			registered:  true,
			interactive: never,
			args:        []string{"--yes"},
			wantOut: []string{
				"Kept: the network project imp-net-gbl-core-9c0d, with its folder and the organization's, since 2-net registers example.dev there",
				"and example.dev stop resolving until a zone stands elsewhere",
				`Took google_clouddomains_registration.this["example.dev"] out of 2-net's state`,
				"Destroyed 2-net.",
				"The network project imp-net-gbl-core-9c0d stays with its registrations and nothing else: 2-net's zones, load balancer and certificates are gone",
			},
			wantAbsent:  []string{"ahead of the project"},
			wantRan:     16,
			wantJournal: "(imp-boot-gbl-core-a1b2, imp-shr-gbl-core-7a8b, imp-spn-gbl-core-2e3f, imp-tst-gbl-core-1a2b, imp-stg-gbl-core-3c4d, imp-prd-gbl-core-5e6f): Google holds them for 30 days, their ids never return. The GitHub repositories stay. The network project imp-net-gbl-core-9c0d was kept with its registrations and nothing else: 2-net was destroyed inside it.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := destroyRepo(t, tt.registered)
			if tt.noNetProject {
				placement, err := os.ReadFile(filepath.Join(dir, orgPlacementFile))
				if err != nil {
					t.Fatal(err)
				}
				without := strings.Replace(string(placement), `    "net": "`+netProject+"\",\n", "", 1)
				if without == string(placement) {
					t.Fatalf("the fixture's placement.json records no projects.net to take out:\n%s", placement)
				}
				if err := os.WriteFile(filepath.Join(dir, orgPlacementFile), []byte(without), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			tofu := &destroyTofu{netOutOfState: tt.netOutOfState}
			d := orgDeps(dir)
			d.interactive = tt.interactive
			d.deploy = &deploy.Clients{Exec: tofu}
			d.githubToken = func(context.Context) (string, error) { return "ghs_token", nil }
			google := createtest.New()
			google.Projects["imp-boot-gbl-core-a1b2"] = !tt.bootGone
			google.Projects[netProject] = !tt.netGone
			if tt.netUnread || tt.netUnreadLater {
				const person = "break-glass@imp-example.iam.gserviceaccount.com"
				if _, err := google.Open(context.Background(), person); err != nil {
					t.Fatal(err)
				}
				google.Bind("projects/imp-boot-gbl-core-a1b2", createtest.Owner, createtest.Member(person))
				if tt.netUnreadLater {
					google.Bind("projects/"+netProject, createtest.Owner, createtest.Member(person))
					tofu.applied = func() {
						google.Unbind("projects/"+netProject, createtest.Owner, createtest.Member(person))
					}
				}
			}
			for _, member := range tt.billingUsers {
				google.Bind(billingAccount, create.BillingUserRole, member)
			}
			if tt.refuse != "" {
				google.Refuse[tt.refuse] = errors.New(refused)
			}
			// The quota project of each seam the billing account's members were read through.
			var billingReads []string
			fake := roottest.New()
			d.org.root = &rootorg.Clients{
				Google: func(_ context.Context, quotaProject string) (create.Google, error) {
					return billedGoogle{Google: google, quotaProject: quotaProject, reads: &billingReads}, nil
				},
				DNS: func(context.Context) (rootorg.DNS, error) { return fake, nil },
			}
			// The network project holds the apps domain's zone, with a record of an
			// application beside its apex NS and SOA, and a vanity domain's zone.
			fake.ZoneMap[netProject] = map[string]rootorg.Zone{
				appsZone:   {Name: appsZone, DNSName: "apps.imp.example."},
				vanityZone: {Name: vanityZone, DNSName: "example.dev."},
			}
			fake.Records[netProject+"/"+appsZone] = []rootorg.RecordSet{
				{Name: "apps.imp.example.", Type: "NS", TTL: 21600, Data: []string{"ns-cloud-e1.googledomains.com."}},
				{Name: "apps.imp.example.", Type: "SOA", TTL: 21600, Data: []string{"ns-cloud-e1.googledomains.com. cloud-dns-hostmaster.google.com. 1 21600 3600 259200 300"}},
				{Name: "quill.apps.imp.example.", Type: "A", TTL: 300, Data: []string{"203.0.113.10"}},
			}
			// What Cloud DNS had been asked by the time 1-org's destroy deleted the projects.
			var aheadOfProjects, billingAhead []string
			destroying := false
			tofu.destroying = func() {
				aheadOfProjects = slices.Clone(fake.Deletions)
				billingAhead = slices.Clone(google.Policies[billingAccount][create.BillingUserRole])
				destroying = true
			}
			oldBudget := org.Budget{Name: "billingAccounts/012345-6789AB-CDEF01/budgets/7", DisplayName: "imp organization", Units: 500, CurrencyCode: "USD", Ancestors: []string{"folders/300"}, Thresholds: org.BudgetThresholds}
			if tt.oldBudget {
				fake.SpendBudgets["012345-6789AB-CDEF01"] = []org.Budget{oldBudget}
			}
			out, err := execute(d, tt.in, append([]string{"org", "destroy", "--dir", dir}, tt.args...)...)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("org destroy = %v, want no error; printed:\n%s", err, out)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("org destroy = %v, want an error containing %q", err, tt.wantErr)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("printed:\n%s\nwant it to contain %q", out, want)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(out, absent) {
					t.Errorf("printed:\n%s\nwant it without %q", out, absent)
				}
			}
			if !slices.Equal(aheadOfProjects, tt.wantZonesGone) || !slices.Equal(fake.Deletions, tt.wantZonesGone) {
				t.Errorf("Cloud DNS deleted %v by the time 1-org's destroy deleted the projects and %v in all, want %v both times: every zone of the network project ahead of the project, and none when the project is kept or gone", aheadOfProjects, fake.Deletions, tt.wantZonesGone)
			}
			if tt.wantZonesGone != nil && (len(fake.ZoneMap[netProject]) != 0 || !slices.Contains(fake.Calls, "ChangeRecordSets("+netProject+", "+appsZone+", 0 additions, 1 deletions)")) {
				t.Errorf("the network project still holds the zones %v, or the apps zone's record went with no change of its own (its apex NS and SOA stay for the zone's deletion): Cloud DNS was asked %v", fake.ZoneMap[netProject], fake.Calls)
			}
			if tt.wantZonesGone == nil && slices.ContainsFunc(fake.Calls, func(call string) bool { return strings.HasPrefix(call, "Zones(") }) {
				t.Errorf("Cloud DNS was asked for the network project's zones, which this run has none to delete of by API: %v", fake.Calls)
			}
			if len(tofu.ran) != tt.wantRan {
				t.Errorf("%d tofu commands ran, want %d:\n%s", len(tofu.ran), tt.wantRan, strings.Join(tofu.ran, "\n"))
			}
			if tt.wantUnchanged && slices.ContainsFunc(tofu.ran, func(ran string) bool {
				return strings.Contains(ran, " state rm ") || strings.Contains(ran, " plan ") || strings.Contains(ran, " apply ") || strings.Contains(ran, " destroy ")
			}) {
				t.Errorf("tofu changed something on a destroy refused at its preconditions, want its state read and nothing else:\n%s", strings.Join(tofu.ran, "\n"))
			}
			journal, err := os.ReadFile(filepath.Join(dir, "JOURNAL.md"))
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantJournal == "" && string(journal) != "# Journal\n" {
				t.Errorf("the journal changed:\n%s", journal)
			}
			if tt.wantJournal != "" && !strings.HasSuffix(string(journal), tt.wantJournal) {
				t.Errorf("the journal is:\n%s\nwant it to end with %q", journal, tt.wantJournal)
			}
			// A hosting organization's destroy says nothing of a spend budget but the
			// epilogue's line on the root organization's, and deletes none.
			for _, absent := range []string{"Deleted the spend budget", "No spend budget", "spend budgets of billing account", `"imp organization"`} {
				if strings.Contains(out, absent) {
					t.Errorf("printed:\n%s\nwant it without %q", out, absent)
				}
			}
			if tt.oldBudget && (len(fake.SpendBudgets["012345-6789AB-CDEF01"]) != 1 || fake.SpendBudgets["012345-6789AB-CDEF01"][0].DisplayName != oldBudget.DisplayName || !fake.SpendBudgets["012345-6789AB-CDEF01"][0].Same(oldBudget)) {
				t.Errorf("the billing account holds %v after the destroy, want the earlier release's budget %v standing as it was", fake.SpendBudgets["012345-6789AB-CDEF01"], oldBudget)
			}
			if held := google.Policies[billingAccount][create.BillingUserRole]; !slices.Equal(held, tt.wantBillingUsers) {
				t.Errorf("Billing Account User on the billing account is %v after the destroy, want %v", held, tt.wantBillingUsers)
			}
			if destroying && !slices.Equal(billingAhead, tt.wantBillingUsers) {
				t.Errorf("Billing Account User on the billing account was %v by the time 1-org's destroy deleted the projects, want %v", billingAhead, tt.wantBillingUsers)
			}
			var wantRevokes []string
			if tt.wantRevoke != "" {
				wantRevokes = []string{"RevokeBillingAccount(012345-6789AB-CDEF01, roles/billing.user, " + tt.wantRevoke + ")"}
			}
			revokes := slices.DeleteFunc(slices.Clone(google.Calls), func(call string) bool { return !strings.HasPrefix(call, "RevokeBillingAccount(") })
			if !slices.Equal(revokes, wantRevokes) {
				t.Errorf("the billing account's policy was changed by %v, want %v", revokes, wantRevokes)
			}
			if tt.wantJournal != "" && !slices.Equal(billingReads, []string{"imr-root-gbl-core-c3d4"}) {
				t.Errorf("the billing account's members were read through seams billed to %q, want one read billed to the root project, where the Cloud Billing API is on", billingReads)
			}
		})
	}
}

// billedGoogle is the creation seam as opened billed to a quota project: it records the
// project each read of a billing account's members was billed to.
type billedGoogle struct {
	create.Google
	quotaProject string
	reads        *[]string
}

func (g billedGoogle) BillingAccountMembers(ctx context.Context, billingAccount, role string) ([]string, error) {
	*g.reads = append(*g.reads, g.quotaProject)

	return g.Google.BillingAccountMembers(ctx, billingAccount, role)
}

// TestOrgRegisterCapacity: register refuses the application the placement has no room
// for on the shared Spanner instance (the registered applications, one database each in
// stg and prd, against ten databases for every hundred processing units 2-spn declares;
// 100 when 2-spn's terraform.tfvars does not set them), naming the setting that grows it
// and the other way out, with the placement unchanged; a larger instance declared there
// has the room.
func TestOrgRegisterCapacity(t *testing.T) {
	t.Parallel()

	const refused = "register sixth: the placement declares 12 databases on the shared Spanner instance (6 applications, a database for each of stg and prd an application is placed in), and the instance holds 10 at 100 processing units (ten for every hundred below a node): raise processing_units in 2-spn/terraform.tfvars (every hundred units below a node hold ten more databases; a node, 1000 units, holds a hundred), or bedrock destroy an application the organization no longer needs, which frees its databases"
	tests := []struct {
		name string
		// spn is 2-spn/terraform.tfvars, none when empty (the variable's default).
		spn     string
		wantErr string
	}{
		{name: "the sixth application on the smallest instance is refused", wantErr: refused},
		{name: "two hundred processing units declared in 2-spn hold it", spn: "processing_units = 200\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			editPlacement(t, dir, func(p *org.Placement) {
				for i := len(p.Applications); i < 5; i++ {
					code := "app" + strconv.Itoa(i)
					p.Applications = append(p.Applications, org.Application{Code: code, Repository: code})
				}
			})
			if tt.spn != "" {
				if err := os.MkdirAll(filepath.Join(dir, "2-spn"), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "2-spn", "terraform.tfvars"), []byte(tt.spn), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			d := orgDeps(dir)
			checkout := appCheckout(t, "github.com/"+orgOrganization+"/sixth")
			_, err := execute(d, "", "org", "register", "sixth", "--dir", dir, checkout)
			placement, readErr := os.ReadFile(filepath.Join(dir, "placement.json"))
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Execute() error = %v, wantErr %q", err, tt.wantErr)
				}
				if strings.Contains(string(placement), `"sixth"`) {
					t.Errorf("placement.json changed on a refusal:\n%s", placement)
				}

				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if !strings.Contains(string(placement), `"code": "sixth"`) {
				t.Errorf("placement.json does not carry the sixth application:\n%s", placement)
			}
		})
	}
}

// TestOrgCheckCapacity: org check says, without failing, when the placement declares
// more databases on the shared Spanner instance than it holds, and nothing while it fits.
func TestOrgCheckCapacity(t *testing.T) {
	t.Parallel()

	const notice = "Spanner capacity: the placement declares 12 databases on the shared Spanner instance (6 applications, a database for each of stg and prd an application is placed in), and the instance holds 10 at 100 processing units"
	tests := []struct {
		name         string
		applications int
		wantNotice   bool
	}{
		{name: "past the instance: said", applications: 6, wantNotice: true},
		{name: "within it: nothing said", applications: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			editPlacement(t, dir, func(p *org.Placement) {
				for i := len(p.Applications); i < tt.applications; i++ {
					code := "app" + strconv.Itoa(i)
					p.Applications = append(p.Applications, org.Application{Code: code, Repository: code})
				}
			})
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			code, out := runOrg(t, "org", "check", "--dir", dir)
			if code != 0 {
				t.Fatalf("org check: exit %d, want 0:\n%s", code, out)
			}
			if strings.Contains(out, notice) != tt.wantNotice {
				t.Errorf("output carries the notice: %v, want %v:\n%s", !tt.wantNotice, tt.wantNotice, out)
			}
		})
	}
}

// TestOrgRegisterAdopted: register asks GitHub whether the application's repository
// exists; one that does is recorded adopted, so 1-org adopts it on its first apply instead
// of making it, and the render lists it; one that does not is made; a refusal to read
// stops the registration.
func TestOrgRegisterAdopted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		repository  string
		exists      bool
		refuse      bool
		wantAdopted bool
		wantErr     string
	}{
		{name: "an existing repository is adopted", repository: "quill", exists: true, wantAdopted: true},
		{name: "a repository not on GitHub yet is made", repository: "quill-service"},
		{name: "GitHub unreadable", repository: "quill", refuse: true, wantErr: "reading whether " + orgOrganization + "/quill exists on GitHub, which decides whether 1-org adopts the repository or makes it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := orgRepo(t)
			if code, out := runOrg(t, "org", "new", dir); code != 0 {
				t.Fatalf("org new: %d %s", code, out)
			}
			server := githubtest.New(t)
			if tt.exists {
				server.AddRepo(orgOrganization, tt.repository, &githubtest.Repo{})
			}
			d := orgDeps(dir)
			d.github = func(context.Context) (*github.Client, error) {
				if tt.refuse {
					return nil, errors.New("no token in this test")
				}

				return server.Client(), nil
			}
			out, err := execute(d, "", "org", "register", "quill", "--dir", dir, appCheckout(t, "github.com/"+orgOrganization+"/"+tt.repository))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("org register error = %v, want %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("org register error = %v; output:\n%s", err, out)
			}
			adoptedLine := orgOrganization + "/" + tt.repository + " exists on GitHub already: 1-org adopts the repository on its first apply (adopted in placement.json) instead of making it; a ruleset or Environment made on it by hand is imported by hand first (1-org/README.md)."
			if strings.Contains(out, adoptedLine) != tt.wantAdopted {
				t.Errorf("adopted line printed = %v, want %v:\n%s", !tt.wantAdopted, tt.wantAdopted, out)
			}
			p, err := org.ReadPlacement(filepath.Join(dir, "placement.json"))
			if err != nil {
				t.Fatal(err)
			}
			if got := p.Adopted(); slices.Contains(got, "quill") != tt.wantAdopted {
				t.Errorf("Adopted() = %v, want quill adopted %v", got, tt.wantAdopted)
			}
			tfvars, err := os.ReadFile(filepath.Join(dir, "1-org", "applications.auto.tfvars"))
			if err != nil {
				t.Fatal(err)
			}
			// The fixture registers beacon adopted already.
			want := `adopted_applications = ["beacon"]`
			if tt.wantAdopted {
				want = `adopted_applications = ["beacon", "quill"]`
			}
			if !strings.Contains(string(tfvars), want) {
				t.Errorf("1-org/applications.auto.tfvars lacks %q:\n%s", want, tfvars)
			}
		})
	}
}
