package root_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/github/githubtest"
	"github.com/impulseframework/bedrock/internal/org"
	"github.com/impulseframework/bedrock/internal/root"
	"github.com/impulseframework/bedrock/internal/root/roottest"
)

// granted answers every permission asked about.
type granted struct{}

func (granted) OrganizationPermissions(_ context.Context, _ string, permissions []string) ([]string, error) {
	return permissions, nil
}

func (granted) BillingAccountPermissions(_ context.Context, _ string, permissions []string) ([]string, error) {
	return permissions, nil
}

func (granted) Close() error {
	return nil
}

// draft is the placement as the command drafts it from the flags, the discovery and the
// prompts, before the bootstrap fills it.
func draft() *org.Placement {
	return &org.Placement{
		Kind: org.RootKind, Prefix: "imr", OrganizationDomain: "imp.example", OrganizationID: "123456789012", DirectoryCustomerID: "C0a1b2c3d",
		BillingAccount: "012345-6789AB-CDEF01", MonthlyBudget: 1500, OrganizationsMonthlyBudget: 1000, BreakGlassAccount: "bedrock@imp.example", GithubOrganization: "imp-example", GithubDefaultBranch: "master",
		SourceRepo: "imr-root-infrastructure", Regions: []org.Region{{Name: "us-central1", Code: "uc1"}},
		Domains: map[string]org.Domain{"clientbay.example": {}}, KeyOperators: []string{"group:key-operators@imp.example"},
		BedrockVersion: "v0.5.0", BedrockSHA256: strings.Repeat("ab", 32), Labels: map[string]string{"bedrock-lab": "true"},
	}
}

// keyPair is an app's key: the PEM the bootstrap stores and the public key GitHub's
// stand-in verifies with.
func keyPair(t *testing.T) ([]byte, *rsa.PublicKey) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), &key.PublicKey
}

// registerApp puts an app into GitHub's stand-in, installed on the organization when
// installed is set, and answers its PEM.
func registerApp(t *testing.T, srv *githubtest.Server, m org.AppManifest, id int64, installed bool) []byte {
	t.Helper()

	keyPEM, public := keyPair(t)
	app := &githubtest.App{
		Key:    public,
		Record: github.App{ID: id, Slug: m.Name, Name: m.Name, Owner: github.Account{Login: "imp-example", Type: "Organization"}, Permissions: m.Permissions, PEM: string(keyPEM)},
	}
	if installed {
		app.Installations = []github.Installation{{ID: id + 1, AppID: id, Account: github.Account{Login: "imp-example", Type: "Organization"}, RepositorySelection: github.AllRepositories}}
	}
	srv.Update(func() { srv.Apps[fmt.Sprint(id)] = app })

	return keyPEM
}

// bootstrapWorld is the lab before the bootstrap: nothing on Google Cloud, the GitHub
// organization with the Bot Account as an owner and the Cloud Build app installed. The
// draft lists no library, so the infrastructure app the bootstrap makes holds nothing on
// the organization's secrets, and GitHub's stand-in refuses them.
func bootstrapWorld(t *testing.T) (*roottest.Fake, *githubtest.Server, *root.Clients) {
	t.Helper()

	fake := roottest.New()
	// The folder and the project are made as the break-glass account, which holds
	// Organization Administrator alone at the organization node.
	fake.Creator = "user:bedrock@imp.example"
	// The billing export, as a person points it at the dataset after the bootstrap.
	fake.Landed = root.ExportTables("012345-6789AB-CDEF01")
	srv := githubtest.New(t)
	srv.Login = "imp-bot"
	srv.Memberships["imp-example"] = "admin"
	srv.OrgSecretsRefused["imp-example"] = true
	srv.PublicApps["google-cloud-build"] = github.App{ID: 10529, Slug: "google-cloud-build", Name: "Google Cloud Build"}
	srv.OrgInstallations["imp-example"] = []github.OrgInstallation{{ID: 55, AppID: 10529, AppSlug: "google-cloud-build", RepositorySelection: github.AllRepositories}}
	clients := &root.Clients{
		GitHub:      func(token string) *github.Client { return github.New(srv.URL, token) },
		Permissions: func(context.Context) (org.PermissionTester, error) { return granted{}, nil },
		Sleep:       func(context.Context, time.Duration) error { return nil },
	}
	fake.Clients(clients)

	return fake, srv, clients
}

