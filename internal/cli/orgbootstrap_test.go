package cli

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/bedrock/internal/deploy"
	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/github/githubtest"
	"github.com/impulseframework/bedrock/internal/org"
	rootorg "github.com/impulseframework/bedrock/internal/root"
	"github.com/impulseframework/bedrock/internal/root/roottest"
)

// fakeDiscovery is what the bootstrap's credentials see in tests.
type fakeDiscovery struct {
	account string
	// accountErr is what Account answers in place of the account: Google not saying
	// whose the credentials are.
	accountErr error
	orgs       []rootorg.Organization
	billing    []rootorg.BillingAccount
}

func (f *fakeDiscovery) open(context.Context) (rootorg.Discovery, error) {
	return f, nil
}

func (f *fakeDiscovery) Account(context.Context) (string, error) {
	if f.accountErr != nil {
		return "", f.accountErr
	}

	return f.account, nil
}

func (f *fakeDiscovery) Organizations(context.Context) ([]rootorg.Organization, error) {
	return f.orgs, nil
}

func (f *fakeDiscovery) BillingAccounts(context.Context) ([]rootorg.BillingAccount, error) {
	return f.billing, nil
}

func (*fakeDiscovery) Close() error {
	return nil
}

// allPermissions answers every permission asked about, as the break-glass account holds
// them.
type allPermissions struct{}

func (allPermissions) OrganizationPermissions(_ context.Context, _ string, permissions []string) ([]string, error) {
	return permissions, nil
}

func (allPermissions) BillingAccountPermissions(_ context.Context, _ string, permissions []string) ([]string, error) {
	return permissions, nil
}

func (allPermissions) Close() error {
	return nil
}

// noWait is the clients' waiting in tests: none.
func noWait(context.Context, time.Duration) error {
	return nil
}

