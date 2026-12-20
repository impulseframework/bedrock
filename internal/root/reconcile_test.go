package root_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/bedrock/internal/create"
	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/github/githubtest"
	"github.com/impulseframework/bedrock/internal/org"
	"github.com/impulseframework/bedrock/internal/root"
	"github.com/impulseframework/bedrock/internal/root/roottest"
)

// world is a root organization as the bootstrap leaves it before the engine's first run:
// the folder, the project, the bucket, the four secrets with their versions, the apps on
// GitHub with keys the secrets hold, and the repository.
type world struct {
	p       *org.Placement
	fake    *roottest.Fake
	srv     *githubtest.Server
	clients *root.Clients
	// dir is the root repository: the record of the created hosting organization imp
	// under organizations/, from which the policies section reads.
	dir string
}

func newWorld(t *testing.T) *world {
	t.Helper()

	p, err := org.ReadPlacement("../org/testdata/imr/placement.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := githubtest.New(t)
	fake := roottest.Standing(t, p, srv)
	clients := &root.Clients{GitHub: func(token string) *github.Client { return github.New(srv.URL, token) }}
	fake.Clients(clients)
	// The fixture records a hosting organization to create (rgb); the creation is the
	// create package's to test, and these runs create none.
	p.HostingOrganizations = slices.DeleteFunc(p.HostingOrganizations, func(h org.HostingOrganization) bool { return !h.Created() })

	return &world{p: p, fake: fake, srv: srv, clients: clients, dir: withRecord(t, t.TempDir())}
}

// withRecord writes into dir, a root repository, the record of the hosting organization
// imp the fixture lists as created: the hosting fixture's placement, with the folders and
// tags the root's policies name.
func withRecord(t *testing.T, dir string) string {
	t.Helper()

	record, err := os.ReadFile("../org/testdata/imp/placement.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, org.RecordsDir, "imp"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(org.RecordPath(dir, "imp"), record, 0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

func (w *world) run(t *testing.T, mode root.Mode, bootstrap bool) (report *root.Report, printed string) {
	t.Helper()

	var out bytes.Buffer
	report, err := root.Run(context.Background(), w.clients, &root.Request{Placement: w.p, Dir: w.dir, Mode: mode, Commit: "abc1234", GitHubToken: "test-token", Bootstrap: bootstrap}, &out)
	if err != nil {
		t.Fatalf("Run(%v) error = %v\n%s", mode, err, out.String())
	}

	return report, out.String()
}

func whats(r *root.Report) []string {
	var out []string
	for _, c := range r.Changes {
		out = append(out, c.Section+": "+c.What)
	}

	return out
}

// stoppedReport is the report of what a run had gathered before it stopped in one of its
// sections, which the run's error carries; it fails the test on an error that carries
// none.
func stoppedReport(t *testing.T, err error) *root.Report {
	t.Helper()

	var stopped *root.StoppedError
	if !errors.As(err, &stopped) {
		t.Fatalf("Run() error = %v, want the error of a run that stopped in a section, which carries its report", err)
	}
	if stopped.Report == nil {
		t.Fatal("the stopped run's error carries no report, and what the run had gathered is lost")
	}

	return stopped.Report
}

func containsAll(t *testing.T, got []string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("nothing says %q among:\n  %s", want, strings.Join(got, "\n  "))
		}
	}
}

// TestEngineFromNothing: a check before anything is made lists everything the apply
// makes, with the five outer grants as findings; the bootstrap's apply makes all of it; the
// check after it is clean.
func TestEngineFromNothing(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	report, _ := w.run(t, root.Check, false)
	got := whats(report)
	containsAll(t, got,
		"identities: creates the identity imr-root-gbl-planner@imr-root-gbl-core-c3d4.iam.gserviceaccount.com",
		"identities: creates the identity imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com",
		"roles: creates the custom role secretPolicyAdmin in imr-root-gbl-core-c3d4",
		"secrets: moves the alias current of imr-root-gbl-github-infrastructure-key from no version to version 1",
		"secrets: moves the alias current of imr-root-gbl-github-release-key from no version to version 2",
		"secrets: moves the alias current of imr-root-gbl-github-token from no version to version 1",
		"secrets: sets the policy of imr-root-gbl-github-token: secretPolicyAdmin to serviceAccount:imp-boot-gbl-tofu@imp-boot-gbl-core-a1b2.iam.gserviceaccount.com, serviceAccount:imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com, secretmanager.secretAccessor to serviceAccount:service-100000000011@gcp-sa-cloudbuild.iam.gserviceaccount.com",
		"IAM: grants serviceAccount:imr-root-gbl-applier@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/dns.admin on project imr-root-gbl-core-c3d4",
		"IAM: grants serviceAccount:imr-root-gbl-planner@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/browser on folder 100",
		"IAM: grants serviceAccount:imr-root-gbl-applier@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/iam.serviceAccountTokenCreator on the identity imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com",
		"zones: creates the zone imr-root-gbl-dns-clientbay-example for clientbay.example",
		"zones: hands harbor.clientbay.example onward to ns-cloud-c1.googledomains.com., ns-cloud-c2.googledomains.com., ns-cloud-c3.googledomains.com., ns-cloud-c4.googledomains.com.",
		"zones: creates the zone imr-root-gbl-dns-zones-imp-example for zones.imp.example",
		"Cloud Build: creates the connection imr-root-uc1-github in us-central1 from the recorded authorization",
		"Cloud Build: links the repository https://github.com/imp-example/imr-root-infrastructure.git under the connection as imr-root-uc1-infrastructure-repo",
		"Cloud Build: creates the trigger imr-root-uc1-plan",
		"Cloud Build: creates the trigger imr-root-uc1-apply",
		"GitHub: turns immutable releases on for every repository of the imp-example organization (its policy names no repository today): a release published from then on keeps its tag and its assets as published",
		"GitHub: sets the merge settings of imp-example/imr-root-infrastructure",
		"GitHub: rules the default branch of imp-example/imr-root-infrastructure: pull requests alone with 1 approving review(s), squash merges, the plan trigger's build required, the infrastructure app bypassing",
		"GitHub: sets the organization variable CI_LARGE_RUNNER to ci-large",
		"GitHub: makes the runner group bedrock-applications, open to every repository",
		"GitHub: makes the larger runner ci-large (8-core, at most 10 at once) in the group bedrock-applications",
	)
	containsAll(t, report.Findings,
		"the root organization lacks a grant the bootstrap makes: grants serviceAccount:imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/resourcemanager.folderCreator at the organization node; an Organization Administrator makes it",
		"grants serviceAccount:imr-root-gbl-applier@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/orgpolicy.policyAdmin at the organization node; an Organization Administrator makes it",
		"grants serviceAccount:imr-root-gbl-planner@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/orgpolicy.policyViewer at the organization node; an Organization Administrator makes it",
		"grants serviceAccount:imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/billing.admin on billing account 012345-6789AB-CDEF01; a Billing Account Administrator of it makes it",
		"grants serviceAccount:imr-root-gbl-applier@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/storage.objectUser on the markers and the lock in gs://imr-root-gbl-state-c3d4",
	)
	if len(report.Findings) != 5 {
		t.Errorf("findings = %q, want the five outer grants alone", report.Findings)
	}
	if len(w.fake.Calls) == 0 || slices.ContainsFunc(w.fake.Calls, func(c string) bool {
		return strings.HasPrefix(c, "Create") || strings.HasPrefix(c, "Set") || strings.HasPrefix(c, "Grant")
	}) {
		t.Errorf("a check made something: %v", w.fake.Calls)
	}

	applied, out := w.run(t, root.Apply, true)
	if applied.Applied != len(applied.Changes) || applied.Applied < 20 {
		t.Errorf("Apply made %d of %d changes:\n%s", applied.Applied, len(applied.Changes), out)
	}
	if len(applied.Findings) != 0 {
		t.Errorf("the bootstrap's apply has findings: %q", applied.Findings)
	}
	if !strings.Contains(out, "IAM: grants serviceAccount:imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com roles/billing.admin on billing account 012345-6789AB-CDEF01") {
		t.Errorf("the bootstrap did not grant the creating identity billing administration:\n%s", out)
	}

	if got := w.srv.ImmutableReleases[w.p.GithubOrganization]; got != github.ImmutableReleasesAll {
		t.Errorf("after the bootstrap's apply the organization's policy on immutable releases is %q, want %q", got, github.ImmutableReleasesAll)
	}

	clean, out := w.run(t, root.Check, false)
	if !clean.Clean() {
		t.Errorf("the check after the apply is not clean:\n%s\nchanges: %v\nfindings: %v", out, whats(clean), clean.Findings)
	}
	var buf bytes.Buffer
	clean.Write(&buf, root.Check)
	if want := "The root organization stands as placement.json says: nothing to change.\n"; !strings.Contains(buf.String(), want) {
		t.Errorf("Write() = %q, want %q", buf.String(), want)
	}
	zones, _ := w.fake.Zones(context.Background(), w.p.Projects[org.RootProjectKey])
	if len(zones) != 3 {
		t.Errorf("zones = %d, want 3", len(zones))
	}
	records, _ := w.fake.RecordSets(context.Background(), w.p.Projects[org.RootProjectKey], "imr-root-gbl-dns-clientbay-example")
	var ns []string
	for _, r := range records {
		if r.Type == "NS" && r.Name != "clientbay.example." {
			ns = append(ns, r.Name)
		}
	}
	if want := []string{"beacon.clientbay.example.", "harbor.clientbay.example."}; !slices.Equal(ns, want) {
		t.Errorf("delegations = %v, want %v", ns, want)
	}
}

// TestEngineReadsNothingAboveTheFolder: a trigger's run holds no read of the organization
// node's or the billing account's IAM policy; it notes the two grants it did not compare
// and is clean otherwise. The bootstrap refused the same read stops, as does a run refused
// for another reason.
func TestEngineReadsNothingAboveTheFolder(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	if _, out := w.run(t, root.Apply, true); strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	w.fake.Refuse["OrganizationPolicy"] = status.Error(codes.PermissionDenied, "Permission 'resourcemanager.organizations.getIamPolicy' denied on resource '//cloudresourcemanager.googleapis.com/organizations/123456789012' (or it may not exist).")
	w.fake.Refuse["BillingPolicy"] = status.Error(codes.PermissionDenied, "The caller does not have permission")
	report, _ := w.run(t, root.Check, false)
	if !report.Clean() {
		t.Errorf("not clean: changes %v, findings %q", whats(report), report.Findings)
	}
	want := []string{
		"the grants at the organization node (the creating identity's Folder Creator, the applier's Organization Policy Administrator, the planner's Organization Policy Viewer) were not compared: this run holds no read of the organization node's IAM policy, as the triggers' runners hold their roles under the organization's folder alone; the bootstrap made the grants and compares them, and so does bedrock org check run by an Organization Administrator",
		"the creating identity's Billing Account Administrator on billing account 012345-6789AB-CDEF01 was not compared: this run holds no read of the billing account's IAM policy, as the triggers' runners hold their roles under the organization's folder alone; the bootstrap made the grants and compares them, and so does bedrock org check run by a Billing Account Administrator of it",
		"the ownership of the domains in Google's webmaster verification by " + w.p.ApplierIdentity() + " and " + w.p.CreatingIdentity() + " was not compared: this run cannot act as them (the apply's runner does, and the bootstrap); the apply keeps their tokens in the zones, verifies them and says so",
	}
	if !slices.Equal(report.Notes, want) {
		t.Errorf("notes = %q, want %q", report.Notes, want)
	}
	var buf bytes.Buffer
	report.Write(&buf, root.Check)
	if !strings.Contains(buf.String(), "note: "+want[0]+"\n") || !strings.HasSuffix(buf.String(), "The root organization stands as placement.json says: nothing to change.\n") {
		t.Errorf("Write() = %q", buf.String())
	}
	var out bytes.Buffer
	if _, err := root.Run(context.Background(), w.clients, &root.Request{Placement: w.p, Dir: w.dir, Mode: root.Check, Commit: "abc1234", GitHubToken: "test-token", Bootstrap: true}, &out); err == nil || !strings.Contains(err.Error(), "resourcemanager.organizations.getIamPolicy") {
		t.Errorf("the bootstrap refused the read: err = %v", err)
	}
	w.fake.Refuse["OrganizationPolicy"] = status.Error(codes.Unavailable, "try again")
	if _, err := root.Run(context.Background(), w.clients, &root.Request{Placement: w.p, Dir: w.dir, Mode: root.Check, Commit: "abc1234", GitHubToken: "test-token"}, &out); err == nil || !strings.Contains(err.Error(), "try again") {
		t.Errorf("a refusal for another reason: err = %v", err)
	}
}

// TestEngineDrift: what a person or a change moved is listed and put back: an alias
// moved by hand, a delegation's name servers changed, a role granted beyond the list, a
// label taken out of the placement, the ruleset's bypass actor removed and the runner's
// variable changed; a check lists them, an apply repairs them, the check after is clean.
func TestEngineDrift(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	if _, out := w.run(t, root.Apply, true); strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	ctx := context.Background()
	project := w.p.Projects[org.RootProjectKey]
	if err := w.fake.SetSecretAliases(ctx, "projects/"+project+"/secrets/imr-root-gbl-github-release-key", map[string]string{org.KeyAlias: "1"}); err != nil {
		t.Fatal(err)
	}
	if err := w.fake.ChangeRecordSets(ctx, project, "imr-root-gbl-dns-clientbay-example",
		[]root.RecordSet{{Name: "harbor.clientbay.example.", Type: "NS", TTL: 3600, Data: []string{"ns-cloud-x1.googledomains.com.", "ns-cloud-x2.googledomains.com.", "ns-cloud-x3.googledomains.com.", "ns-cloud-x4.googledomains.com."}}},
		[]root.RecordSet{{Name: "harbor.clientbay.example.", Type: "NS"}}); err != nil {
		t.Fatal(err)
	}
	w.fake.SeedGrant("projects/"+project, "roles/owner", "serviceAccount:"+w.p.PlannerIdentity())
	delete(w.p.Domains["clientbay.example"].Labels, "beacon")
	gh := github.New(w.srv.URL, "test-token")
	rulesets, _ := gh.Rulesets(ctx, w.p.GithubOrganization, w.p.SourceRepo)
	rs, _ := gh.Ruleset(ctx, w.p.GithubOrganization, w.p.SourceRepo, rulesets[0].ID)
	rs.BypassActors = []github.BypassActor{}
	if err := gh.UpdateRuleset(ctx, w.p.GithubOrganization, w.p.SourceRepo, rs.ID, rs); err != nil {
		t.Fatal(err)
	}
	if err := gh.UpdateOrgVariable(ctx, w.p.GithubOrganization, github.Variable{Name: "CI_LARGE_RUNNER", Value: "ci-tiny", Visibility: "all"}); err != nil {
		t.Fatal(err)
	}

	report, _ := w.run(t, root.Check, false)
	got := whats(report)
	containsAll(t, got,
		"secrets: moves the alias current of imr-root-gbl-github-release-key from version 1 to version 2",
		"zones: in the zone imr-root-gbl-dns-clientbay-example: hands harbor.clientbay.example onward to ns-cloud-c1.googledomains.com., ns-cloud-c2.googledomains.com., ns-cloud-c3.googledomains.com., ns-cloud-c4.googledomains.com.; takes back beacon.clientbay.example",
		"IAM: takes roles/owner off serviceAccount:imr-root-gbl-planner@imr-root-gbl-core-c3d4.iam.gserviceaccount.com on project imr-root-gbl-core-c3d4",
		"GitHub: brings the default branch's ruleset of imp-example/imr-root-infrastructure to the placement: bypass actors",
		"GitHub: sets the organization variable CI_LARGE_RUNNER to ci-large (was ci-tiny)",
	)
	if len(got) != 5 {
		t.Errorf("changes = %d, want 5:\n  %s", len(got), strings.Join(got, "\n  "))
	}
	if len(report.Findings) != 0 {
		t.Errorf("findings = %q", report.Findings)
	}
	if _, out := w.run(t, root.Apply, false); strings.Contains(out, "finding") {
		t.Errorf("the repair:\n%s", out)
	}
	if clean, out := w.run(t, root.Check, false); !clean.Clean() {
		t.Errorf("the check after the repair is not clean:\n%s\n%v\n%v", out, whats(clean), clean.Findings)
	}
}

// TestEngineFindings: a zone whose domain the placement no longer lists, an app that
// lacks a declared permission and an alias pointing at a version nothing pins are
// findings, not changes; the apply never deletes a zone.
func TestEngineFindings(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	w.run(t, root.Apply, true)
	ctx := context.Background()
	project := w.p.Projects[org.RootProjectKey]
	delete(w.p.Domains, "zones.imp.example")
	deployer := w.srv.Apps[w.p.GithubDeployerAppID]
	delete(deployer.Record.Permissions, github.PermissionDeployments)
	deployer.Record.Permissions[github.PermissionContents] = github.LevelWrite
	w.p.GithubReleaseKeyVersion = ""

	report, _ := w.run(t, root.Check, false)
	containsAll(t, report.Findings,
		"the zone imr-root-gbl-dns-zones-imp-example serves zones.imp.example, which placement.json no longer lists (domains): the apply deletes no zone; once nothing delegates the domain to it, delete it by hand (gcloud dns managed-zones delete imr-root-gbl-dns-zones-imp-example --project imr-root-gbl-core-c3d4)",
		"the deployer app lacks the Deployments permission (write)",
		"the deployer app holds the Contents permission (write), which it does not need: take it off on the app's settings page",
		"the alias current of imr-root-gbl-github-release-key points at version 2, and placement.json pins no version for it",
	)
	if len(report.Changes) != 0 {
		t.Errorf("changes = %v, want none", whats(report))
	}
	containsAll(t, report.Notes, "the release app is not checked: placement.json records no App ID or no pinned key version for it (github-release-key)")
	w.run(t, root.Apply, false)
	zones, _ := w.fake.Zones(ctx, project)
	if len(zones) != 3 {
		t.Errorf("the apply deleted a zone: %d left", len(zones))
	}
}

// TestEngineRefusals: a hosting organization's placement, and a root organization
// without its project recorded, are refused before anything is read.
func TestEngineRefusals(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	hosting, err := org.ReadPlacement("../org/testdata/imp/placement.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.Run(context.Background(), w.clients, &root.Request{Placement: hosting, Mode: root.Check}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "the imp organization is a hosting organization: the engine runs a root organization") {
		t.Errorf("a hosting placement: error = %v", err)
	}
	unrecorded := *w.p
	unrecorded.Projects = map[string]string{}
	if _, err := root.Run(context.Background(), w.clients, &root.Request{Placement: &unrecorded, Mode: root.Check}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "placement.json records no root project (projects.root): bedrock org bootstrap records it") {
		t.Errorf("no project: error = %v", err)
	}
}

// TestEngineClosesWhatItOpened: a run refused while it opens its clients closes the ones
// it had opened before the refusal, each once, and passes over the ones it never opened.
func TestEngineClosesWhatItOpened(t *testing.T) {
	t.Parallel()

	refusal := errors.New("refused in this test")
	tests := []struct {
		name    string
		arrange func(c *root.Clients)
		// want is how many clients the run had opened when it was refused.
		want int
	}{
		{
			name: "the first client cannot be opened",
			arrange: func(c *root.Clients) {
				c.Google = func(context.Context, string) (create.Google, error) { return nil, refusal }
			},
			want: 0,
		},
		{
			name:    "the second client is not wired",
			arrange: func(c *root.Clients) { c.OrgPolicies = nil },
			want:    1,
		},
		{
			// Google Cloud, the organization policies, the secrets, Cloud DNS, Cloud Build,
			// IAM and the budgets are open by then.
			name: "the last client cannot be opened",
			arrange: func(c *root.Clients) {
				c.Datasets = func(context.Context) (root.Datasets, error) { return nil, refusal }
			},
			want: 7,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			tt.arrange(w.clients)
			if _, err := root.Run(context.Background(), w.clients, &root.Request{Placement: w.p, Dir: w.dir, Mode: root.Check, Commit: "abc1234", GitHubToken: "test-token"}, &bytes.Buffer{}); err == nil {
				t.Fatal("Run() error = nil, want the refusal of a run that cannot open its clients")
			}
			if w.fake.Closed != tt.want {
				t.Errorf("the refused run closed %d client(s), want the %d it had opened", w.fake.Closed, tt.want)
			}
		})
	}
}