// TestBootstrapBroughtApps: with the three apps brought, the bootstrap makes the folder,
// the project, the bucket and the four secrets, holds each app to its manifest, pins each
// key, finds the Cloud Build installation, makes and pushes the repository, makes the
// rest through the engine, takes its own Owner off the root project and its Folder
// Editor off the folder, and leaves a clean check.
func TestBootstrapBroughtApps(t *testing.T) {
	t.Parallel()

	fake, srv, clients := bootstrapWorld(t)
	p := draft()
	brought := map[org.AppRole]root.BroughtApp{}
	for i, m := range p.AppManifests() {
		id := int64(5000 + i)
		keyPEM := registerApp(t, srv, m, id, true)
		brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(id), Key: keyPEM}
	}
	dir := t.TempDir()
	var out bytes.Buffer
	res, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	project := res.Placement.Projects[org.RootProjectKey]
	if !strings.HasPrefix(project, "imr-root-gbl-core-") || res.Placement.StateBucket != "imr-root-gbl-state-"+strings.TrimPrefix(project, "imr-root-gbl-core-") || res.Placement.ProjectNumbers[org.RootProjectKey] == "" {
		t.Errorf("project %q, bucket %q, numbers %v", project, res.Placement.StateBucket, res.Placement.ProjectNumbers)
	}
	if res.Placement.GithubBotAccount != "imp-bot" || res.Placement.CloudBuildInstallationID != "55" || res.Placement.CloudBuildTokenSecretVersion != "projects/"+project+"/secrets/imr-root-gbl-github-token/versions/current" || res.Placement.GithubTokenVersion != "1" {
		t.Errorf("bot %q, installation %q, token %q pinned %q", res.Placement.GithubBotAccount, res.Placement.CloudBuildInstallationID, res.Placement.CloudBuildTokenSecretVersion, res.Placement.GithubTokenVersion)
	}
	if res.Placement.GithubInfrastructureAppID != "5000" || res.Placement.GithubDeployerAppID != "5001" || res.Placement.GithubReleaseAppID != "5002" || res.Placement.GithubReleaseAppSlug != "imp-example-release" {
		t.Errorf("apps %q %q %q %q", res.Placement.GithubInfrastructureAppID, res.Placement.GithubDeployerAppID, res.Placement.GithubReleaseAppID, res.Placement.GithubReleaseAppSlug)
	}
	for _, key := range org.Keys {
		if res.Placement.KeyVersion(key) != "1" {
			t.Errorf("%s pinned at %q, want 1", key, res.Placement.KeyVersion(key))
		}
	}
	if !res.Report.Clean() {
		t.Errorf("the check after the bootstrap is not clean: %v %v", whats(res.Report), res.Report.Findings)
	}
	for _, want := range []string{
		"The token is imp-bot's, an owner of imp-example: the Bot Account.",
		"Created the folder imr at the organization node: 900000000001.",
		"Created the project " + project + " under the folder.",
		"Put the Bot Account's token into imr-root-gbl-github-token as version 1, and pinned it: every Cloud Build connection authorizes with the alias current, which the apply points at the pinned version.",
		"secrets: moves the alias current of imr-root-gbl-github-token from no version to version 1",
		"the infrastructure app: App 5000 (imp-example-infrastructure), brought, holds what bedrock declares and is installed on imp-example.",
		"Google's Cloud Build GitHub App is installed on imp-example as installation 55",
		"Created the repository imp-example/imr-root-infrastructure, private.",
		"Renamed the branch main of imp-example/imr-root-infrastructure to master, the default branch placement.json names.",
		"Pushed the foundation to imp-example/imr-root-infrastructure at",
		"IAM: grants serviceAccount:imr-create-gbl-tofu@" + project + ".iam.gserviceaccount.com roles/resourcemanager.folderCreator at the organization node",
		"Cloud Build: creates the trigger imr-root-uc1-apply",
		"Took bedrock@imp.example's Owner off " + project + " and its Folder Editor off folder 900000000001; it keeps Folder Admin on the folder.",
		"The root organization stands as placement.json says: nothing to change.",
		"Bootstrapped the imr root organization as bedrock@imp.example",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if !slices.Contains(fake.Calls, "GrantFolder(folders/900000000001, roles/resourcemanager.folderAdmin, user:bedrock@imp.example)") || !slices.Contains(fake.Calls, "RevokeProject(projects/"+project+", user:bedrock@imp.example, roles/owner)") || !slices.Contains(fake.Calls, "RevokeFolder(folders/900000000001, user:bedrock@imp.example, roles/resourcemanager.folderEditor)") {
		t.Errorf("the break-glass account's grants: %v", fake.Calls)
	}
	// The zones are made as the applier, with the Token Creator the run grants the
	// break-glass account on it and on the creating identity and takes off at its end.
	applier := res.Placement.ApplierIdentity()
	if !slices.Equal(fake.DNSIdentities, []string{applier}) {
		t.Errorf("Cloud DNS opened as %v, want the applier alone", fake.DNSIdentities)
	}
	for _, identity := range []string{applier, res.Placement.CreatingIdentity()} {
		if !slices.Contains(fake.Calls, "GrantServiceAccount(serviceAccounts/"+identity+", roles/iam.serviceAccountTokenCreator, user:bedrock@imp.example)") || !slices.Contains(fake.Calls, "RevokeServiceAccount(serviceAccounts/"+identity+", user:bedrock@imp.example, roles/iam.serviceAccountTokenCreator)") {
			t.Errorf("the bootstrap's Token Creator on %s was not granted and taken off: %v", identity, fake.Calls)
		}
	}
	if !slices.Contains(fake.Verifiers, applier) || !slices.Contains(fake.Verifiers, res.Placement.CreatingIdentity()) {
		t.Errorf("the identities verified: %v", fake.Verifiers)
	}
	if !slices.Contains(srv.Created, "imp-example/imr-root-infrastructure") {
		t.Errorf("the repository was not made: %v", srv.Created)
	}
	repo := srv.Repos["imp-example/imr-root-infrastructure"]
	if len(repo.Rulesets) != 1 || len(repo.Rulesets[0].BypassActors) != 1 || repo.Rulesets[0].BypassActors[0].ActorID != 5000 {
		t.Errorf("the repository's rulesets: %+v", repo.Rulesets)
	}
	placement, err := org.ReadPlacement(dir + "/placement.json")
	if err != nil {
		t.Fatalf("the rendered placement does not read: %v", err)
	}
	if placement.Projects[org.RootProjectKey] != project {
		t.Errorf("the rendered placement records project %q", placement.Projects[org.RootProjectKey])
	}
	for _, name := range []string{"README.md", "JOURNAL.md", ".gitignore"} {
		if !slices.ContainsFunc(srv.Calls, func(c string) bool { return c == "POST /repos/imp-example/imr-root-infrastructure/git/blobs" }) {
			t.Errorf("no blob was pushed for %s", name)
		}
	}

	// A second run finds everything and changes nothing.
	out.Reset()
	again, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: res.Placement, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out)
	if err != nil {
		t.Fatalf("Bootstrap() again error = %v\n%s", err, out.String())
	}
	if !again.Report.Clean() || strings.Contains(out.String(), "Created the") || !strings.Contains(out.String(), "The project "+project+" exists.") {
		t.Errorf("the second run:\n%s", out.String())
	}
	if strings.Contains(out.String(), "Rendered the imr root organization") || !strings.Contains(out.String(), "master of imp-example/imr-root-infrastructure carries the foundation already (") {
		t.Errorf("the second run rendered or pushed:\n%s", out.String())
	}
	billedToTheProject(t, fake, project)
}

// billedToTheProject: the first run's own seam names no quota project (no project yet);
// every opening after, the engine's and the run again's, bills its calls to the root
// project.
func billedToTheProject(t *testing.T, fake *roottest.Fake, project string) {
	t.Helper()

	if q := fake.QuotaProjects; len(q) < 4 || q[0] != "" || slices.ContainsFunc(q[1:], func(s string) bool { return s != project }) {
		t.Errorf("the creation seam was opened with the quota projects %q; want none first, then %s every time", q, project)
	}
}