// bootstrapWorld is the lab before the bootstrap: nothing on Google Cloud, GitHub's
// stand-in with the Bot Account an owner of imp-example and the Cloud Build app installed,
// one organization and one billing account in the credentials' sight, and the three apps
// the organization brings, their keys in files. No library is listed, so the
// infrastructure app holds nothing on the organization's secrets, and GitHub's stand-in
// refuses them. It answers the deps, the stand-ins and the flags that bring the apps.
func bootstrapWorld(t *testing.T) (deps, *roottest.Fake, *githubtest.Server, []string) {
	t.Helper()

	fake := roottest.New()
	// The folder and the project are made as the break-glass account.
	fake.Creator = "user:bedrock@imp.example"
	fake.Landed = rootorg.ExportTables("012345-6789AB-CDEF01")
	srv := githubtest.New(t)
	srv.Login = "imp-bot"
	srv.Memberships["imp-example"] = "admin"
	srv.OrgSecretsRefused["imp-example"] = true
	srv.PublicApps["google-cloud-build"] = github.App{ID: 10529, Slug: "google-cloud-build", Name: "Google Cloud Build"}
	srv.OrgInstallations["imp-example"] = []github.OrgInstallation{{ID: 55, AppID: 10529, AppSlug: "google-cloud-build", RepositorySelection: github.AllRepositories}}
	disc := &fakeDiscovery{
		account: "bedrock@imp.example",
		orgs:    []rootorg.Organization{{ID: "123456789012", Domain: "imp.example", DirectoryCustomerID: "C0a1b2c3d"}},
		billing: []rootorg.BillingAccount{{ID: "012345-6789AB-CDEF01", DisplayName: "Imp Billing", Open: true}},
	}
	clients := &rootorg.Clients{
		GitHub: func(token string) *github.Client { return github.New(srv.URL, token) },
		Permissions: func(context.Context) (org.PermissionTester, error) {
			return allPermissions{}, nil
		},
		Discovery: disc.open,
		Sleep:     noWait,
	}
	fake.Clients(clients)
	d := orgDeps("")
	d.org.root = clients
	d.deploy = &deploy.Clients{Secrets: func(context.Context) (deploy.Secrets, error) { return fake, nil }}
	keys := t.TempDir()
	var flags []string
	for i, m := range (&org.Placement{GithubOrganization: "imp-example"}).AppManifests() {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
		id := int64(5000 + i)
		srv.Apps[fmt.Sprint(id)] = &githubtest.App{
			Key:           &key.PublicKey,
			Record:        github.App{ID: id, Slug: m.Name, Name: m.Name, Owner: github.Account{Login: "imp-example", Type: "Organization"}, Permissions: m.Permissions, PEM: string(keyPEM)},
			Installations: []github.Installation{{ID: id + 1, AppID: id, Account: github.Account{Login: "imp-example", Type: "Organization"}, RepositorySelection: github.AllRepositories}},
		}
		file := filepath.Join(keys, string(m.Role)+".pem")
		if err := os.WriteFile(file, keyPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		flags = append(flags, "--"+string(m.Role)+"-app", fmt.Sprint(id), "--"+string(m.Role)+"-key", file)
	}

	return d, fake, srv, flags
}

// TestOrgBootstrap: with the flags and GITHUB_TOKEN set and no terminal, the bootstrap
// drafts the placement from the discovery and the flags, makes the root organization with
// the apps brought, renders and pushes the repository, and says what follows; a run again
// in the same directory finishes from the record and takes no naming flag.
func TestOrgBootstrap(t *testing.T) {
	// No t.Parallel(): the Bot Account's token is read from the process environment.
	t.Setenv(github.TokenEnv, "test-token")
	d, fake, srv, brought := bootstrapWorld(t)
	dir := filepath.Join(t.TempDir(), "imr-root-infrastructure")
	args := append([]string{"org", "bootstrap", dir, "--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500", "--domain", "clientbay.example", "--key-operator", "group:key-operators@imp.example", "--label", "bedrock-lab=true", "--no-browser"}, brought...)
	out, err := execute(d, "", args...)
	if err != nil {
		t.Fatalf("org bootstrap = %v; printed:\n%s", err, out)
	}
	for _, want := range []string{
		"Drafted the imr root organization: Google Cloud organization imp.example (123456789012), billing account 012345-6789AB-CDEF01, GitHub organization imp-example, region us-central1 (uc1), bedrock " + headVersion + ", as bedrock@imp.example.",
		"The token is imp-bot's, an owner of imp-example: the Bot Account.",
		"Created the folder imr at the organization node: 900000000001.",
		"the infrastructure app: App 5000 (imp-example-infrastructure), brought, holds what bedrock declares and is installed on imp-example.",
		"Created the repository imp-example/imr-root-infrastructure, private.",
		"Renamed the branch main of imp-example/imr-root-infrastructure to master, the default branch placement.json names.",
		"zones: creates the zone imr-root-gbl-dns-clientbay-example for clientbay.example",
		"Bootstrapped the imr root organization as bedrock@imp.example",
		"Next, each where it happens:",
		"clone imp-example/imr-root-infrastructure (git clone https://github.com/imp-example/imr-root-infrastructure.git), which holds what " + dir + " holds, at its first commit.",
		dir + " holds the files pushed; clone the repository to go on from it: git clone https://github.com/imp-example/imr-root-infrastructure.git",
		"The break-glass account keeps Folder Admin on the folder imr, its key for a recovery by hand,\nand on the root project BigQuery Admin, for the export, and Service Usage Consumer",
		"Granted the break-glass account (bedrock@imp.example) Folder Creator and Project Creator at the organization node, for the organization's folder and the root project; both stay after the bootstrap.",
		"quota its checks at a terminal bill to the project. At the organization node it holds\nOrganization Administrator, granted by hand; the Folder Creator and Project Creator a\nbootstrap grants it there, to make the folder and the root project, stay until a person takes\nthem off. On the billing account it holds Billing Account Administrator, granted by hand.\nNothing of bedrock's takes any of these off (README.md, \"Several organizations\"). Nothing else\nis done by hand, apart from the organization's Essential Contact where a notice above says it\nhas none (README.md, \"Bootstrapped by one command\", step 2).",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("printed:\n%s\nwant it to contain %q", out, want)
		}
	}
	p, err := org.ReadPlacement(filepath.Join(dir, "placement.json"))
	if err != nil {
		t.Fatalf("the placement the bootstrap wrote: %v", err)
	}
	if !strings.HasPrefix(p.Projects[org.RootProjectKey], "imr-root-gbl-core-") || p.StateBucket == "" || p.GithubInfrastructureAppID != "5000" || p.GithubReleaseAppSlug != "imp-example-release" || p.BedrockVersion != headVersion || p.GithubBotAccount != "imp-bot" || p.Labels["bedrock-lab"] != "true" {
		t.Errorf("the placement: project %q, bucket %q, infrastructure app %q, release slug %q, bedrock %q, bot %q, labels %v", p.Projects[org.RootProjectKey], p.StateBucket, p.GithubInfrastructureAppID, p.GithubReleaseAppSlug, p.BedrockVersion, p.GithubBotAccount, p.Labels)
	}
	if !slices.Contains(srv.Created, "imp-example/imr-root-infrastructure") {
		t.Errorf("the repository was not made: %v", srv.Created)
	}
	if !fake.Projects[p.Projects[org.RootProjectKey]] {
		t.Errorf("the project is not there: %v", fake.Projects)
	}
	if p.OrganizationsMonthlyBudget != 1000 {
		t.Errorf("the placement names organizationsMonthlyBudget %d, want 1000", p.OrganizationsMonthlyBudget)
	}
	assertOrganizationsBudget(t, fake)

	out, err = execute(d, "", "org", "bootstrap", dir, "--no-browser")
	if err != nil {
		t.Fatalf("org bootstrap again = %v; printed:\n%s", err, out)
	}
	for _, want := range []string{
		"records the imr root organization: the bootstrap makes what it names, and finishes what an earlier run left.",
		"The project " + p.Projects[org.RootProjectKey] + " exists.",
		"The root organization stands as placement.json says: nothing to change.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the run again printed:\n%s\nwant it to contain %q", out, want)
		}
	}
	_, err = execute(d, "", "org", "bootstrap", dir, "--prefix", "imr", "--monthly-budget", "1500", "--no-browser")
	if want := "already records the imr root organization, and names everything: run again without --monthly-budget, --prefix, or start in an empty directory"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("org bootstrap with a naming flag = %v, want %q", err, want)
	}
	// Each of these names what the file records too, and counts when it was given,
	// whatever the value: --region us-central1 is the default, named.
	for _, flag := range [][]string{{"--region", "us-central1"}, {"--monthly-budget", "2000"}, {"--organizations-monthly-budget", "1000"}, {"--default-branch", "main"}, {"--approving-reviews", "2"}} {
		_, err = execute(d, "", "org", "bootstrap", dir, flag[0], flag[1], "--no-browser")
		if want := "already records the imr root organization, and names everything: run again without " + flag[0] + ", or start in an empty directory"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("org bootstrap with %s %s = %v, want %q", flag[0], flag[1], err, want)
		}
	}
}