// TestEngineClosesWhenTheRunEnds: a run that opened all of its clients closes the eight of
// them (Google Cloud, the organization policies, the secrets, Cloud DNS, Cloud Build, IAM,
// the budgets and BigQuery), each once, whether it finishes or stops in a section. The
// count is exact for a check alone: the stand-in counts every seam it is closed as, and a
// check closes it as nothing but the engine's eight clients. Its verifier is a stand-in of
// its own, and it takes no lock, writes no marker and creates nothing.
func TestEngineClosesWhenTheRunEnds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		arrange func(w *world)
		// stops is whether the run ends on a section's error.
		stops bool
	}{
		{
			name:    "a check that finishes",
			arrange: func(*world) {},
		},
		{
			// The billing export is the last section: every section before it has run.
			name:    "a check that stops in its last section",
			arrange: func(w *world) { w.fake.Refuse["Dataset"] = errors.New("refused in this test") },
			stops:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			tt.arrange(w)
			_, err := root.Run(context.Background(), w.clients, &root.Request{Placement: w.p, Dir: w.dir, Mode: root.Check, Commit: "abc1234", GitHubToken: "test-token"}, &bytes.Buffer{})
			var stopped *root.StoppedError
			if stops := errors.As(err, &stopped); stops != tt.stops || (err != nil) != tt.stops {
				t.Fatalf("Run() error = %v, want a run that stops in a section: %t", err, tt.stops)
			}
			if w.fake.Closed != 8 {
				t.Errorf("the run closed %d client(s), want the 8 it had opened", w.fake.Closed)
			}
		})
	}
}