// TestBootstrapInAClone: a run again in a clone of the repository, on a branch a pull
// request is being made from, leaves the clone as the person has it: nothing rendered, the
// branch and the commit kept, the working tree clean, and no clone made over it.
func TestBootstrapInAClone(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on this computer")
	}
	fake, srv, clients := bootstrapWorld(t)
	_ = fake
	p := draft()
	brought := map[org.AppRole]root.BroughtApp{}
	for i, m := range p.AppManifests() {
		brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(5000 + i), Key: registerApp(t, srv, m, int64(5000+i), true)}
	}
	dir := t.TempDir()
	var out bytes.Buffer
	res, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example")
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, got)
		}

		return strings.TrimSpace(string(got))
	}
	git("init", "--quiet", "--initial-branch=master")
	git("remote", "add", "origin", "https://github.com/imp-example/imr-root-infrastructure.git")
	git("add", "--all")
	git("commit", "--quiet", "-m", "the foundation")
	git("checkout", "--quiet", "-b", "bedrock/pin-abc1234")
	head := git("rev-parse", "HEAD")
	clients.Clone = func(context.Context, string, string, string, string, string) error {
		t.Error("the run cloned over the clone")

		return nil
	}

	out.Reset()
	if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: res.Placement, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out); err != nil {
		t.Fatalf("Bootstrap() again error = %v\n%s", err, out.String())
	}
	if want := dir + " is a clone of imp-example/imr-root-infrastructure already, on bedrock/pin-abc1234 at " + head[:7] + "."; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
	if got := git("rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved from %s to %s", head, got)
	}
	if got := git("status", "--porcelain"); got != "" {
		t.Errorf("the run again left the working tree changed:\n%s", got)
	}
}

// TestBootstrapBrowserFlow: without the apps brought, the bootstrap serves the page, each
// app is made from its manifest (GitHub's redirect with the code) and installed (seen by
// the app's own listing), and the keys go into the secrets.
func TestBootstrapBrowserFlow(t *testing.T) {
	t.Parallel()

	fake, srv, clients := bootstrapWorld(t)
	p := draft()
	// The browser: it reads the page, posts nothing to GitHub (GitHub's stand-in has no
	// manifest page), and instead follows the redirect GitHub would send, with a code the
	// stand-in converts; then it installs each app, which the stand-in records.
	opened := make(chan string, 1)
	browser := func(url string) error {
		opened <- url

		return nil
	}
	go func() {
		url := <-opened
		manifests := p.AppManifests()
		for i, m := range manifests {
			page := get(t, url+"/")
			// The app's own form: its state, then its manifest with the app's name.
			form := regexp.MustCompile(`state=([0-9a-f]+)"><input type="hidden" name="manifest" value="{&#34;name&#34;:&#34;` + regexp.QuoteMeta(m.Name) + `&#34;`).FindStringSubmatch(page)
			if form == nil {
				t.Errorf("the page has no form for %s:\n%s", m.Name, page)

				return
			}
			id := int64(6000 + i)
			registerApp(t, srv, m, id, false)
			srv.Update(func() { srv.Conversions["code-"+m.Name] = &srv.Apps[fmt.Sprint(id)].Record })
			get(t, url+"/made?code=code-"+m.Name+"&state="+form[1])
			// The install: the app's installation appears in its own listing. The stand-in is
			// changed under its lock, as the bootstrap is calling it from its own goroutines.
			srv.Update(func() {
				srv.Apps[fmt.Sprint(id)].Installations = []github.Installation{{ID: id + 1, AppID: id, Account: github.Account{Login: "imp-example", Type: "Organization"}, RepositorySelection: github.AllRepositories}}
			})
			get(t, url+"/installed?installation_id="+fmt.Sprint(id+1)+"&setup_action=install")
		}
	}()
	dir := t.TempDir()
	var out bytes.Buffer
	res, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: dir, Token: []byte("test-token"), OpenURL: browser, FlowTimeout: time.Minute}, &out)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	if res.Placement.GithubInfrastructureAppID != "6000" || res.Placement.GithubDeployerAppID != "6001" || res.Placement.GithubReleaseAppID != "6002" {
		t.Errorf("apps %q %q %q", res.Placement.GithubInfrastructureAppID, res.Placement.GithubDeployerAppID, res.Placement.GithubReleaseAppID)
	}
	if !strings.Contains(out.String(), "In your browser, as an owner of the imp-example organization, make and install imp-example-infrastructure, imp-example-deployer, imp-example-release: http://127.0.0.1:") || !strings.Contains(out.String(), "the deployer app: made App 6001 (imp-example-deployer) and installed it on imp-example.") {
		t.Errorf("output:\n%s", out.String())
	}
	project := res.Placement.Projects[org.RootProjectKey]
	stored, err := fake.AccessSecretVersion(context.Background(), "projects/"+project+"/secrets/imr-root-gbl-github-deployer-key/versions/1")
	if err != nil || string(stored) != srv.Apps["6001"].Record.PEM {
		t.Errorf("the deployer key in Secret Manager = %q, %v", stored, err)
	}
	if !res.Report.Clean() {
		t.Errorf("the check after the bootstrap is not clean: %v %v", whats(res.Report), res.Report.Findings)
	}
}

// get fetches a page of the flow, following no redirect.
func get(t *testing.T, url string) string {
	t.Helper()

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Errorf("GET %s: %v", url, err)

		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Errorf("GET %s: %v", url, err)

		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	return string(body)
}

// TestBootstrapNotServingYet: Secret Manager, enabled moments before, answers the first
// call with PermissionDenied and SERVICE_DISABLED; the bootstrap tries again and goes on.
func TestBootstrapNotServingYet(t *testing.T) {
	t.Parallel()

	fake, srv, clients := bootstrapWorld(t)
	p := draft()
	brought := map[org.AppRole]root.BroughtApp{}
	for i, m := range p.AppManifests() {
		brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(5000 + i), Key: registerApp(t, srv, m, int64(5000+i), true)}
	}
	fake.RefuseOnce["Secret"] = status.Error(codes.PermissionDenied, "Secret Manager API has not been used in project imr-root-gbl-core-0000 before or it is disabled. Enable it by visiting https://console.developers.google.com/apis/api/secretmanager.googleapis.com/overview?project=imr-root-gbl-core-0000 then retry.")
	var out bytes.Buffer
	if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: brought}, &out); err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	if want := "Google answers that the Secret Manager API is not enabled yet, moments after the project's APIs were enabled; trying again in 15s."; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
}