// TestOrgBootstrapNoBudget: with no terminal and no --monthly-budget, the bootstrap
// finishes, and the root organization names no spend budget on the whole billing account
// and keeps none; the one on the organizations' folders stands.
func TestOrgBootstrapNoBudget(t *testing.T) {
	// No t.Parallel(): the Bot Account's token is read from the process environment.
	t.Setenv(github.TokenEnv, "test-token")
	d, fake, _, brought := bootstrapWorld(t)
	dir := filepath.Join(t.TempDir(), "imr-root-infrastructure")
	out, err := execute(d, "", append([]string{"org", "bootstrap", dir, "--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--no-browser"}, brought...)...)
	if err != nil {
		t.Fatalf("org bootstrap = %v; printed:\n%s", err, out)
	}
	if !strings.Contains(out, "Bootstrapped the imr root organization as bedrock@imp.example") {
		t.Errorf("printed:\n%s\nwant the bootstrap finished", out)
	}
	assertNoBudgetNamed(t, dir)
	for _, b := range fake.SpendBudgets["012345-6789AB-CDEF01"] {
		if b.DisplayName == org.TotalBudgetName("imr") {
			t.Errorf("the billing account holds the budget %+v, want none named %q", b, org.TotalBudgetName("imr"))
		}
	}
	assertOrganizationsBudget(t, fake)
}