// TestReportComment: the plan's comment says Nothing only when the merge changes nothing
// and creates nothing; a pending creation is listed on its own.
func TestReportComment(t *testing.T) {
	t.Parallel()

	p, err := org.ReadPlacement("../org/testdata/imr/placement.json")
	if err != nil {
		t.Fatal(err)
	}
	report := &root.Report{}
	comment := report.Comment("0123456789abcdef", p)
	if strings.Contains(comment, "Nothing:") || !strings.Contains(comment, "- creations: creates the hosting organization rgb as the creating identity") {
		t.Errorf("with a pending creation:\n%s", comment)
	}
	p.HostingOrganizations = slices.DeleteFunc(p.HostingOrganizations, func(h org.HostingOrganization) bool { return !h.Created() })
	comment = report.Comment("0123456789abcdef", p)
	if !strings.Contains(comment, "Nothing: the root organization stands as placement.json says.") || strings.Contains(comment, "creations:") {
		t.Errorf("with nothing pending:\n%s", comment)
	}
}

// TestEnginePolicies: the root organization sets the organization-policy baseline on the
// created hosting organization's four folders from its record (the baseline on each,
// domain-restricted sharing with the public-invoker exception on the environment folders,
// the allowed contact domains on each); a check lists each policy to set, the apply makes
// them, the check after is clean, a policy moved by hand is brought back, and a record
// without a folder or a tag is a finding.
func TestEnginePolicies(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	report, _ := w.run(t, root.Check, false)
	got := whats(report)
	containsAll(t, got,
		"organization policies: sets compute.skipDefaultNetworkCreation on folder organization (123456789012345) of imp",
		"organization policies: sets iam.managed.disableServiceAccountKeyCreation on folder shared (900000000011) of imp",
		"organization policies: sets cloudbuild.allowedIntegrations on folder prd (900000000014) of imp",
		"organization policies: sets iam.allowedPolicyMemberDomains on folder tst (900000000012) of imp",
		"organization policies: sets essentialcontacts.managed.allowedContactDomains on folder stg (900000000013) of imp",
	)
	policies := 0
	for _, what := range got {
		if strings.HasPrefix(what, "organization policies: ") {
			policies++
		}
	}
	if want := len(root.OrganizationFolderBaseline) + 4*len(root.Baseline) + 3 + 4; policies != want {
		t.Errorf("%d policies to set, want %d (the organization folder's own, the baseline on four folders, member domains on three, contact domains on four)", policies, want)
	}
	if slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "iam.allowedPolicyMemberDomains on folder shared") }) {
		t.Errorf("domain-restricted sharing on the shared folder: %v", got)
	}

	if _, out := w.run(t, root.Apply, true); strings.Contains(out, "finding") {
		t.Fatalf("the apply:\n%s", out)
	}
	member := w.fake.OrgPolicies["folders/900000000012/policies/iam.allowedPolicyMemberDomains"]
	if member == nil || len(member.Rules) != 2 || !member.Rules[0].AllowAll || member.Rules[0].Condition == nil || member.Rules[0].Condition.Expression != "resource.matchTagId('tagKeys/281000000001', 'tagValues/282000000001')" || !slices.Equal(member.Rules[1].AllowedValues, []string{"C0a1b2c3d"}) {
		t.Errorf("domain-restricted sharing on tst = %+v", member)
	}
	network := w.fake.OrgPolicies["folders/123456789012345/policies/compute.skipDefaultNetworkCreation"]
	if network == nil || len(network.Rules) != 1 || network.Rules[0].Enforce == nil || !*network.Rules[0].Enforce {
		t.Errorf("the network constraint on the organization's folder = %+v", network)
	}
	contacts := w.fake.OrgPolicies["folders/900000000011/policies/essentialcontacts.managed.allowedContactDomains"]
	if contacts == nil || len(contacts.Rules) != 1 || contacts.Rules[0].Enforce == nil || !*contacts.Rules[0].Enforce || contacts.Rules[0].Parameters != `{"allowedDomains":["@imp.example"]}` {
		t.Errorf("contact domains on shared = %+v", contacts)
	}
	clean, out := w.run(t, root.Check, false)
	if !clean.Clean() {
		t.Errorf("the check after the apply is not clean:\n%s\nchanges: %v", out, whats(clean))
	}

	// A hand change: a constraint loosened on one folder.
	w.fake.OrgPolicies["folders/900000000014/policies/compute.vmExternalIpAccess"].Rules = []root.PolicyRule{{AllowAll: true}}
	drift, _ := w.run(t, root.Check, false)
	if want := "organization policies: brings compute.vmExternalIpAccess on folder prd (900000000014) of imp to the baseline"; !slices.Contains(whats(drift), want) || len(drift.Changes) != 1 {
		t.Errorf("drift changes = %v, want %q alone", whats(drift), want)
	}
	if _, err := root.Run(context.Background(), w.clients, &root.Request{Placement: w.p, Dir: w.dir, Mode: root.Apply, Commit: "abc1234", GitHubToken: "test-token"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if got := w.fake.OrgPolicies["folders/900000000014/policies/compute.vmExternalIpAccess"].Rules; len(got) != 1 || !got[0].DenyAll {
		t.Errorf("after the apply, compute.vmExternalIpAccess on prd = %+v", got)
	}

	// A record without the prd folder and without stg's tag: findings, and the other
	// policies stand.
	record, err := org.ReadRecord(w.dir, "imp")
	if err != nil {
		t.Fatal(err)
	}
	delete(record.Folders, "prd")
	delete(record.PublicInvokerTags, "stg")
	if err := record.Write(org.RecordPath(w.dir, "imp")); err != nil {
		t.Fatal(err)
	}
	partial, _ := w.run(t, root.Check, false)
	containsAll(t, partial.Findings,
		"the record of imp names no folder prd (folders), so no policy is set on it",
		"the record of imp names no public-invoker tag for stg (publicInvokerTags), so domain-restricted sharing is not set on folder stg",
	)
	if len(partial.Changes) != 0 || len(partial.Findings) != 2 {
		t.Errorf("partial record: changes %v, findings %q", whats(partial), partial.Findings)
	}
}

// pushWatch is the Org Policy stand-in of a run that creates rgb: it notes, for each
// policy the run sets, whether the creation's push had landed by then.
type pushWatch struct {
	root.OrgPolicies
	srv           *githubtest.Server
	repository    string
	branch        string
	before, after []string
}

// pushed reports whether rgb's repository carries the foundation: placement.json on its
// default branch, which the creation's push puts there.
func (p *pushWatch) pushed() bool {
	var pushed bool
	p.srv.Update(func() {
		repo, ok := p.srv.Repos[p.repository]
		if !ok {
			return
		}
		_, pushed = repo.Files[repo.Trees[repo.Refs["refs/heads/"+p.branch].SHA]+":placement.json"]
	})

	return pushed
}

func (p *pushWatch) CreatePolicy(ctx context.Context, parent string, policy *root.Policy) error {
	if p.pushed() {
		p.after = append(p.after, policy.Name)
	} else {
		p.before = append(p.before, policy.Name)
	}

	return p.OrgPolicies.CreatePolicy(ctx, parent, policy)
}

// TestEngineCreationBaseline: an apply that creates a hosting organization sets the
// organization-policy baseline on the four folders 1-org's first apply made before the
// creation's push, from which the new organization's own apply trigger applies its
// layers, and the policies section after the creations sets none of it again. A creation
// that stopped after its push left the baseline standing, and the run that finishes it
// reaches the same step and sets nothing again. A folder the creation's record lacks is a
// finding of the run once, not once from the creation and once from the section.
func TestEngineCreationBaseline(t *testing.T) {
	t.Parallel()

	// The baseline on rgb's four folders: each constraint on each, domain-restricted
	// sharing on the three environment folders, the contact domains on the four.
	baseline := 4*len(root.Baseline) + 3 + 4
	onFolders := func(names []string) int {
		n := 0
		for _, name := range names {
			if strings.HasPrefix(name, "folders/90000000002") {
				n++
			}
		}

		return n
	}
	start := func(t *testing.T, exec tofu) (*world, *pushWatch, func() (*root.Report, string, error)) {
		t.Helper()

		w, _, dir := creating(t)
		w.clients.Create.Exec = exec
		watch := &pushWatch{OrgPolicies: w.fake, srv: w.srv, repository: w.p.GithubOrganization + "/rgb-infrastructure", branch: w.p.GithubDefaultBranch}
		w.clients.OrgPolicies = func(context.Context, string) (root.OrgPolicies, error) { return watch, nil }
		apply := func() (*root.Report, string, error) {
			var out bytes.Buffer
			report, err := root.Run(context.Background(), w.clients, &root.Request{Placement: w.p, Dir: dir, Mode: root.Apply, Commit: "abc1234", GitHubToken: "test-token"}, &out)

			return report, out.String(), err
		}

		return w, watch, apply
	}

	t.Run("a creation that finishes", func(t *testing.T) {
		t.Parallel()

		_, watch, apply := start(t, tofu{})
		report, out, err := apply()
		if err != nil {
			t.Fatalf("Run() error = %v\n%s", err, out)
		}
		if !watch.pushed() {
			t.Fatalf("the creation pushed no foundation:\n%s", out)
		}
		if got := onFolders(watch.before); got != baseline || len(watch.after) != 0 {
			t.Errorf("%d of the baseline's %d policies on rgb's four folders were set before the creation's push, and %d policies after it: %v", got, baseline, len(watch.after), watch.after)
		}
		sets := 0
		for _, what := range whats(report) {
			if strings.HasPrefix(what, "organization policies: sets ") && strings.HasSuffix(what, " of rgb") {
				sets++
			}
		}
		if want := len(root.OrganizationFolderBaseline) + baseline; sets != want {
			t.Errorf("the report lists %d policies set for rgb, want each of the %d once:\n  %s", sets, want, strings.Join(whats(report), "\n  "))
		}
	})

	t.Run("a creation that stopped after its push, and the run that finishes it", func(t *testing.T) {
		t.Parallel()

		w, watch, apply := start(t, tofu{})
		// The withdrawal comes after the push.
		stop := errors.New("refused in this test")
		w.fake.Refuse["RevokeFolder"] = stop
		if _, out, err := apply(); !errors.Is(err, stop) {
			t.Fatalf("Run() of a creation whose withdrawal is refused = %v, want the refusal\n%s", err, out)
		}
		if !watch.pushed() {
			t.Fatal("the creation stopped before its push")
		}
		if got := onFolders(watch.before); got != baseline || len(watch.after) != 0 {
			t.Errorf("the creation that stopped after its push had set %d of the baseline's %d policies on rgb's four folders before the push, and %d policies after it: %v", got, baseline, len(watch.after), watch.after)
		}

		delete(w.fake.Refuse, "RevokeFolder")
		set := len(watch.before)
		report, out, err := apply()
		if err != nil {
			t.Fatalf("Run() after the stop error = %v\n%s", err, out)
		}
		if len(watch.before) != set || len(watch.after) != 0 || strings.Contains(out, "organization policies: ") {
			t.Errorf("the run that finished the creation set a policy again (%d before, %d now, %d after the push):\n%s", set, len(watch.before), len(watch.after), out)
		}
		if len(report.Created) != 1 || report.Created[0].Prefix != "rgb" || report.Created[0].Already {
			t.Errorf("the run after the stop created %+v, want rgb, finished by this run", report.Created)
		}
	})

	t.Run("a folder the record lacks is a finding once", func(t *testing.T) {
		t.Parallel()

		folders := rgbFolders()
		delete(folders, "prd")
		_, _, apply := start(t, tofu{folders: folders})
		report, out, err := apply()
		if err != nil {
			t.Fatalf("Run() error = %v\n%s", err, out)
		}
		lacking := 0
		for _, f := range report.Findings {
			if strings.Contains(f, "the record of rgb names no folder prd (folders), so no policy is set on it") {
				lacking++
			}
		}
		if lacking != 1 {
			t.Errorf("the finding of the folder rgb's record lacks is listed %d time(s), want once:\n  %s", lacking, strings.Join(report.Findings, "\n  "))
		}
	})
}

// TestEngineHostingMembersStay: a hosting organization's grants on the shared secrets
// are its own, made through the policy administration its creation gave its boot
// identity: the identities in its projects (recorded or not, created or under creation)
// and any Cloud Build service agent stay on the managed roles as they stand, while a
// stranger's grant goes.
func TestEngineHostingMembersStay(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	p, err := org.ReadPlacement("../org/testdata/imr/placement.json")
	if err != nil {
		t.Fatal(err)
	}
	w.p.HostingOrganizations = p.HostingOrganizations // imp created, rgb pending
	if _, out := w.run(t, root.Apply, true); strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	rgb := p.HostingOrganization("rgb")
	if rgb == nil || rgb.Created() {
		t.Fatalf("the fixture's rgb: %+v", rgb)
	}
	project := w.p.Projects[org.RootProjectKey]
	secret := "projects/" + project + "/secrets/imr-root-gbl-github-token"
	policyAdmin := "projects/" + project + "/roles/" + org.SecretPolicyAdminRole
	grant := func(role, member string) {
		for i, b := range w.fake.SecretPolicies[secret] {
			if b.Role == role {
				w.fake.SecretPolicies[secret][i].Members = append(slices.Clone(b.Members), member)

				return
			}
		}
		w.fake.SecretPolicies[secret] = append(w.fake.SecretPolicies[secret], org.Binding{Role: role, Members: []string{member}})
	}
	// rgb's environments' projects are not in its record yet: its 1-org granted them
	// before the creation records the projects.
	theirs := []string{
		rgb.BootIdentityMember(),
		"serviceAccount:rgb-tst-gbl-tofu@rgb-tst-gbl-core-9c9c.iam.gserviceaccount.com",
		"serviceAccount:imp-org-gbl-applier@imp-boot-gbl-core-a1b2.iam.gserviceaccount.com",
		"serviceAccount:imp-tst-gbl-deploy@imp-tst-gbl-core-1a2b.iam.gserviceaccount.com",
		"serviceAccount:service-100000000001@gcp-sa-cloudbuild.iam.gserviceaccount.com",
	}
	grant(policyAdmin, theirs[0])
	grant(policyAdmin, theirs[1])
	for _, m := range theirs[2:] {
		grant("roles/secretmanager.secretAccessor", m)
	}
	report, out := w.run(t, root.Check, false)
	if !report.Clean() {
		t.Errorf("the hosting organizations' grants are a change:\n%s\n%v", out, whats(report))
	}
	grant("roles/secretmanager.secretAccessor", "serviceAccount:stranger@elsewhere-gbl-core-9z9z.iam.gserviceaccount.com")
	grant(policyAdmin, "user:someone@imp.example")
	report, _ = w.run(t, root.Check, false)
	got := whats(report)
	if len(got) != 1 || !strings.HasPrefix(got[0], "secrets: sets the policy of imr-root-gbl-github-token: ") || strings.Contains(got[0], "stranger") || strings.Contains(got[0], "someone@") {
		t.Errorf("with strangers' grants: %v", got)
	}
	for _, m := range theirs {
		if !strings.Contains(got[0], m) {
			t.Errorf("the policy to set lacks %s:\n%s", m, got[0])
		}
	}
}

// TestEngineVerifiesIdentities: the apply keeps the applier's and the creating
// identity's tokens at each domain's apex, beside what the apex carries, and verifies
// each identity that is not an owner; a token Google does not see yet leaves a note and
// no error; a run again finds the owners and changes nothing; a check says the ownership
// is not compared.
func TestEngineVerifiesIdentities(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	applier, creator := w.p.ApplierIdentity(), w.p.CreatingIdentity()
	w.fake.Unowned[creator+"|clientbay.example"], w.fake.Unowned[creator+"|impapps.example"], w.fake.Unowned[applier+"|impapps.example"] = true, true, true
	w.fake.Unseen[applier+"|impapps.example"] = true
	report, out := w.run(t, root.Apply, true)
	if strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	project := w.p.Projects[org.RootProjectKey]
	clientbay, impapps := w.p.ZoneName("clientbay.example"), w.p.ZoneName("impapps.example")
	containsAll(t, whats(report),
		"verification: in the zone "+clientbay+": adds the token of "+applier+" for clientbay.example (a TXT record at the apex)",
		"verification: in the zone "+clientbay+": adds the token of "+creator+" for clientbay.example (a TXT record at the apex)",
		"verification: verifies "+creator+" as an owner of clientbay.example in Google's webmaster verification",
		"verification: verifies "+creator+" as an owner of impapps.example in Google's webmaster verification",
	)
	if slices.ContainsFunc(whats(report), func(s string) bool { return strings.Contains(s, "verifies "+applier) }) {
		t.Errorf("the applier was verified though Google does not see its token, or owns the domain already: %v", whats(report))
	}
	if !slices.ContainsFunc(report.Notes, func(n string) bool {
		return strings.HasPrefix(n, "the verification of "+applier+" as an owner of impapps.example waits: Google does not see the token at the domain's apex yet")
	}) {
		t.Errorf("notes = %q", report.Notes)
	}
	if !w.fake.Verified[creator+"|clientbay.example"] || !w.fake.Verified[creator+"|impapps.example"] || w.fake.Verified[applier+"|impapps.example"] {
		t.Errorf("verified = %v", w.fake.Verified)
	}
	apex := func(zone, domain string) root.RecordSet {
		for _, r := range w.fake.Records[project+"/"+zone] {
			if r.Name == domain+"." && r.Type == "TXT" {
				return r
			}
		}

		return root.RecordSet{}
	}
	if got, want := apex(clientbay, "clientbay.example").Data, []string{`"google-site-verification=imr-root-gbl-applier-clientbay-example"`, `"google-site-verification=imr-create-gbl-tofu-clientbay-example"`}; !slices.Equal(got, want) {
		t.Errorf("the apex of clientbay.example carries %q, want %q", got, want)
	}
	// A mail policy at an apex stays beside the tokens.
	w.fake.Records[project+"/"+impapps] = append(w.fake.Records[project+"/"+impapps], root.RecordSet{Name: "impapps.example.", Type: "TXT", TTL: 300, Data: []string{`"v=spf1 -all"`}})
	w.fake.Records[project+"/"+impapps] = slices.DeleteFunc(w.fake.Records[project+"/"+impapps], func(r root.RecordSet) bool {
		return r.Type == "TXT" && !slices.Contains(r.Data, `"v=spf1 -all"`)
	})
	report, _ = w.run(t, root.Apply, false)
	if got, want := apex(impapps, "impapps.example").Data, []string{`"v=spf1 -all"`, `"google-site-verification=imr-root-gbl-applier-impapps-example"`, `"google-site-verification=imr-create-gbl-tofu-impapps-example"`}; !slices.Equal(got, want) || apex(impapps, "impapps.example").TTL != 300 {
		t.Errorf("the apex of impapps.example carries %q (TTL %d), want %q at TTL 300", got, apex(impapps, "impapps.example").TTL, want)
	}
	for _, c := range whats(report) {
		if strings.HasPrefix(c, "verification: verifies") {
			t.Errorf("verified again: %s", c)
		}
	}
	// Google sees the applier's token now.
	delete(w.fake.Unseen, applier+"|impapps.example")
	report, _ = w.run(t, root.Apply, false)
	if want := []string{"verification: verifies " + applier + " as an owner of impapps.example in Google's webmaster verification"}; !slices.Equal(whats(report), want) {
		t.Errorf("changes = %v, want %v", whats(report), want)
	}
	report, _ = w.run(t, root.Apply, false)
	if !report.Clean() {
		t.Errorf("a run again changes: %v", whats(report))
	}
	report, _ = w.run(t, root.Check, false)
	if !report.Clean() || !slices.ContainsFunc(report.Notes, func(n string) bool { return strings.Contains(n, "was not compared: this run cannot act as them") }) {
		t.Errorf("the check: changes %v, notes %q", whats(report), report.Notes)
	}
}

// TestEngineZoneWaitsForTheApplier: Cloud DNS refuses the zone of a domain Google holds
// as verified until the applier owns it, which its token where the domain's DNS is
// served today lets it; the apply says which record, as a finding, and makes the zone on
// the run after Google sees it.
func TestEngineZoneWaitsForTheApplier(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	applier := w.p.ApplierIdentity()
	if _, out := w.run(t, root.Apply, true); strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	// The zone of clientbay.example is gone (README.md, "Making a zone again"), and the
	// applier's ownership of the domain with it; Google does not see its token.
	project := w.p.Projects[org.RootProjectKey]
	zone := w.p.ZoneName("clientbay.example")
	delete(w.fake.ZoneMap[project], zone)
	delete(w.fake.Records, project+"/"+zone)
	w.fake.Unowned[applier+"|clientbay.example"] = true
	w.fake.Unseen[applier+"|clientbay.example"] = true
	w.fake.Refuse["CreateZone"] = errors.New("googleapi: Error 403: Please verify ownership of the 'clientbay.example.' domain (or a project parent domain) at http://www.google.com/webmasters/verification/ and try again, " + create.OwnershipCode)
	report, out := w.run(t, root.Apply, false)
	want := "Cloud DNS asks the maker of the zone " + zone + " to own clientbay.example in Google's webmaster verification, and the zone waits: where clientbay.example's DNS is served today (the registrar's, until the delegation), a person adds a TXT record at the apex with the value google-site-verification=imr-root-gbl-applier-clientbay-example, the token of " + applier
	if !slices.ContainsFunc(report.Findings, func(f string) bool { return strings.HasPrefix(f, want) }) {
		t.Errorf("findings = %q\n%s", report.Findings, out)
	}
	if slices.ContainsFunc(whats(report), func(s string) bool { return strings.Contains(s, "clientbay") }) {
		t.Errorf("the zone or its records were made: %v", whats(report))
	}
	// The person put the record there; the refusal stands once more, for the first try.
	delete(w.fake.Unseen, applier+"|clientbay.example")
	delete(w.fake.Refuse, "CreateZone")
	w.fake.RefuseOnce["CreateZone"] = errors.New("googleapi: Error 403: " + create.OwnershipCode)
	report, out = w.run(t, root.Apply, false)
	if len(report.Findings) != 0 || !strings.Contains(out, applier+" owns clientbay.example in Google's webmaster verification now, by the record a person put where the domain's DNS is served; the zone can be made.") {
		t.Errorf("findings = %q\n%s", report.Findings, out)
	}
	containsAll(t, whats(report), "zones: creates the zone "+zone+" for clientbay.example", "zones: in the zone "+zone+": hands beacon.clientbay.example onward",
		"verification: in the zone "+zone+": adds the token of "+applier+" for clientbay.example (a TXT record at the apex)")
	if _, ok := w.fake.ZoneMap[project][zone]; !ok || !w.fake.Verified[applier+"|clientbay.example"] {
		t.Errorf("zone made %v, verified %v", ok, w.fake.Verified)
	}
}

// TestEngineDeclaredRecords: the records a domain declares are written as declared, a
// TXT value quoted, with the apex TXT set keeping the owners' tokens beside them; a
// changed value rewrites the set; a record taken out of the placement stays.
func TestEngineDeclaredRecords(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	if _, out := w.run(t, root.Apply, true); strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	project := w.p.Projects[org.RootProjectKey]
	zone := w.p.ZoneName("clientbay.example")
	d := w.p.Domains["clientbay.example"]
	d.Records = []org.Record{
		{Name: "@", Type: "TXT", Data: []string{"v=spf1 -all"}},
		{Name: "@", Type: "MX", TTL: 3600, Data: []string{"1 smtp.google.com."}},
		{Name: "_dmarc", Type: "TXT", Data: []string{`"v=DMARC1; p=reject"`}},
	}
	w.p.Domains["clientbay.example"] = d
	report, _ := w.run(t, root.Check, false)
	containsAll(t, whats(report),
		"zones: in the zone "+zone+": writes clientbay.example TXT \"v=spf1 -all\"",
		"writes clientbay.example MX 1 smtp.google.com.",
		"writes _dmarc.clientbay.example TXT \"v=DMARC1; p=reject\"",
	)
	if _, out := w.run(t, root.Apply, false); strings.Contains(out, "finding") {
		t.Fatalf("the apply:\n%s", out)
	}
	find := func(name, typ string) root.RecordSet {
		for _, r := range w.fake.Records[project+"/"+zone] {
			if r.Name == name && r.Type == typ {
				return r
			}
		}

		return root.RecordSet{}
	}
	apex := find("clientbay.example.", "TXT")
	if len(apex.Data) != 3 || apex.Data[0] != `"v=spf1 -all"` || !strings.HasPrefix(apex.Data[1], `"google-site-verification=`) || !strings.HasPrefix(apex.Data[2], `"google-site-verification=`) {
		t.Errorf("the apex TXT set carries %q, want the declared value and the two owners' tokens", apex.Data)
	}
	if got := find("clientbay.example.", "MX"); got.TTL != 3600 || !slices.Equal(got.Data, []string{"1 smtp.google.com."}) {
		t.Errorf("MX = %+v", got)
	}
	if got := find("_dmarc.clientbay.example.", "TXT"); got.TTL != 300 || !slices.Equal(got.Data, []string{`"v=DMARC1; p=reject"`}) {
		t.Errorf("_dmarc = %+v", got)
	}
	d.Records = []org.Record{{Name: "@", Type: "TXT", Data: []string{"v=spf1 include:_spf.google.com ~all"}}}
	w.p.Domains["clientbay.example"] = d
	report, _ = w.run(t, root.Apply, false)
	containsAll(t, whats(report), "zones: in the zone "+zone+": writes clientbay.example TXT \"v=spf1 include:_spf.google.com ~all\"")
	apex = find("clientbay.example.", "TXT")
	if len(apex.Data) != 3 || apex.Data[0] != `"v=spf1 include:_spf.google.com ~all"` || slices.Contains(apex.Data, `"v=spf1 -all"`) {
		t.Errorf("after the change the apex TXT set carries %q, want the new value and the two tokens", apex.Data)
	}
	if got := find("clientbay.example.", "MX"); len(got.Data) == 0 {
		t.Error("the MX record taken out of the placement was deleted; it stays until a person deletes it")
	}
	clean, _ := w.run(t, root.Check, false)
	if got := whats(clean); len(got) != 0 {
		t.Errorf("changes after the apply: %v", got)
	}
}

// TestDestroyDropsPlanCheck: the root's destroy takes the plan trigger's check out of the
// repository's ruleset, so the journal line's pull request merges on the review alone;
// run again, it finds the project gone and the check out already.
func TestDestroyDropsPlanCheck(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	if _, out := w.run(t, root.Apply, true); strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	ctx := context.Background()
	gh := github.New(w.srv.URL, "test-token")
	rules := func() []string {
		listed, err := gh.Rulesets(ctx, w.p.GithubOrganization, w.p.SourceRepo)
		if err != nil {
			t.Fatal(err)
		}
		rs, err := gh.Ruleset(ctx, w.p.GithubOrganization, w.p.SourceRepo, listed[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		var types []string
		for _, r := range rs.Rules {
			types = append(types, r.Type)
		}

		return types
	}
	if !slices.Contains(rules(), "required_status_checks") {
		t.Fatalf("the ruleset after the apply requires no check: %v", rules())
	}
	token := func(context.Context) (string, error) { return "test-token", nil }
	w.p.HostingOrganizations = nil // the fixture's hosting organization, destroyed first in its own repository
	var buf bytes.Buffer
	if err := root.Destroy(ctx, w.clients, &root.DestroyRequest{Placement: w.p, GithubToken: token}, &buf); err != nil {
		t.Fatalf("Destroy() = %v\n%s", err, buf.String())
	}
	if want := "Took the plan trigger's check out of the ruleset \"default branch\" of " + w.p.GithubOrganization + "/" + w.p.SourceRepo; !strings.Contains(buf.String(), want) {
		t.Errorf("Destroy() printed:\n%s\nwant %q", buf.String(), want)
	}
	if got := rules(); slices.Contains(got, "required_status_checks") || !slices.Contains(got, "pull_request") {
		t.Errorf("the ruleset after the destroy has the rules %v, want the pull-request rule without the required check", got)
	}
	buf.Reset()
	if err := root.Destroy(ctx, w.clients, &root.DestroyRequest{Placement: w.p, GithubToken: token}, &buf); err != nil {
		t.Fatalf("Destroy() again = %v\n%s", err, buf.String())
	}
	for _, want := range []string{"is gone already", "requires no check already"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("Destroy() again printed:\n%s\nwant %q", buf.String(), want)
		}
	}
}

// budgetNamed is the budget of the display name on the world's billing account, nil
// when none stands.
func budgetNamed(w *world, name string) *org.Budget {
	for i, b := range w.fake.SpendBudgets[w.p.BillingAccount] {
		if b.DisplayName == name {
			return &w.fake.SpendBudgets[w.p.BillingAccount][i]
		}
	}

	return nil
}

// TestEngineBudgets: the root organization's spend budget on the whole billing account
// and its budget on its own folder and its hosting organizations' folders are made when
// missing, brought back when changed by hand, kept as the creating identity by an apply,
// and noted as not compared by a run refused the read.
func TestEngineBudgets(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	report, _ := w.run(t, root.Check, false)
	containsAll(t, whats(report),
		`budgets: makes the spend budget "imr billing account" on billing account 012345-6789AB-CDEF01: 1500 a month in the account's currency on every project of the account, with alerts at 50, 90 and 100 percent of it to the account's administrators and users`,
		`budgets: makes the spend budget "imr organizations" on billing account 012345-6789AB-CDEF01: 1000 a month in the account's currency on folders 100, 123456789012345, with alerts at 50, 90 and 100 percent of it to the account's administrators and users`,
	)
	w.run(t, root.Apply, true)
	total, organizations := budgetNamed(w, "imr billing account"), budgetNamed(w, "imr organizations")
	if total == nil || total.Name == "" || total.Units != 1500 || len(total.Ancestors) != 0 || !slices.Equal(total.Thresholds, []float64{0.5, 0.9, 1}) {
		t.Fatalf("the whole-account budget made = %+v", total)
	}
	if organizations == nil || organizations.Units != 1000 || !slices.Equal(organizations.Ancestors, []string{"folders/100", "folders/123456789012345"}) || !slices.Equal(organizations.Thresholds, []float64{0.5, 0.9, 1}) {
		t.Fatalf("the organizations' budget made = %+v", organizations)
	}
	if len(w.fake.BudgetIdentities) != 0 {
		t.Errorf("the bootstrap opened the Budgets API as %v, want as itself", w.fake.BudgetIdentities)
	}
	if clean, out := w.run(t, root.Check, false); !clean.Clean() {
		t.Errorf("the check after the apply is not clean:\n%s\nchanges: %v", out, whats(clean))
	}

	// A hand change: the organizations' amount lowered in the console.
	budgetNamed(w, "imr organizations").Units = 100
	drift, _ := w.run(t, root.Check, false)
	if want := `budgets: brings the spend budget "imr organizations" on billing account 012345-6789AB-CDEF01 to 1000 a month on folders 100, 123456789012345, with alerts at 50, 90 and 100 percent`; !slices.Contains(whats(drift), want) || len(drift.Changes) != 1 {
		t.Errorf("drift changes = %v, want %q alone", whats(drift), want)
	}
	w.run(t, root.Apply, false)
	if got := budgetNamed(w, "imr organizations"); got == nil || got.Units != 1000 || got.CurrencyCode != "USD" {
		t.Errorf("after the apply, the budget = %+v", got)
	}
	if want := "imr-create-gbl-tofu@imr-root-gbl-core-c3d4.iam.gserviceaccount.com"; !slices.Equal(w.fake.BudgetIdentities, []string{want}) {
		t.Errorf("the apply opened the Budgets API as %v, want as the creating identity %s", w.fake.BudgetIdentities, want)
	}

	// A plan trigger's run holds nothing on the billing account: a note, no change.
	w.fake.Refuse["Budgets"] = status.Error(codes.PermissionDenied, "no")
	plan, _ := w.run(t, root.Plan, false)
	containsAll(t, plan.Notes, "the spend budgets on billing account 012345-6789AB-CDEF01 were not compared: this run holds no read of the billing account")
	if slices.ContainsFunc(whats(plan), func(s string) bool { return strings.HasPrefix(s, "budgets: ") }) {
		t.Errorf("a refused read changed budgets: %v", whats(plan))
	}
}

// TestEngineNoTotalBudget: a root organization whose placement names no monthlyBudget
// keeps no spend budget on the whole billing account, and still makes and keeps its
// budget on its own folder and its hosting organizations' folders.
func TestEngineNoTotalBudget(t *testing.T) {
	t.Parallel()

	const account = "012345-6789AB-CDEF01"
	w := newWorld(t)
	w.p.MonthlyBudget = 0
	report, _ := w.run(t, root.Check, false)
	if total := `budgets: makes the spend budget "imr billing account"`; slices.ContainsFunc(whats(report), func(s string) bool { return strings.HasPrefix(s, total) }) {
		t.Errorf("changes = %v, want none that begins %q", whats(report), total)
	}
	containsAll(t, whats(report), `budgets: makes the spend budget "imr organizations" on billing account 012345-6789AB-CDEF01: 1000 a month in the account's currency on folders 100, 123456789012345, with alerts at 50, 90 and 100 percent of it to the account's administrators and users`)
	w.run(t, root.Apply, true)
	if made := w.fake.SpendBudgets[account]; len(made) != 1 || made[0].DisplayName != "imr organizations" {
		t.Fatalf("budgets made = %+v, want the organizations' alone", made)
	}
	if clean, out := w.run(t, root.Check, false); !clean.Clean() {
		t.Errorf("the check after the apply is not clean:\n%s\nchanges: %v", out, whats(clean))
	}
}

// TestEngineOrganizationsBudgetFolders: the organizations' budget counts the folders the
// run knows, the root organization's own and each hosting organization's. A run that
// knows every folder holds the budget to them exactly; one that does not (an entry
// without a folder) leaves a folder the budget counts beyond them in place; one that
// knows no folder makes and compares nothing, and notes it.
func TestEngineOrganizationsBudgetFolders(t *testing.T) {
	t.Parallel()

	const (
		name = "imr organizations"
		rgb  = "folders/900000000007"
	)
	standing := func(t *testing.T) *world {
		t.Helper()

		w := newWorld(t)
		w.run(t, root.Apply, true)
		if b := budgetNamed(w, name); b == nil {
			t.Fatalf("the bootstrap's apply made no budget %q", name)
		}

		return w
	}
	budgetChanges := func(r *root.Report) []string {
		var out []string
		for _, c := range whats(r) {
			if strings.HasPrefix(c, "budgets: ") {
				out = append(out, c)
			}
		}

		return out
	}
	toFolders := func(folders string) string {
		return `budgets: brings the spend budget "imr organizations" on billing account 012345-6789AB-CDEF01 to 1000 a month on ` + folders + `, with alerts at 50, 90 and 100 percent`
	}

	t.Run("a folder taken out by hand is put back", func(t *testing.T) {
		t.Parallel()

		w := standing(t)
		budgetNamed(w, name).Ancestors = []string{"folders/100"}
		check, _ := w.run(t, root.Check, false)
		if got, want := budgetChanges(check), []string{toFolders("folders 100, 123456789012345")}; !slices.Equal(got, want) {
			t.Errorf("budget changes = %v, want %v", got, want)
		}
		w.run(t, root.Apply, false)
		if got := budgetNamed(w, name).Ancestors; !slices.Equal(got, []string{"folders/100", "folders/123456789012345"}) {
			t.Errorf("after the apply, the budget counts %v", got)
		}
	})

	t.Run("an entry taken out of hostingOrganizations leaves the budget", func(t *testing.T) {
		t.Parallel()

		w := standing(t)
		w.p.HostingOrganizations = nil
		check, _ := w.run(t, root.Check, false)
		if got, want := budgetChanges(check), []string{toFolders("folder 100")}; !slices.Equal(got, want) {
			t.Errorf("budget changes = %v, want %v", got, want)
		}
		w.run(t, root.Apply, false)
		if got := budgetNamed(w, name).Ancestors; !slices.Equal(got, []string{"folders/100"}) {
			t.Errorf("after the apply, the budget counts %v, want folder 100 alone", got)
		}
	})

	t.Run("an entry without a folder leaves a folder the budget counts in place", func(t *testing.T) {
		t.Parallel()

		w := standing(t)
		w.p.HostingOrganizations = append(w.p.HostingOrganizations, org.HostingOrganization{Prefix: "rgb", BootProject: "rgb-boot-gbl-core-e5f6"})
		b := budgetNamed(w, name)
		b.Ancestors = append(b.Ancestors, rgb)
		if check, out := w.run(t, root.Check, false); len(budgetChanges(check)) != 0 {
			t.Errorf("the check changes budgets:\n%s\nchanges: %v", out, budgetChanges(check))
		}
		if apply, out := w.run(t, root.Apply, true); len(budgetChanges(apply)) != 0 {
			t.Errorf("the bootstrap's apply changes budgets:\n%s\nchanges: %v", out, budgetChanges(apply))
		}
		budgetNamed(w, name).Units = 100
		check, _ := w.run(t, root.Check, false)
		if got, want := budgetChanges(check), []string{toFolders("folders 100, 123456789012345, 900000000007")}; !slices.Equal(got, want) {
			t.Errorf("budget changes = %v, want %v", got, want)
		}
		w.run(t, root.Apply, true)
		if got := budgetNamed(w, name); got.Units != 1000 || !slices.Equal(got.Ancestors, []string{"folders/100", "folders/123456789012345", rgb}) {
			t.Errorf("after the apply, the budget = %+v, want 1000 on the three folders", got)
		}
	})

	t.Run("a folder no entry names leaves the budget when every folder is known", func(t *testing.T) {
		t.Parallel()

		w := standing(t)
		b := budgetNamed(w, name)
		b.Ancestors = append(b.Ancestors, rgb)
		check, _ := w.run(t, root.Check, false)
		if got, want := budgetChanges(check), []string{toFolders("folders 100, 123456789012345")}; !slices.Equal(got, want) {
			t.Errorf("budget changes = %v, want %v", got, want)
		}
		w.run(t, root.Apply, false)
		if got := budgetNamed(w, name).Ancestors; !slices.Equal(got, []string{"folders/100", "folders/123456789012345"}) {
			t.Errorf("after the apply, the budget counts %v", got)
		}
	})

	t.Run("a run that knows no folder makes no budget", func(t *testing.T) {
		t.Parallel()

		w := standing(t)
		w.fake.SpendBudgets[w.p.BillingAccount] = slices.DeleteFunc(w.fake.SpendBudgets[w.p.BillingAccount], func(b org.Budget) bool { return b.DisplayName == name })
		w.p.HostingOrganizations = nil
		delete(w.fake.Folders, "organizations/"+w.p.OrganizationID+"|"+w.p.Prefix)
		check, _ := w.run(t, root.Check, false)
		if slices.ContainsFunc(whats(check), func(s string) bool { return strings.Contains(s, `"imr organizations"`) }) {
			t.Errorf("changes = %v, want none of %q", whats(check), name)
		}
		containsAll(t, check.Notes, `the spend budget "imr organizations" on billing account 012345-6789AB-CDEF01 was not compared: this run knows no folder of the organization's, and a budget on no folder would count the whole account`)
		w.run(t, root.Apply, true)
		if b := budgetNamed(w, name); b != nil {
			t.Errorf("the apply made the budget %+v, want none", b)
		}
	})
}

// TestEngineBillingExport: the dataset the billing export lands in is made when missing
// (and nothing is looked for in it that run), then the three exports' tables are looked
// for: one missing, or a usage table unwritten for days, is a finding.
func TestEngineBillingExport(t *testing.T) {
	t.Parallel()

	const project = "imr-root-gbl-core-c3d4"
	w := newWorld(t)
	report, _ := w.run(t, root.Check, false)
	containsAll(t, whats(report), "billing export: makes the dataset billing in imr-root-gbl-core-c3d4 (US), where the billing export lands")
	if slices.ContainsFunc(report.Findings, func(f string) bool { return strings.Contains(f, "billing export") }) {
		t.Errorf("a finding about the export before its dataset stands: %q", report.Findings)
	}
	w.run(t, root.Apply, true)
	if got := w.fake.Datasets[project+"/billing"]; got != "US" {
		t.Errorf("the dataset's location = %q, want US", got)
	}
	if clean, out := w.run(t, root.Check, false); !clean.Clean() {
		t.Errorf("the check after the apply is not clean:\n%s\nchanges: %v, findings: %q", out, whats(clean), clean.Findings)
	}

	// The export never pointed at the dataset: three findings, one per export.
	w.fake.Landed = nil
	missing, _ := w.run(t, root.Check, false)
	containsAll(t, missing.Findings,
		`the billing export has not landed in imr-root-gbl-core-c3d4.billing: the table gcp_billing_export_v1_012345_6789AB_CDEF01 is not there; in the Billing console, a person points the standard usage cost export of billing account 012345-6789AB-CDEF01 at the dataset, once (README.md, "Spend budgets and the billing export"), and the table appears within hours, the pricing export's within two days`,
		"the table gcp_billing_export_resource_v1_012345_6789AB_CDEF01 is not there; in the Billing console, a person points the detailed usage cost export",
		"the table cloud_pricing_export is not there; in the Billing console, a person points the pricing export",
	)
	if len(missing.Findings) != 3 || len(missing.Changes) != 0 {
		t.Errorf("findings = %q, changes = %v; want three findings alone", missing.Findings, whats(missing))
	}

	// The export turned off: the usage tables unwritten for four days; the pricing table's
	// age says nothing.
	now := time.Now()
	w.fake.DatasetTables[project+"/billing"] = []root.TableInfo{
		{ID: "gcp_billing_export_v1_012345_6789AB_CDEF01", LastModified: now.Add(-4 * 24 * time.Hour)},
		{ID: "gcp_billing_export_resource_v1_012345_6789AB_CDEF01", LastModified: now.Add(-time.Hour)},
		{ID: "cloud_pricing_export", LastModified: now.Add(-40 * 24 * time.Hour)},
	}
	stale, _ := w.run(t, root.Check, false)
	containsAll(t, stale.Findings, `the billing export to imr-root-gbl-core-c3d4.billing stopped: the table gcp_billing_export_v1_012345_6789AB_CDEF01 was last written 4 days ago; in the Billing console, the standard usage cost export of billing account 012345-6789AB-CDEF01 should still point at the dataset (README.md, "Spend budgets and the billing export")`)
	if len(stale.Findings) != 1 {
		t.Errorf("findings = %q, want the stale usage table alone", stale.Findings)
	}
}

// TestDestroyDeletesZonesAheadOfTheProject: the destroy deletes each zone of the root
// project, its record sets first, before the project, so the zones' name servers are
// free at once (a zone deleted with its project holds them until the project purges);
// and the apply that stood the organization up kept the break-glass account's two roles
// on the project.
func TestDestroyDeletesZonesAheadOfTheProject(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	_, out := w.run(t, root.Apply, true)
	if strings.Contains(out, "finding") {
		t.Fatalf("the first apply:\n%s", out)
	}
	project := w.p.Projects[org.RootProjectKey]
	for _, want := range []string{
		"grants user:" + w.p.BreakGlassAccount + " roles/bigquery.admin on project " + project + ", for pointing the billing export at its dataset",
		"grants user:" + w.p.BreakGlassAccount + " roles/serviceusage.serviceUsageConsumer on project " + project + ", for the quota its checks at a terminal bill to the project",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the apply printed:\n%s\nwant %q", out, want)
		}
	}
	if len(w.fake.ZoneMap[project]) == 0 {
		t.Fatalf("the apply made no zone in %s", project)
	}
	budgets := []string{"imr organizations", "imr billing account"}
	for _, name := range budgets {
		if budgetNamed(w, name) == nil {
			t.Fatalf("the budget %q does not stand before the destroy", name)
		}
	}
	ctx := context.Background()
	token := func(context.Context) (string, error) { return "test-token", nil }
	w.p.HostingOrganizations = nil
	var buf bytes.Buffer
	if err := root.Destroy(ctx, w.clients, &root.DestroyRequest{Placement: w.p, GithubToken: token}, &buf); err != nil {
		t.Fatalf("Destroy() = %v\n%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "Deleted the zone ") || !strings.Contains(buf.String(), "ahead of the project") {
		t.Errorf("Destroy() printed:\n%s\nwant each zone deleted ahead of the project", buf.String())
	}
	for _, name := range budgets {
		if budgetLine := `Deleted the spend budget "` + name + `" off billing account ` + w.p.BillingAccount + "."; !strings.Contains(buf.String(), budgetLine) {
			t.Errorf("Destroy() printed:\n%s\nwant %q", buf.String(), budgetLine)
		}
		if budgetNamed(w, name) != nil {
			t.Errorf("the budget %q stands after the destroy", name)
		}
	}
	var again bytes.Buffer
	if err := root.Destroy(ctx, w.clients, &root.DestroyRequest{Placement: w.p, GithubToken: token}, &again); err != nil {
		t.Fatalf("Destroy() again = %v\n%s", err, again.String())
	}
	for _, name := range budgets {
		if gone := `No spend budget "` + name + `" stands on billing account ` + w.p.BillingAccount + ": nothing to delete."; !strings.Contains(again.String(), gone) {
			t.Errorf("Destroy() again printed:\n%s\nwant %q", again.String(), gone)
		}
	}
	if n := len(w.fake.ZoneMap[project]); n != 0 {
		t.Errorf("%d zone(s) left in %s after the destroy", n, project)
	}
	projectAt := slices.Index(w.fake.Deletions, "project "+project)
	if projectAt < 0 {
		t.Fatalf("the project's deletion is not recorded: %v", w.fake.Deletions)
	}
	zones := 0
	for i, d := range w.fake.Deletions {
		if strings.HasPrefix(d, "zone "+project+"/") {
			zones++
			if i > projectAt {
				t.Errorf("%s was deleted after the project: %v", d, w.fake.Deletions)
			}
		}
	}
	if zones == 0 {
		t.Errorf("no zone deletion recorded: %v", w.fake.Deletions)
	}
}

// TestDeleteZonesSaysWhenAZonesRecordsWent: a zone whose record sets are deleted and
// whose own deletion then fails is said to stand without them, since the names under it
// have stopped answering by then, and that a run again goes on; the run again deletes no
// record set twice, deletes the zone, and a failure then claims no record set of its own.
func TestDeleteZonesSaysWhenAZonesRecordsWent(t *testing.T) {
	t.Parallel()

	const (
		project = "imp-net-gbl-core-9c0d"
		zone    = "imp-net-gbl-dns-apps"
		name    = "apps.imp.example"
		went    = "the 2 record set(s) of zone imp-net-gbl-dns-apps (apps.imp.example) are deleted and the zone is not, so the names under apps.imp.example have stopped answering while the zone still holds its name servers; the destroy run again goes on from the zone's deletion"
		backend = "googleapi: Error 503: Backend Error"
	)
	ctx := context.Background()
	fake := roottest.New()
	clients := &root.Clients{}
	fake.Clients(clients)
	if err := fake.CreateZone(ctx, project, root.Zone{Name: zone, DNSName: name + "."}); err != nil {
		t.Fatal(err)
	}
	records := []root.RecordSet{
		{Name: "quill." + name + ".", Type: "A", TTL: 300, Data: []string{"203.0.113.10"}},
		{Name: name + ".", Type: "TXT", TTL: 300, Data: []string{`"v=spf1 -all"`}},
	}
	if err := fake.ChangeRecordSets(ctx, project, zone, records, nil); err != nil {
		t.Fatal(err)
	}
	fake.Refuse["DeleteZone"] = errors.New("dns.ManagedZonesService.Delete(): " + backend)
	var out bytes.Buffer
	err := root.DeleteZones(ctx, clients, project, &out)
	if err == nil || !strings.Contains(err.Error(), went) || !strings.Contains(err.Error(), backend) {
		t.Fatalf("DeleteZones() = %v\nwant an error that says %q and carries Cloud DNS's own (%s)", err, went, backend)
	}
	if strings.Contains(out.String(), "Deleted the zone") {
		t.Errorf("DeleteZones() printed:\n%s\nwant no zone said deleted", out.String())
	}
	if n := len(fake.Records[project+"/"+zone]); n != 2 {
		t.Errorf("the zone holds %d record set(s) after the failed run, want its apex NS and SOA alone", n)
	}
	// The run again, the zone's deletion still failing: no record set went on this run.
	asked := len(fake.Calls)
	err = root.DeleteZones(ctx, clients, project, &out)
	if err == nil || strings.Contains(err.Error(), "are deleted and the zone is not") || !strings.Contains(err.Error(), backend) {
		t.Fatalf("DeleteZones() again = %v\nwant Cloud DNS's own error (%s), claiming no record set deleted", err, backend)
	}
	delete(fake.Refuse, "DeleteZone")
	if err := root.DeleteZones(ctx, clients, project, &out); err != nil {
		t.Fatalf("DeleteZones() once the zone's deletion passes = %v\n%s", err, out.String())
	}
	if slices.ContainsFunc(fake.Calls[asked:], func(call string) bool { return strings.HasPrefix(call, "ChangeRecordSets(") }) {
		t.Errorf("the runs again changed record sets, which the first run had deleted: %v", fake.Calls[asked:])
	}
	if !strings.Contains(out.String(), "Deleted the zone imp-net-gbl-dns-apps (apps.imp.example) ahead of the project") || len(fake.ZoneMap[project]) != 0 {
		t.Errorf("DeleteZones() printed:\n%s\nand the project holds %v, want the zone deleted and said so", out.String(), fake.ZoneMap[project])
	}
}

// TestTransferAgentMadeAheadOfTheConsoleStep: the first apply makes the BigQuery Data
// Transfer Service's agent in the root project and grants it its role, so the console
// step that points the pricing export at the dataset finds it ready; the next run
// changes nothing; and a root whose agent Google made and granted already (the console
// step done before this build) is left as it is, no agent asked for.
func TestTransferAgentMadeAheadOfTheConsoleStep(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	project := w.p.Projects[org.RootProjectKey]
	agent := "serviceAccount:service-" + w.p.ProjectNumbers[org.RootProjectKey] + "@gcp-sa-bigquerydatatransfer.iam.gserviceaccount.com"
	want := "makes the BigQuery Data Transfer Service's agent in project " + project + " and grants it roles/bigquerydatatransfer.serviceAgent, ahead of the pricing export's console step"
	_, out := w.run(t, root.Apply, true)
	if !strings.Contains(out, want) {
		t.Errorf("the apply printed:\n%s\nwant %q", out, want)
	}
	if !slices.Contains(w.fake.Agents, project+"/bigquerydatatransfer.googleapis.com") {
		t.Errorf("agents asked for = %v, want the transfer service's in %s", w.fake.Agents, project)
	}
	if !bound(w.fake.Policies["projects/"+project], "roles/bigquerydatatransfer.serviceAgent", agent) {
		t.Errorf("the project's policy does not hold the agent's role:\n%v", w.fake.Policies["projects/"+project])
	}
	again, _ := w.run(t, root.Check, false)
	for _, c := range again.Changes {
		if strings.Contains(c.What, "Data Transfer") {
			t.Errorf("the next run would change %q", c.What)
		}
	}
	if len(w.fake.Agents) != 1 {
		t.Errorf("agents asked for after the check = %v, want the one", w.fake.Agents)
	}

	made := newWorld(t)
	madeProject := made.p.Projects[org.RootProjectKey]
	madeAgent := "serviceAccount:service-" + made.p.ProjectNumbers[org.RootProjectKey] + "@gcp-sa-bigquerydatatransfer.iam.gserviceaccount.com"
	made.fake.Policies["projects/"+madeProject] = append(made.fake.Policies["projects/"+madeProject], org.Binding{Role: "roles/bigquerydatatransfer.serviceAgent", Members: []string{madeAgent}})
	_, out = made.run(t, root.Apply, true)
	if strings.Contains(out, "Data Transfer") {
		t.Errorf("an agent Google made already was touched:\n%s", out)
	}
	if len(made.fake.Agents) != 0 {
		t.Errorf("agents asked for = %v, want none", made.fake.Agents)
	}
}

// bound reports whether the bindings give the member the role.
func bound(bindings []org.Binding, role, member string) bool {
	for _, b := range bindings {
		if b.Role == role && slices.Contains(b.Members, member) {
			return true
		}
	}

	return false
}