// TestBootstrapTakesUpTheProject: a run that stopped after making the folder and the
// project, before the placement was saved, left both; the next run takes the project up
// instead of making a second one, and records it.
func TestBootstrapTakesUpTheProject(t *testing.T) {
	t.Parallel()

	fake, srv, clients := bootstrapWorld(t)
	p := draft()
	brought := map[org.AppRole]root.BroughtApp{}
	for i, m := range p.AppManifests() {
		brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(5000 + i), Key: registerApp(t, srv, m, int64(5000+i), true)}
	}
	ctx := context.Background()
	// The earlier run made them with roles it granted the account; this run finds the
	// account without them and makes nothing it would need them for.
	creator := fake.Creator
	fake.Creator = ""
	folder, err := fake.CreateFolder(ctx, "organizations/"+p.OrganizationID, p.Prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := fake.CreateProject(ctx, "imr-root-gbl-core-54b1", "imr-root-gbl-core", folder, nil); err != nil {
		t.Fatal(err)
	}
	fake.Creator = creator
	var out bytes.Buffer
	res, err := root.Bootstrap(ctx, clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: brought}, &out)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	if res.Placement.Projects[org.RootProjectKey] != "imr-root-gbl-core-54b1" || res.Placement.StateBucket != "imr-root-gbl-state-54b1" {
		t.Errorf("project %q, bucket %q: want the project made before", res.Placement.Projects[org.RootProjectKey], res.Placement.StateBucket)
	}
	for _, want := range []string{
		"The folder imr exists at the organization node: " + folder + ".",
		"Found the root project imr-root-gbl-core-54b1 under the folder, which an earlier run made; recorded.",
		"The project imr-root-gbl-core-54b1 exists.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

// TestBootstrapIdentityNotSeenYet: the secret's policy names an identity made moments
// before, and Secret Manager answers InvalidArgument, does not exist; the engine tries
// again and goes on.
func TestBootstrapIdentityNotSeenYet(t *testing.T) {
	t.Parallel()

	fake, srv, clients := bootstrapWorld(t)
	p := draft()
	brought := map[org.AppRole]root.BroughtApp{}
	for i, m := range p.AppManifests() {
		brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(5000 + i), Key: registerApp(t, srv, m, int64(5000+i), true)}
	}
	fake.RefuseOnce["SetSecretPolicy"] = status.Error(codes.InvalidArgument, "Service account imr-root-gbl-planner@imr-root-gbl-core-0000.iam.gserviceaccount.com does not exist.")
	var out bytes.Buffer
	if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: brought}, &out); err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	if want := "(what this names was made moments ago and is not seen yet; trying again in 10s)"; !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
}

// TestBootstrapRefusals: a token an app was issued, a token of a member who is not an
// owner, an app brought that is not as declared, and the Cloud Build app not installed
// are each refused with what to do, before or after what was made (which a run again
// finds).
func TestBootstrapRefusals(t *testing.T) {
	t.Parallel()

	t.Run("the token is a GitHub App's, not a personal access token", func(t *testing.T) {
		t.Parallel()

		_, _, clients := bootstrapWorld(t)
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: t.TempDir(), Token: []byte("ghu_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijkl")}, &bytes.Buffer{})
		if want := "the token passed is a GitHub App's user access token, which a GitHub App issued to the account that authorized it (Cloud Build's console leaves one in a secret of the connection it makes), not a personal access token: the Bot Account's token is a classic personal access token with the repo, read:user and read:org scopes"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	})
	t.Run("the token is a member's, not an owner's", func(t *testing.T) {
		t.Parallel()

		_, srv, clients := bootstrapWorld(t)
		srv.Memberships["imp-example"] = "member"
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: t.TempDir(), Token: []byte("test-token")}, &bytes.Buffer{})
		if want := "imp-bot, whose token this is, is a member of the imp-example organization, not an owner"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	})
	t.Run("a brought app lacks a permission", func(t *testing.T) {
		t.Parallel()

		_, srv, clients := bootstrapWorld(t)
		p := draft()
		brought := map[org.AppRole]root.BroughtApp{}
		for i, m := range p.AppManifests() {
			id := int64(7000 + i)
			brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(id), Key: registerApp(t, srv, m, id, true)}
		}
		delete(srv.Apps["7001"].Record.Permissions, github.PermissionChecks)
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: brought}, &bytes.Buffer{})
		if want := "the deployer app, brought as App 7001, is not as bedrock declares it: the deployer app lacks the Checks permission (write)"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	})
	t.Run("the Cloud Build app is not installed", func(t *testing.T) {
		t.Parallel()

		_, srv, clients := bootstrapWorld(t)
		srv.OrgInstallations["imp-example"] = nil
		p := draft()
		brought := map[org.AppRole]root.BroughtApp{}
		for i, m := range p.AppManifests() {
			id := int64(8000 + i)
			brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(id), Key: registerApp(t, srv, m, id, true)}
		}
		dir := t.TempDir()
		var out bytes.Buffer
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out)
		if want := "Google's Cloud Build GitHub App (github.com/apps/google-cloud-build) is not installed on the imp-example organization: install it there as the Bot Account (imp-bot), for all repositories, and run bedrock org bootstrap again"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
		// The apps brought before the stop are in the directory's placement: the run again
		// the refusal asks for finds them recorded and brings none a second time.
		saved, err := org.ReadPlacementUnchecked(filepath.Join(dir, org.PlacementFile))
		if err != nil {
			t.Fatalf("the placement the stopped run left: %v", err)
		}
		for _, m := range saved.AppManifests() {
			if saved.AppID(m.Role) == "" || saved.KeyVersion(m.Role.Key()) == "" {
				t.Errorf("the placement the stopped run left records %s as App %q, its key at version %q; want both recorded", m.Role.Title(), saved.AppID(m.Role), saved.KeyVersion(m.Role.Key()))
			}
		}
	})
}