// assertOrganizationsBudget fails the test unless the billing account holds the spend
// budget on the organizations' folders, 1000 a month, on the root organization's folder
// alone: the bootstrap's, before any hosting organization is created.
func assertOrganizationsBudget(t *testing.T, fake *roottest.Fake) {
	t.Helper()

	name := org.OrganizationsBudgetName("imr")
	for _, b := range fake.SpendBudgets["012345-6789AB-CDEF01"] {
		if b.DisplayName != name {
			continue
		}
		if b.Units != 1000 || !slices.Equal(b.Ancestors, []string{"folders/900000000001"}) {
			t.Errorf("the billing account holds the budget %+v, want %q of 1000 a month on folders/900000000001 alone", b, name)
		}

		return
	}
	t.Errorf("the billing account holds %+v, want the budget %q", fake.SpendBudgets["012345-6789AB-CDEF01"], name)
}

// assertNoBudgetNamed fails the test when the placement.json the bootstrap wrote in dir
// names a monthlyBudget.
func assertNoBudgetNamed(t *testing.T, dir string) {
	t.Helper()

	written, err := os.ReadFile(filepath.Join(dir, "placement.json"))
	if err != nil {
		t.Fatalf("the placement the bootstrap wrote: %v", err)
	}
	if strings.Contains(string(written), `"monthlyBudget"`) {
		t.Errorf("the placement the bootstrap wrote names a monthlyBudget:\n%s", written)
	}
}

// TestOrgBootstrapPrompts: at a terminal, the prefix, the GitHub organization and the
// spend budget on the organizations' folders are asked for and the token is typed without
// echo; the spend budget on the whole billing account is not asked for, and with no
// --monthly-budget the root organization names none. An answer that is not a positive
// whole number is refused.
func TestOrgBootstrapPrompts(t *testing.T) {
	t.Setenv(github.TokenEnv, "")
	d, _, _, brought := bootstrapWorld(t)
	d.interactive = always
	d.readSecret = func(w io.Writer, question string) ([]byte, error) {
		fmt.Fprint(w, question)

		return []byte("test-token\n"), nil
	}
	dir := filepath.Join(t.TempDir(), "imr-root-infrastructure")
	out, err := execute(d, "imr\nimp-example\n1000\n", append([]string{"org", "bootstrap", dir, "--no-browser"}, brought...)...)
	if err != nil {
		t.Fatalf("org bootstrap = %v; printed:\n%s", err, out)
	}
	for _, want := range []string{
		"The prefix the root organization's names start with (2 to 4 lowercase characters, a letter first):",
		"The GitHub organization's login (the Bot Account is an owner of it):",
		"The spend budget on the organization's folder and each of its hosting organizations' folders, in whole units of the billing account's currency a month (alerts at 50, 90 and 100 percent of it go to the account's administrators and users):",
		"The GitHub Bot Account's token (a classic personal access token; it goes into Secret Manager and nowhere else): ",
		"Bootstrapped the imr root organization as bedrock@imp.example",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("printed:\n%s\nwant it to contain %q", out, want)
		}
	}
	if absent := "The spend budget on the whole billing account"; strings.Contains(out, absent) {
		t.Errorf("printed:\n%s\nwant no question about the spend budget (%q)", out, absent)
	}
	assertNoBudgetNamed(t, dir)
	written, err := os.ReadFile(filepath.Join(dir, "placement.json"))
	if err != nil || !strings.Contains(string(written), `"organizationsMonthlyBudget": 1000`) {
		t.Errorf("the placement the bootstrap wrote (%v):\n%s\nwant it to name \"organizationsMonthlyBudget\": 1000", err, written)
	}

	other := filepath.Join(t.TempDir(), "imr-root-infrastructure")
	out, err = execute(d, "imr\nimp-example\nabc\n", append([]string{"org", "bootstrap", other, "--no-browser"}, brought...)...)
	if want := `"abc" is not a positive whole number for --organizations-monthly-budget`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("org bootstrap answering abc = %v, want %q; printed:\n%s", err, want, out)
	}
}