// TestBootstrapStopped: the bootstrap makes the root organization and checks it through
// the engine, and either run of it that stops on an error says what it had gathered
// before the stop: the one that makes the organization how many changes it made, never as
// a finished apply counts them, and the check what it had found. The answer is the stop's
// error.
func TestBootstrapStopped(t *testing.T) {
	t.Parallel()

	stop := errors.New("the budgets could not be listed in this test")
	tests := []struct {
		name string
		// arrange makes the budgets fail: at once, or from the engine's second run on.
		arrange func(fake *roottest.Fake, clients *root.Clients)
		under   string
		want    string
	}{
		{
			name:    "making the organization",
			arrange: func(fake *roottest.Fake, _ *root.Clients) { fake.Refuse["Budgets"] = stop },
			under:   "=== making the root organization as placement.json says ===\n",
			want:    " change(s) before the stop; ",
		},
		{
			name: "checking it",
			arrange: func(fake *roottest.Fake, clients *root.Clients) {
				datasets, runs := clients.Datasets, 0
				clients.Datasets = func(ctx context.Context) (root.Datasets, error) {
					runs++
					if runs == 2 {
						fake.Refuse["Budgets"] = stop
					}

					return datasets(ctx)
				}
			},
			under: "=== checking ===\n",
			want:  "\nBefore the stop: 0 change(s) the apply would make; ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake, srv, clients := bootstrapWorld(t)
			p := draft()
			brought := map[org.AppRole]root.BroughtApp{}
			for i, m := range p.AppManifests() {
				brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(5000 + i), Key: registerApp(t, srv, m, int64(5000+i), true)}
			}
			tt.arrange(fake, clients)
			var out bytes.Buffer
			_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: brought}, &out)
			if !errors.Is(err, stop) {
				t.Fatalf("Bootstrap() = %v, want the stop's error\n%s", err, out.String())
			}
			_, run, found := strings.Cut(out.String(), tt.under)
			if !found || !strings.Contains(run, stoppedLine) || !strings.Contains(run, tt.want) {
				t.Errorf("after %q the output lacks the stopped run's report (%q, then %q):\n%s", tt.under, stoppedLine, tt.want, out.String())
			}
			if verdict := finishedVerdict.FindString(run); verdict != "" {
				t.Errorf("the stopped run printed a finished run's verdict (%s):\n%s", verdict, out.String())
			}
		})
	}
}

// The organization node and the break-glass account as Google names them, the two roles
// the bootstrap grants the account there, and the lines that say it did.
const (
	node               = "organizations/123456789012"
	breakGlass         = "user:bedrock@imp.example"
	folderCreatorRole  = "roles/resourcemanager.folderCreator"
	projectCreatorRole = "roles/resourcemanager.projectCreator"
	bothGranted        = "Granted the break-glass account (bedrock@imp.example) Folder Creator and Project Creator at the organization node, for the organization's folder and the root project; both stay after the bootstrap."
	folderGranted      = "Granted the break-glass account (bedrock@imp.example) Folder Creator at the organization node, for the organization's folder; it stays after the bootstrap."
	projectGranted     = "Granted the break-glass account (bedrock@imp.example) Project Creator at the organization node, for the root project; it stays after the bootstrap."
)

// bringApps registers the three apps the draft declares on GitHub's stand-in, installed,
// and answers them as the bootstrap is brought them.
func bringApps(t *testing.T, srv *githubtest.Server, p *org.Placement) map[org.AppRole]root.BroughtApp {
	t.Helper()

	brought := map[org.AppRole]root.BroughtApp{}
	for i, m := range p.AppManifests() {
		brought[m.Role] = root.BroughtApp{ID: fmt.Sprint(5000 + i), Key: registerApp(t, srv, m, int64(5000+i), true)}
	}

	return brought
}

// heldAt is the roles the bindings give the member, in their order.
func heldAt(bindings []org.Binding, member string) []string {
	var roles []string
	for _, b := range bindings {
		if slices.Contains(b.Members, member) {
			roles = append(roles, b.Role)
		}
	}

	return roles
}

// grantsToTheAccount is the calls that grant the break-glass account a role at the
// organization node.
func grantsToTheAccount(calls []string) []string {
	var grants []string
	for _, c := range calls {
		if strings.HasPrefix(c, "GrantOrganization(") && strings.Contains(c, breakGlass) {
			grants = append(grants, c)
		}
	}

	return grants
}

// count is how many calls start with the prefix.
func count(calls []string, prefix string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}

	return n
}

// waitsRecorded makes the clients' waiting record each wait instead of making it, and
// answers what it recorded.
func waitsRecorded(clients *root.Clients) func() []time.Duration {
	var (
		mu    sync.Mutex
		waits []time.Duration
	)
	clients.Sleep = func(_ context.Context, d time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, d)

		return nil
	}

	return func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(waits)
	}
}

// TestBootstrapGrantsTheCreators: the break-glass account holds Organization
// Administrator alone at the organization node; the bootstrap grants it Folder Creator
// and Project Creator there before it makes the folder, says so once, and takes neither
// off. A run again, with nothing left to make, grants nothing, even after both were taken
// off by hand.
func TestBootstrapGrantsTheCreators(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fake, srv, clients := bootstrapWorld(t)
	p := draft()
	brought := bringApps(t, srv, p)
	dir := t.TempDir()
	var out bytes.Buffer
	res, err := root.Bootstrap(ctx, clients, &root.BootstrapRequest{Placement: p, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	folderGrant := "GrantOrganization(" + node + ", " + folderCreatorRole + ", " + breakGlass + ")"
	projectGrant := "GrantOrganization(" + node + ", " + projectCreatorRole + ", " + breakGlass + ")"
	made := slices.Index(fake.Calls, "CreateFolder("+node+", imr)")
	if grants := grantsToTheAccount(fake.Calls); !slices.Equal(grants, []string{folderGrant, projectGrant}) || made < 0 || slices.Index(fake.Calls, projectGrant) > made {
		t.Errorf("the grants to the account %v, the folder made at call %d, want %q and %q before it:\n%v", grants, made, folderGrant, projectGrant, fake.Calls)
	}
	if n := strings.Count(out.String(), bothGranted); n != 1 {
		t.Errorf("output holds %q %d times, want once:\n%s", bothGranted, n, out.String())
	}
	if held := heldAt(fake.Policies[node], breakGlass); !slices.Equal(held, []string{folderCreatorRole, projectCreatorRole}) {
		t.Errorf("at the end the account holds %v at the organization node, want Folder Creator and Project Creator", held)
	}
	if slices.ContainsFunc(fake.Calls, func(c string) bool {
		return strings.HasPrefix(c, "RevokeOrganization(") && strings.Contains(c, breakGlass)
	}) {
		t.Errorf("a role of the account was taken off the organization node: %v", fake.Calls)
	}

	for _, took := range []bool{false, true} {
		if took {
			if err := fake.RevokeOrganization(ctx, "123456789012", breakGlass, []string{folderCreatorRole, projectCreatorRole}); err != nil {
				t.Fatal(err)
			}
		}
		calls := len(fake.Calls)
		out.Reset()
		if _, err := root.Bootstrap(ctx, clients, &root.BootstrapRequest{Placement: res.Placement, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out); err != nil {
			t.Fatalf("Bootstrap() again (roles taken off: %t) error = %v\n%s", took, err, out.String())
		}
		if grants := grantsToTheAccount(fake.Calls[calls:]); len(grants) != 0 || strings.Contains(out.String(), "Granted the break-glass account") {
			t.Errorf("the run again (roles taken off: %t) granted the account %v:\n%s", took, grants, out.String())
		}
	}
}

// TestBootstrapGrantsWhatItLacks: the bootstrap grants the account only the role of what
// it is about to make, and only when the account is not named in it at the organization
// node; a domain's binding does not count.
func TestBootstrapGrantsWhatItLacks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		arrange func(fake *roottest.Fake)
		roles   []string
		line    string
	}{
		{
			name:    "the folder stands, the project is missing",
			arrange: func(fake *roottest.Fake) { fake.Folders[node+"|imr"] = "100" },
			roles:   []string{projectCreatorRole},
			line:    projectGranted,
		},
		{
			name:    "the account holds Project Creator, nothing stands",
			arrange: func(fake *roottest.Fake) { fake.SeedGrant(node, projectCreatorRole, breakGlass) },
			roles:   []string{folderCreatorRole},
			line:    folderGranted,
		},
		{
			name:    "a domain's binding holds Project Creator",
			arrange: func(fake *roottest.Fake) { fake.SeedGrant(node, projectCreatorRole, "domain:imp.example") },
			roles:   []string{folderCreatorRole, projectCreatorRole},
			line:    bothGranted,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake, srv, clients := bootstrapWorld(t)
			p := draft()
			tt.arrange(fake)
			var out bytes.Buffer
			if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: bringApps(t, srv, p)}, &out); err != nil {
				t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
			}
			var want []string
			for _, role := range tt.roles {
				want = append(want, "GrantOrganization("+node+", "+role+", "+breakGlass+")")
			}
			if grants := grantsToTheAccount(fake.Calls); !slices.Equal(grants, want) {
				t.Errorf("the grants to the account %v, want %v", grants, want)
			}
			if n := strings.Count(out.String(), "Granted the break-glass account"); n != 1 || !strings.Contains(out.String(), tt.line) {
				t.Errorf("output holds %d Granted lines, want one, %q:\n%s", n, tt.line, out.String())
			}
		})
	}
}

// TestBootstrapWaitsForTheGrant: Google refuses the creation for a permission although
// the account holds the role, as it does moments after the grant; the bootstrap says so,
// waits 5s, then twice as long each time, and tries again until the creation is made.
func TestBootstrapWaitsForTheGrant(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arrange   func(fake *roottest.Fake)
		unhonored int
		call      string
		role      string
	}{
		{name: "the folder", arrange: func(*roottest.Fake) {}, unhonored: 3, call: "CreateFolder(", role: "Folder Creator"},
		{name: "the project", arrange: func(fake *roottest.Fake) { fake.Folders[node+"|imr"] = "100" }, unhonored: 2, call: "CreateProject(", role: "Project Creator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake, srv, clients := bootstrapWorld(t)
			waits := waitsRecorded(clients)
			p := draft()
			tt.arrange(fake)
			fake.Unhonored = tt.unhonored
			var out bytes.Buffer
			if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: bringApps(t, srv, p)}, &out); err != nil {
				t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
			}
			if n := count(fake.Calls, tt.call); n != tt.unhonored+1 {
				t.Errorf("%s made %d times, want %d", tt.call, n, tt.unhonored+1)
			}
			want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}[:tt.unhonored]
			for _, wait := range want {
				line := "Google does not honor bedrock@imp.example's " + tt.role + " at the organization node yet (a role granted moments ago takes a few minutes to take effect); trying again in " + wait.String() + "."
				if !strings.Contains(out.String(), line) {
					t.Errorf("output lacks %q:\n%s", line, out.String())
				}
			}
			if got := waits(); len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
				t.Errorf("the waits %v, want them to start %v", got, want)
			}
		})
	}
}

// TestBootstrapGivesUpOnTheGrant: Google refuses the folder for a permission for longer
// than IAM's documentation says a grant takes; the bootstrap tries eleven times over
// seven minutes of waits, then ends with what to do, and makes nothing after.
func TestBootstrapGivesUpOnTheGrant(t *testing.T) {
	t.Parallel()

	fake, _, clients := bootstrapWorld(t)
	waits := waitsRecorded(clients)
	fake.Unhonored = 100
	var out bytes.Buffer
	_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: t.TempDir(), Token: []byte("test-token")}, &out)
	want := "Google still refuses to make the folder imr (rpc error: code = PermissionDenied desc = Permission 'resourcemanager.folders.create' denied on resource 'organizations/123456789012' (or it may not exist).) after 7 minutes of tries, though bedrock@imp.example holds Folder Creator at the organization node: IAM's documentation says a policy change typically takes 2 minutes, and potentially 7 minutes or longer. The grant stands: run bedrock org bootstrap again in a few minutes, with that account's credentials, in the same directory, and it goes on from here"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Bootstrap() error = %v, want %q\n%s", err, want, out.String())
	}
	if n := count(fake.Calls, "CreateFolder("); n != 11 {
		t.Errorf("CreateFolder made %d times, want 11", n)
	}
	minute := time.Minute
	if got, want := waits(), []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, minute, minute, minute, minute, minute, 45 * time.Second}; !slices.Equal(got, want) {
		t.Errorf("the waits %v, want %v", got, want)
	}
	if n := count(fake.Calls, "CreateProject("); n != 0 {
		t.Errorf("CreateProject made %d times after the folder was refused, want none", n)
	}
}

// refusingGrant is the stand-in's IAM seam but for the grant of one role at the
// organization node, which it refuses.
type refusingGrant struct {
	root.IAM
	role    string
	refusal error
}