// TestOrgBootstrapRefusals: what the command refuses before anything is made, and why.
func TestOrgBootstrapRefusals(t *testing.T) {
	t.Setenv(github.TokenEnv, "test-token")
	tests := []struct {
		name    string
		prepare func(d *deps)
		env     string
		args    []string
		wantErr string
	}{
		{name: "no prefix and no terminal", args: []string{"--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500"}, wantErr: "no --prefix given and no terminal to ask on"},
		{name: "no GitHub organization and no terminal", args: []string{"--prefix", "imr"}, wantErr: "no --github-organization given and no terminal to ask on"},
		{name: "no organizations' budget and no terminal", args: []string{"--prefix", "imr", "--github-organization", "imp-example", "--monthly-budget", "1500"}, wantErr: "no --organizations-monthly-budget given and no terminal to ask on"},
		{name: "an organizations' budget that is not positive", args: []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "-5"}, wantErr: "--organizations-monthly-budget -5 is not a positive whole number"},
		{name: "no token and no terminal", env: "none", args: []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500"}, wantErr: "no token of the GitHub Bot Account: set GITHUB_TOKEN to a classic personal access token of the Bot Account"},
		{
			name: "several organizations and no terminal",
			prepare: func(d *deps) {
				d.org.root.Discovery = (&fakeDiscovery{account: "bedrock@imp.example", orgs: []rootorg.Organization{{ID: "123456789012", Domain: "imp.example"}, {ID: "210987654321", Domain: "other.example"}}, billing: []rootorg.BillingAccount{{ID: "012345-6789AB-CDEF01", Open: true}}}).open
			},
			args:    []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500"},
			wantErr: "these credentials see 2 Google Cloud organizations and no terminal is here to choose on: pass --organization, one of 123456789012 (imp.example), 210987654321 (other.example)",
		},
		{
			name: "an organization the credentials do not see",
			args: []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500", "--organization", "other.example"}, wantErr: "--organization other.example is none these credentials see: 123456789012 (imp.example)",
		},
		{
			name: "no open billing account",
			prepare: func(d *deps) {
				d.org.root.Discovery = (&fakeDiscovery{account: "bedrock@imp.example", orgs: []rootorg.Organization{{ID: "123456789012", Domain: "imp.example"}}}).open
			},
			args:    []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500"},
			wantErr: "these credentials see no open billing account: the break-glass account holds Billing Account Administrator on the one the organization's projects link to",
		},
		{name: "a prefix that breaks the rule", args: []string{"--prefix", "Imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500"}, wantErr: `prefix "Imr" is not 2 to 4 lowercase alphanumeric characters starting with a letter`},
		{name: "a domain that is not bare", args: []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500", "--domain", "ClientBay.example"}, wantErr: `domains names "ClientBay.example", which is not a bare lowercase domain`},
		{name: "a region of another shape", args: []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500", "--region", "global"}, wantErr: `"global" is not a region name of the shape <area>-<direction><number> (us-central1)`},
		{name: "an app brought without its key", args: []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500", "--deployer-app", "5001"}, wantErr: "--deployer-app and --deployer-key go together: the App ID of the deployer app and the file holding its private key"},
		{
			name:    "a bedrock built from a checkout",
			prepare: func(d *deps) { d.version = nil },
			args:    []string{"--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500"},
			wantErr: "this bedrock is (devel), which no placement can pin, and the root organization's triggers fetch the bedrock placement.json pins",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.env == "none" {
				t.Setenv(github.TokenEnv, "")
			}
			d, fake, _, _ := bootstrapWorld(t)
			if tt.prepare != nil {
				tt.prepare(&d)
			}
			dir := filepath.Join(t.TempDir(), "imr-root-infrastructure")
			out, err := execute(d, "", append([]string{"org", "bootstrap", dir, "--no-browser"}, tt.args...)...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("org bootstrap = %v, want %q; printed:\n%s", err, tt.wantErr, out)
			}
			if len(fake.Projects) > 0 || len(fake.Folders) > 0 {
				t.Errorf("something was made: %v %v", fake.Projects, fake.Folders)
			}
		})
	}
}

// anotherAccountRefusal is the refusal of a run whose credentials are alice@imp.example's in
// a directory whose placement.json names bedrock@imp.example as the break-glass account.
func anotherAccountRefusal(dir string) string {
	return "these credentials are alice@imp.example's, but " + filepath.Join(dir, "placement.json") + " names bedrock@imp.example as the break-glass account (breakGlassAccount), and the bootstrap runs as that account alone. This run made and granted nothing: sign in as bedrock@imp.example (gcloud auth application-default login) and run bedrock org bootstrap again in the same directory"
}

// TestOrgBootstrapRunAgainAsAnotherAccount: after a whole first run as the break-glass
// account, a run again in the same directory with another account's credentials stops
// before the token and the permission test, naming both accounts, and asks nothing of
// Google Cloud.
func TestOrgBootstrapRunAgainAsAnotherAccount(t *testing.T) {
	// No t.Parallel(): the Bot Account's token is read from the process environment.
	t.Setenv(github.TokenEnv, "test-token")
	d, fake, _, brought := bootstrapWorld(t)
	dir := filepath.Join(t.TempDir(), "imr-root-infrastructure")
	args := append([]string{"org", "bootstrap", dir, "--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500", "--no-browser"}, brought...)
	if out, err := execute(d, "", args...); err != nil {
		t.Fatalf("org bootstrap = %v; printed:\n%s", err, out)
	}
	d.org.root.Discovery = (&fakeDiscovery{
		account: "alice@imp.example",
		orgs:    []rootorg.Organization{{ID: "123456789012", Domain: "imp.example", DirectoryCustomerID: "C0a1b2c3d"}},
		billing: []rootorg.BillingAccount{{ID: "012345-6789AB-CDEF01", DisplayName: "Imp Billing", Open: true}},
	}).open
	calls := len(fake.Calls)

	out, err := execute(d, "", "org", "bootstrap", dir, "--no-browser")
	if want := anotherAccountRefusal(dir); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("org bootstrap again as another account = %v, want %q; printed:\n%s", err, want, out)
	}
	if len(fake.Calls) > calls {
		t.Errorf("the run again as another account asked Google Cloud %v", fake.Calls[calls:])
	}
	for _, unwanted := range []string{"The token is", "These credentials hold every permission"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("the run again as another account printed:\n%s\nwant it not to contain %q", out, unwanted)
		}
	}
}