func (r refusingGrant) GrantOrganization(ctx context.Context, organizationID, role, member string) error {
	if role == r.role {
		return r.refusal
	}

	return r.IAM.GrantOrganization(ctx, organizationID, role, member)
}

// TestBootstrapCreatorRefusals: a refusal of the folder that is not for a permission, and
// a refusal of the grant itself, each end the run at once, with no wait; a role granted
// before a refused grant is said all the same.
func TestBootstrapCreatorRefusals(t *testing.T) {
	t.Parallel()

	t.Run("the folder is refused for another reason", func(t *testing.T) {
		t.Parallel()

		fake, _, clients := bootstrapWorld(t)
		fake.Refuse["CreateFolder"] = status.Error(codes.FailedPrecondition, "The organization has reached its folder limit.")
		var out bytes.Buffer
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: t.TempDir(), Token: []byte("test-token")}, &out)
		if status.Code(errors.Cause(err)) != codes.FailedPrecondition {
			t.Errorf("Bootstrap() error = %v, want the refusal", err)
		}
		if n := count(fake.Calls, "CreateFolder("); n != 1 || strings.Contains(out.String(), "Google does not honor") {
			t.Errorf("CreateFolder made %d times, want one, with no wait:\n%s", n, out.String())
		}
	})
	t.Run("the grant is refused", func(t *testing.T) {
		t.Parallel()

		fake, _, clients := bootstrapWorld(t)
		refusal := status.Error(codes.PermissionDenied, "Policy update access denied.")
		fake.Refuse["GrantOrganization"] = refusal
		var out bytes.Buffer
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: t.TempDir(), Token: []byte("test-token")}, &out)
		if !errors.Is(err, refusal) {
			t.Errorf("Bootstrap() error = %v, want %v", err, refusal)
		}
		if n := count(fake.Calls, "CreateFolder("); n != 0 {
			t.Errorf("CreateFolder made %d times after the grant was refused, want none", n)
		}
		if strings.Contains(out.String(), "Granted the break-glass account") {
			t.Errorf("a Granted line for a grant that was refused:\n%s", out.String())
		}
	})
	t.Run("the second grant is refused", func(t *testing.T) {
		t.Parallel()

		fake, _, clients := bootstrapWorld(t)
		refusal := status.Error(codes.PermissionDenied, "Policy update access denied.")
		open := clients.IAM
		clients.IAM = func(ctx context.Context) (root.IAM, error) {
			iam, err := open(ctx)
			if err != nil {
				return nil, err
			}

			return refusingGrant{IAM: iam, role: projectCreatorRole, refusal: refusal}, nil
		}
		var out bytes.Buffer
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: t.TempDir(), Token: []byte("test-token")}, &out)
		if !errors.Is(err, refusal) {
			t.Errorf("Bootstrap() error = %v, want %v", err, refusal)
		}
		if n := strings.Count(out.String(), folderGranted); n != 1 {
			t.Errorf("output holds %q %d times, want once:\n%s", folderGranted, n, out.String())
		}
		if held := heldAt(fake.Policies[node], breakGlass); !slices.Equal(held, []string{folderCreatorRole}) {
			t.Errorf("the account holds %v at the organization node, want Folder Creator alone", held)
		}
		if n := count(fake.Calls, "CreateFolder("); n != 0 {
			t.Errorf("CreateFolder made %d times after the grant was refused, want none", n)
		}
	})
	t.Run("the IAM seam is not wired", func(t *testing.T) {
		t.Parallel()

		_, _, clients := bootstrapWorld(t)
		clients.IAM = nil
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: t.TempDir(), Token: []byte("test-token")}, &bytes.Buffer{})
		if want := "the bootstrap's clients are not all wired"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Bootstrap() error = %v, want %q", err, want)
		}
	})
}

// TestBootstrapWritesThePlacementBeforeItMakesAnything: once its checks have passed (the
// draft, the preflight, the Bot Account's token) and before it makes or grants anything,
// the bootstrap writes placement.json into its directory, so a run that stops after that,
// here at a refusal of the folder that is not for a permission, leaves the draft with the
// break-glass account and the Bot Account's login and no project; a run refused at its
// first grant, which granted nothing, leaves the file too; a run refused at its token
// leaves no file.
func TestBootstrapWritesThePlacementBeforeItMakesAnything(t *testing.T) {
	t.Parallel()

	t.Run("a run stopped at the folder", func(t *testing.T) {
		t.Parallel()

		fake, _, clients := bootstrapWorld(t)
		fake.Refuse["CreateFolder"] = status.Error(codes.FailedPrecondition, "The organization has reached its folder limit.")
		dir := t.TempDir()
		var out bytes.Buffer
		if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: dir, Token: []byte("test-token")}, &out); status.Code(errors.Cause(err)) != codes.FailedPrecondition {
			t.Fatalf("Bootstrap() error = %v, want the refusal of the folder\n%s", err, out.String())
		}
		p, err := org.ReadPlacementUnchecked(filepath.Join(dir, org.PlacementFile))
		if err != nil {
			t.Fatalf("the placement the stopped run left: %v", err)
		}
		if p.BreakGlassAccount != "bedrock@imp.example" || p.GithubBotAccount != "imp-bot" || len(p.Projects) > 0 {
			t.Errorf("the placement the stopped run left: break-glass account %q, Bot Account %q, projects %v; want bedrock@imp.example, imp-bot and none", p.BreakGlassAccount, p.GithubBotAccount, p.Projects)
		}
	})
	t.Run("a run refused at its first grant", func(t *testing.T) {
		t.Parallel()

		fake, _, clients := bootstrapWorld(t)
		refusal := status.Error(codes.PermissionDenied, "Policy update access denied.")
		fake.Refuse["GrantOrganization"] = refusal
		dir := t.TempDir()
		if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: dir, Token: []byte("test-token")}, &bytes.Buffer{}); !errors.Is(err, refusal) {
			t.Fatalf("Bootstrap() error = %v, want %v", err, refusal)
		}
		p, err := org.ReadPlacementUnchecked(filepath.Join(dir, org.PlacementFile))
		if err != nil {
			t.Fatalf("the placement the run refused at its first grant left: %v", err)
		}
		if p.BreakGlassAccount != "bedrock@imp.example" {
			t.Errorf("the placement the run refused at its first grant left names the break-glass account %q, want bedrock@imp.example", p.BreakGlassAccount)
		}
	})
	t.Run("a run refused at its token", func(t *testing.T) {
		t.Parallel()

		_, srv, clients := bootstrapWorld(t)
		srv.Memberships["imp-example"] = "member"
		dir := t.TempDir()
		_, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: draft(), Dir: dir, Token: []byte("test-token")}, &bytes.Buffer{})
		if want := "imp-bot, whose token this is, is a member of the imp-example organization, not an owner"; err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Bootstrap() error = %v, want %q", err, want)
		}
		if _, err := os.Stat(filepath.Join(dir, org.PlacementFile)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a run refused at its token left %s: %v", org.PlacementFile, err)
		}
	})
}