// writtenPlacement is a directory holding the placement.json of a root organization whose
// break-glass account is bedrock@imp.example, as a run that stopped or a person leaves it,
// with nothing made on Google Cloud.
func writtenPlacement(t *testing.T) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "imr-root-infrastructure")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	p := &org.Placement{
		Kind: org.RootKind, Prefix: "imr", OrganizationDomain: "imp.example", OrganizationID: "123456789012", DirectoryCustomerID: "C0a1b2c3d",
		BillingAccount: "012345-6789AB-CDEF01", MonthlyBudget: 1500, OrganizationsMonthlyBudget: 1000, BreakGlassAccount: "bedrock@imp.example", GithubOrganization: "imp-example", GithubDefaultBranch: "master",
		SourceRepo: "imr-root-infrastructure", Regions: []org.Region{{Name: "us-central1", Code: "uc1"}},
		Domains: map[string]org.Domain{"clientbay.example": {}}, KeyOperators: []string{"group:key-operators@imp.example"},
		BedrockVersion: "v0.5.0", BedrockSHA256: strings.Repeat("ab", 32), Labels: map[string]string{"bedrock-lab": "true"},
	}
	if err := p.Write(filepath.Join(dir, "placement.json")); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestOrgBootstrapPlacementOfAnotherAccount: in a directory whose placement.json names