// The lines the bootstrap prints about the organization's Essential Contacts.
const (
	noContact       = "Notice: the organization 123456789012 has no Essential Contact, the address Google sends its notices about the organization to (security, billing, legal, suspension). An Organization Administrator adds one: README.md, \"Bootstrapped by one command\", step 2. Nothing waits on it."
	contactsNotRead = "The organization's Essential Contacts were not read ("
)

// lacking holds no permission asked about: the preflight does not pass.
type lacking struct{}

func (lacking) OrganizationPermissions(context.Context, string, []string) ([]string, error) {
	return nil, nil
}

func (lacking) BillingAccountPermissions(context.Context, string, []string) ([]string, error) {
	return nil, nil
}

func (lacking) Close() error {
	return nil
}

// TestBootstrapReadsTheContacts: a first run reads the organization's Essential Contacts
// at its end, once the root project it bills the read to stands, and prints the notice
// when there is none; a run again reads them right after its preflight; a run again whose
// preflight does not pass reads nothing.
func TestBootstrapReadsTheContacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fake, srv, clients := bootstrapWorld(t)
	p := draft()
	brought := bringApps(t, srv, p)
	dir := t.TempDir()
	var out bytes.Buffer
	res, err := root.Bootstrap(ctx, clients, &root.BootstrapRequest{Placement: p, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
	}
	project := res.Placement.Projects[org.RootProjectKey]
	read := "OrganizationContacts(123456789012, " + project + ")"
	_, end, _ := strings.Cut(out.String(), "=== checking ===\n")
	if n := strings.Count(out.String(), noContact); n != 1 || !strings.Contains(end, noContact+"\n") || strings.Index(end, noContact) > strings.Index(end, "Bootstrapped the imr root organization") {
		t.Errorf("the first run printed the notice %d times, want once, after the check and before the last line:\n%s", n, out.String())
	}
	if n := count(fake.Calls, "OrganizationContacts("); n != 1 || !slices.Contains(fake.Calls, read) {
		t.Errorf("the first run read the contacts %d times, want once, %s", n, read)
	}

	calls := len(fake.Calls)
	out.Reset()
	if _, err := root.Bootstrap(ctx, clients, &root.BootstrapRequest{Placement: res.Placement, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out); err != nil {
		t.Fatalf("Bootstrap() again error = %v\n%s", err, out.String())
	}
	if n := strings.Count(out.String(), noContact); n != 1 || strings.Index(out.String(), noContact) > strings.Index(out.String(), "The token is imp-bot's") {
		t.Errorf("the run again printed the notice %d times, want once, before the token's line:\n%s", n, out.String())
	}
	if reads := fake.Calls[calls:]; count(reads, "OrganizationContacts(") != 1 || !slices.Contains(reads, read) {
		t.Errorf("the run again read the contacts %d times, want once, %s", count(reads, "OrganizationContacts("), read)
	}

	clients.Permissions = func(context.Context) (org.PermissionTester, error) { return lacking{}, nil }
	calls = len(fake.Calls)
	out.Reset()
	if _, err := root.Bootstrap(ctx, clients, &root.BootstrapRequest{Placement: res.Placement, Dir: dir, Token: []byte("test-token"), Brought: brought}, &out); err == nil {
		t.Fatalf("Bootstrap() with the preflight failing passed:\n%s", out.String())
	}
	if n := count(fake.Calls[calls:], "OrganizationContacts("); n != 0 || strings.Contains(out.String(), "Essential Contact") {
		t.Errorf("a run whose preflight did not pass read the contacts %d times:\n%s", n, out.String())
	}
}

// TestBootstrapContactsNeverStopIt: what the read finds, and a read that cannot be made,
// are each one line, and the bootstrap goes on to its end.
func TestBootstrapContactsNeverStopIt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		arrange func(fake *roottest.Fake, clients *root.Clients)
		want    string
	}{
		{
			name:    "two contacts",
			arrange: func(fake *roottest.Fake, _ *root.Clients) { fake.Contacts["123456789012"] = 2 },
			want:    "The organization 123456789012 has 2 Essential Contacts, where Google sends its notices about the organization.",
		},
		{
			name: "the read is refused",
			arrange: func(fake *roottest.Fake, _ *root.Clients) {
				fake.Refuse["OrganizationContacts"] = status.Error(codes.PermissionDenied, "Permission 'essentialcontacts.contacts.list' denied on resource 'organizations/123456789012'.")
			},
			want: contactsNotRead + "rpc error: code = PermissionDenied desc = Permission 'essentialcontacts.contacts.list' denied on resource 'organizations/123456789012'.): the read is billed to the root project ",
		},
		{
			name:    "no reader is wired",
			arrange: func(_ *roottest.Fake, clients *root.Clients) { clients.Contacts = nil },
			want:    contactsNotRead + "no contact reader is wired): the read is billed to the root project ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake, srv, clients := bootstrapWorld(t)
			p := draft()
			tt.arrange(fake, clients)
			var out bytes.Buffer
			if _, err := root.Bootstrap(context.Background(), clients, &root.BootstrapRequest{Placement: p, Dir: t.TempDir(), Token: []byte("test-token"), Brought: bringApps(t, srv, p)}, &out); err != nil {
				t.Fatalf("Bootstrap() error = %v\n%s", err, out.String())
			}
			if !strings.Contains(out.String(), tt.want) || strings.Contains(out.String(), "\nNotice:") {
				t.Errorf("output lacks %q, or shows a notice:\n%s", tt.want, out.String())
			}
		})
	}
}