// another break-glass account than the credentials are, nothing standing yet, the run stops
// before the token is read and before anything is granted or made; when Google does not say
// whose the credentials are, the run ends with that.
func TestOrgBootstrapPlacementOfAnotherAccount(t *testing.T) {
	tests := []struct {
		name      string
		token     string
		discovery *fakeDiscovery
		wantErr   func(dir string) string
	}{
		{name: "another account", token: "test-token", discovery: &fakeDiscovery{account: "alice@imp.example"}, wantErr: anotherAccountRefusal},
		{name: "another account and no token", discovery: &fakeDiscovery{account: "alice@imp.example"}, wantErr: anotherAccountRefusal},
		{
			name:      "an account Google does not name",
			token:     "test-token",
			discovery: &fakeDiscovery{accountErr: errors.New("Google did not say whose credentials these are")},
			wantErr: func(string) string {
				return "Google did not say whose credentials these are"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Not parallel: the Bot Account's token is read from the process environment.
			t.Setenv(github.TokenEnv, tt.token)
			d, fake, _, brought := bootstrapWorld(t)
			d.org.root.Discovery = tt.discovery.open
			dir := writtenPlacement(t)
			calls := len(fake.Calls)

			out, err := execute(d, "", append([]string{"org", "bootstrap", dir, "--no-browser"}, brought...)...)
			if want := tt.wantErr(dir); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("org bootstrap = %v, want %q; printed:\n%s", err, want, out)
			}
			if len(fake.Calls) > calls {
				t.Errorf("the run asked Google Cloud %v", fake.Calls[calls:])
			}
			if slices.ContainsFunc(fake.Calls, func(call string) bool {
				return strings.HasPrefix(call, "GrantOrganization(") || strings.HasPrefix(call, "CreateFolder(")
			}) || len(fake.Folders) > 0 {
				t.Errorf("something was granted or made: %v %v", fake.Calls, fake.Folders)
			}
		})
	}
}

// TestOrgBootstrapStoppedFirstRun: a first run as the break-glass account that stopped in
// the making of the folder, after its grants at the organization node, left placement.json
// in its directory. In that directory a run as another account is refused, naming both,
// and nothing is granted to it; a run as the break-glass account with a naming flag is
// refused; a run as the break-glass account without one finishes the root organization.
func TestOrgBootstrapStoppedFirstRun(t *testing.T) {
	// No t.Parallel(): the Bot Account's token is read from the process environment.
	t.Setenv(github.TokenEnv, "test-token")
	d, fake, _, brought := bootstrapWorld(t)
	breakGlass := d.org.root.Discovery
	dir := filepath.Join(t.TempDir(), "imr-root-infrastructure")
	fake.Refuse["CreateFolder"] = errors.New("the organization has reached its folder limit")
	args := append([]string{"org", "bootstrap", dir, "--prefix", "imr", "--github-organization", "imp-example", "--organizations-monthly-budget", "1000", "--monthly-budget", "1500", "--no-browser"}, brought...)
	if out, err := execute(d, "", args...); err == nil || !strings.Contains(err.Error(), "the organization has reached its folder limit") {
		t.Fatalf("the first run = %v, want the refusal of the folder; printed:\n%s", err, out)
	}
	delete(fake.Refuse, "CreateFolder")

	d.org.root.Discovery = (&fakeDiscovery{account: "alice@imp.example"}).open
	out, err := execute(d, "", append([]string{"org", "bootstrap", dir, "--no-browser"}, brought...)...)
	if want := anotherAccountRefusal(dir); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("the run as another account = %v, want %q; printed:\n%s", err, want, out)
	}
	node := fake.Policies["organizations/123456789012"]
	if !slices.ContainsFunc(node, func(b org.Binding) bool {
		return b.Role == "roles/resourcemanager.folderCreator" && slices.Contains(b.Members, "user:bedrock@imp.example")
	}) {
		t.Errorf("the first run did not stop after its grants at the organization node: %+v", node)
	}
	for _, b := range node {
		for _, member := range b.Members {
			if member != "user:bedrock@imp.example" {
				t.Errorf("the organization node grants %s to %s, want grants to the break-glass account alone", b.Role, member)
			}
		}
	}

	d.org.root.Discovery = breakGlass
	_, err = execute(d, "", append([]string{"org", "bootstrap", dir, "--prefix", "imr", "--no-browser"}, brought...)...)
	if want := "already records the imr root organization, and names everything"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("the run with a naming flag = %v, want %q", err, want)
	}
	out, err = execute(d, "", append([]string{"org", "bootstrap", dir, "--no-browser"}, brought...)...)
	if err != nil {
		t.Fatalf("the run again as the break-glass account = %v; printed:\n%s", err, out)
	}
	if want := "Bootstrapped the imr root organization as bedrock@imp.example"; !strings.Contains(out, want) {
		t.Errorf("the run again as the break-glass account printed:\n%s\nwant it to contain %q", out, want)
	}
}
