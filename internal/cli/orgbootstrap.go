// orgbootstrap.go is bedrock org bootstrap: the one thing made by hand, the root
// organization, by one command run as the break-glass account (README.md, "Bootstrapped
// by one command"). From it every hosting organization is created by pull request.

package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"
	"github.com/spf13/cobra"

	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/org"
	"github.com/impulseframework/bedrock/internal/prompt"
	"github.com/impulseframework/bedrock/internal/release"
	rootorg "github.com/impulseframework/bedrock/internal/root"
)

// The command, and the region the root project is in when none is named; the Bot
// Account's token is read from the variable every GitHub token is (github.TokenEnv).
const (
	bootstrapCommand = "bootstrap"
	defaultRegion    = "us-central1"
	domainFlag       = "domain"
)

// bootstrapFlags is what the command drafts the placement from.
type bootstrapFlags struct {
	prefix, organization, billingAccount, githubOrganization, defaultBranch, region, regionCode, appPrefix string
	domains, keyOperators                                                                                  []string
	labels                                                                                                 map[string]string
	approvingReviews                                                                                       int
	monthlyBudget, organizationsMonthlyBudget                                                              int64
	brought                                                                                                map[org.AppRole]*broughtFlags
	noBrowser                                                                                              bool
	// noCloud makes a root organization without a cloud; libraries and publicLibraries
	// are the private and the public libraries it starts with.
	noCloud                    bool
	libraries, publicLibraries []string
}

// broughtFlags name a GitHub App the organization has already: its App ID and the file
// holding its private key.
type broughtFlags struct {
	app, key string
}

// orgBootstrapLong is the help of bedrock org bootstrap: what it needs, what it makes,
// in order, and the root organization without a cloud.
const orgBootstrapLong = `bootstrap makes a root organization: the one thing made by hand, by this one command, run once
at a terminal with the break-glass account's credentials (gcloud auth application-default login).
From it every hosting organization is created by pull request (bedrock org create in the
repository it makes). It looks before each step and makes what is missing, so a run that
stopped finishes on the next run with the same directory. It writes placement.json into
the directory before it makes or grants anything, so a run that stopped after that is
finished by a run without the flags that name what the file records, as the same
break-glass account.

What it needs: the break-glass account holding Organization Administrator at the organization
node, the one role it is granted there by hand, and Billing Account Administrator on the
billing account (org preflight checks them first; README.md, "Bootstrapped by one command");
the GitHub organization, with the GitHub Bot Account an owner of it and Google's Cloud Build
GitHub App installed on it for all repositories; and the Bot Account's token, a classic
personal access token with the repo, read:user and read:org scopes, in GITHUB_TOKEN or typed
at the prompt (it goes into Secret Manager, where every Cloud Build connection authorizes with
it, and nowhere else).

What it makes, in order: the break-glass account's own Folder Creator and Project Creator at
the organization node, where it lacks one and the folder or the root project is still to make
(they stay); the organization's folder at the organization node (the break-glass account's
Folder Admin on it, its key for a recovery by hand); the root project under it,
<prefix>-root-gbl-core-<suffix>, linked to the billing account with its APIs enabled, and the
state bucket; the token's secret; the three GitHub Apps, infrastructure, deployer and release,
made in your browser from the manifests bedrock declares (a page this command serves: Create,
then Install for all repositories, for each) or brought (--infrastructure-app with
--infrastructure-key, and the others) and held to the same declaration, each key going from
GitHub into its secret, its version pinned; the Cloud Build installation found through the
infrastructure app; the repository <prefix>-root-infrastructure, private, with placement.json
and the rendered README as its first commit; then everything the apply keeps true, through
the same engine the apply trigger runs: the runner identities and the creating identity with
their roles, the secrets' aliases and policies, the creating identity's Folder Creator at the
organization node and Billing Account Administrator on the billing account, the zones of the
domains (--domain) with DNSSEC, the Cloud Build connection, the repository link and the two
triggers, the GitHub organization's immutable releases, on for every repository, the
repository's settings and ruleset with the infrastructure app as its bypass actor; last what
Google gave the account as the creator, Owner on the root project and Folder Editor on the
folder, off, and the check. It reads the organization's Essential Contacts too, after its
preflight when placement.json records the root project and at its end otherwise, and
prints a notice when there is none (README.md, "Bootstrapped by one command", step 2); the
notice stops nothing. No terraform: the root organization is bedrock's own bookkeeping, kept
true by API on every merge.

The discovery decides what the credentials show: whose they are (the break-glass account),
the one organization and the one open billing account they see, or --organization (its
numeric id or its domain) and --billing-account among several; --prefix,
--github-organization and --organizations-monthly-budget are asked for at the terminal when
not given. The directory is where the repository is rendered: a new or empty one, or the one
of a run that stopped, whose placement.json then names everything and no naming flag is
taken. A run in a directory whose placement.json names a break-glass account
(breakGlassAccount) first reads whose the credentials are, and stops with nothing made or
granted when they are another account's, naming both. The bedrock running pins itself in
the placement (a release, or a commit installed with go install), since the triggers' runs
fetch it.

With --no-cloud it makes a root organization without a cloud: one that holds libraries alone,
repositories that deploy nowhere, kept on GitHub by a workflow in its repository, with nothing
of Google's. It is run by an owner of the GitHub organization and needs no Google credentials
and no token. --prefix and --github-organization name it (asked for at the terminal when not
given), --library and --public-library the libraries it starts with; or the directory holds a
placement.json written by hand (kind root, prefix, githubOrganization, githubDefaultBranch,
sourceRepo and libraries, each with the checks its pull requests must pass), which then names
everything. In order: the GitHub Apps the placement calls for, made in your browser (the
infrastructure app always, the release app when a library is listed); the repository
<prefix>-root-infrastructure, private; everything the workflow's apply keeps true, through the
same engine (the organization's immutable releases, on for every repository, the repository's
settings and ruleset, its bedrock environment with the infrastructure app's key sealed into
it, each library with its settings and ruleset, the organization's ruleset on version tags,
the release app's credentials sealed where the libraries alone read them); then
placement.json, the README and the workflow as the first
commit, and the check. A key goes from GitHub's answer into its GitHub secret and is held by
no later run, since GitHub never gives a sealed key back: a run again acts with a key
generated anew on the infrastructure app's settings page (--infrastructure-app with
--infrastructure-key). A bedrock built from a checkout pins nothing here; the workflow waits
for the pin bedrock upgrade records.`

func newOrgBootstrap(d deps) *cobra.Command {
	f := &bootstrapFlags{brought: map[org.AppRole]*broughtFlags{}}
	cmd := &cobra.Command{
		Use:   bootstrapCommand + " <dir>",
		Short: "Make the root organization, the one thing made by hand, as the break-glass account",
		Long:  orgBootstrapLong,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return d.orgBootstrap(cmd, args[0], f)
		},
	}
	cmd.Flags().StringVar(&f.prefix, "prefix", "", "the prefix the organization's names start with (2 to 4 lowercase characters, a letter first); asked for at the terminal when left out")
	cmd.Flags().StringVar(&f.organization, "organization", "", "the Google Cloud organization, by numeric id or domain, when the credentials see several")
	cmd.Flags().StringVar(&f.billingAccount, "billing-account", "", "the billing account (XXXXXX-XXXXXX-XXXXXX) when the credentials see several")
	cmd.Flags().StringVar(&f.githubOrganization, "github-organization", "", "the GitHub organization's login; asked for at the terminal when left out")
	cmd.Flags().Int64Var(&f.organizationsMonthlyBudget, "organizations-monthly-budget", 0, "the spend budget on the organization's folder and each of its hosting organizations' folders, in whole units of the billing account's currency a month, with alerts at 50, 90 and 100 percent to the account's administrators and users; asked for at the terminal when left out")
	cmd.Flags().Int64Var(&f.monthlyBudget, "monthly-budget", 0, "the spend budget on the whole billing account, in whole units of its currency a month, with alerts at 50, 90 and 100 percent to its administrators and users; left out, the root organization keeps none (name it in one root organization per billing account)")
	cmd.Flags().StringVar(&f.defaultBranch, "default-branch", "master", "the default branch of the repository, and of every repository under the organization")
	cmd.Flags().StringVar(&f.region, "region", defaultRegion, "the region the root project's connection, triggers and state bucket are in")
	cmd.Flags().StringVar(&f.regionCode, "region-code", "", "the three-character code bedrock's names carry for the region (us-central1: uc1), when it is not the initials and the number")
	cmd.Flags().StringSliceVar(&f.domains, domainFlag, nil, "a domain delegated to the organization, whose zone it holds and hands names under onward (repeatable)")
	cmd.Flags().StringSliceVar(&f.keyOperators, "key-operator", nil, "a member (user:..., group:...) who may add a version of a GitHub App's key for its rotation (repeatable)")
	cmd.Flags().StringToStringVar(&f.labels, "label", nil, "a label on the folder, the project and the bucket, key=value (repeatable)")
	cmd.Flags().IntVar(&f.approvingReviews, "approving-reviews", 1, "the approving reviews a pull request needs before it merges, here and on every repository under the organization; 0 for none")
	cmd.Flags().StringVar(&f.appPrefix, "app-prefix", "", "the word the three GitHub Apps' names start with, when the organization's login would make a name longer than GitHub's 34 characters")
	cmd.Flags().BoolVar(&f.noBrowser, "no-browser", false, "print the GitHub Apps page's address instead of opening the browser")
	cmd.Flags().BoolVar(&f.noCloud, "no-cloud", false, "make a root organization without a cloud: libraries alone, kept on GitHub by its repository's workflow, with nothing of Google's")
	cmd.Flags().StringSliceVar(&f.libraries, "library", nil, "with --no-cloud: a private library the organization starts with, by its repository's name (repeatable)")
	cmd.Flags().StringSliceVar(&f.publicLibraries, "public-library", nil, "with --no-cloud: a public library the organization starts with, by its repository's name (repeatable)")
	for _, role := range org.AppRoles {
		b := &broughtFlags{}
		f.brought[role] = b
		cmd.Flags().StringVar(&b.app, string(role)+"-app", "", "the App ID of the "+role.Title()+" the organization has already, in place of one made here")
		cmd.Flags().StringVar(&b.key, string(role)+"-key", "", "the file holding the private key (PEM) of the "+role.Title()+" brought with --"+string(role)+"-app")
	}

	return cmd
}

// orgBootstrap is the bootstrap: the draft, the token, the brought apps, the run, and what
// comes next.
func (d deps) orgBootstrap(cmd *cobra.Command, dir string, f *bootstrapFlags) error {
	ctx, out := cmd.Context(), cmd.OutOrStdout()
	clients := d.rootOrg()
	if clients == nil {
		return errors.New("no root organization clients are wired")
	}
	draft := d.bootstrapDraft
	if f.noCloud {
		draft = d.noCloudDraft
	} else if len(f.libraries)+len(f.publicLibraries) > 0 {
		return errors.New("--library and --public-library go with --no-cloud; a root organization with a cloud lists its libraries in placement.json (libraries), by pull request")
	}
	p, err := draft(ctx, cmd, dir, f, out)
	if err != nil {
		return err
	}
	if p.HasCloud() == f.noCloud {
		return noCloudMismatch(p, dir, f.noCloud)
	}
	var token []byte
	if p.HasCloud() {
		// The Bot Account's token is what the Cloud Build connections authorize with; an
		// organization without a cloud has neither.
		if token, err = d.botToken(out); err != nil {
			return err
		}
	}
	brought, err := readBrought(f.brought)
	if err != nil {
		return err
	}
	req := &rootorg.BootstrapRequest{Placement: p, Dir: dir, Token: token, Brought: brought}
	if open := d.org.openURL; !f.noBrowser && open != nil {
		req.OpenURL = func(url string) error {
			return open(ctx, url)
		}
	}
	res, err := rootorg.Bootstrap(ctx, clients, req, out)
	if err != nil {
		return err
	}
	if !res.Placement.HasCloud() {
		fmt.Fprint(out, noCloudEpilogue(res.Placement, dir, res.Cloned))

		return nil
	}
	fmt.Fprint(out, bootstrapEpilogue(res.Placement, dir, res.Cloned))

	return nil
}

// noCloudMismatch refuses a placement in the directory of the other shape than the
// command asked for: the placement decides what is made, and --no-cloud says the person
// means it.
func noCloudMismatch(p *org.Placement, dir string, noCloud bool) error {
	path := filepath.Join(dir, orgPlacementFile)
	if noCloud {
		return errors.Newf("%s names the Google Cloud organization %s (organizationId), and --no-cloud makes a root organization that has none: run without --no-cloud, or start in an empty directory", path, p.OrganizationID)
	}

	return errors.Newf("%s names no Google Cloud organization (organizationId): a root organization without a cloud, which holds libraries alone and is kept on GitHub, is made with --no-cloud", path)
}

// noCloudFlags are the flags that name something of Google's, which a root organization
// without a cloud has none of.
func noCloudFlags(f *bootstrapFlags) []string {
	var named []string
	for flag, set := range map[string]bool{
		"organization": f.organization != "", "billing-account": f.billingAccount != "", "monthly-budget": f.monthlyBudget != 0, "organizations-monthly-budget": f.organizationsMonthlyBudget != 0, "region-code": f.regionCode != "",
		"region": f.region != defaultRegion, domainFlag: len(f.domains) > 0, "key-operator": len(f.keyOperators) > 0, "label": len(f.labels) > 0,
	} {
		if set {
			named = append(named, "--"+flag)
		}
	}
	sort.Strings(named)

	return named
}

// noCloudDraft is the placement the bootstrap of a root organization without a cloud
// starts from: the one in the directory, written by hand or left by a run that stopped,
// which names everything, or a new one from the flags and the prompts. No credentials are
// read: nothing of Google's is named.
func (d deps) noCloudDraft(ctx context.Context, cmd *cobra.Command, dir string, f *bootstrapFlags, out io.Writer) (*org.Placement, error) {
	if named := noCloudFlags(f); len(named) > 0 {
		return nil, errors.Newf("%s names something of Google's, and --no-cloud makes a root organization that has none", strings.Join(named, ", "))
	}
	path := filepath.Join(dir, orgPlacementFile)
	if _, err := os.Stat(path); err == nil {
		return resumedDraft(path, f, cmd.Flags().Changed, out)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Wrapf(err, "os.Stat(): %s", path)
	}
	ask := d.asker(cmd)
	prefix, err := named(f.prefix, "prefix", "The prefix the root organization's names start with (2 to 4 lowercase characters, a letter first):", ask)
	if err != nil {
		return nil, err
	}
	githubOrganization, err := named(f.githubOrganization, "github-organization", "The GitHub organization's login (you are an owner of it):", ask)
	if err != nil {
		return nil, err
	}
	p := &org.Placement{
		Kind: org.RootKind, Prefix: prefix, GithubOrganization: githubOrganization, GithubDefaultBranch: f.defaultBranch, GithubAppPrefix: f.appPrefix,
		SourceRepo: prefix + "-root-infrastructure", ApprovingReviews: approvingReviews(f),
	}
	for _, name := range f.libraries {
		p.Libraries = append(p.Libraries, org.Library{Repository: name})
	}
	for _, name := range f.publicLibraries {
		p.Libraries = append(p.Libraries, org.Library{Repository: name, Public: true})
	}
	pin := "no bedrock pinned"
	if d.running().heldToPin() {
		if p.BedrockVersion, p.BedrockSHA256, err = d.firstPin(ctx); err != nil {
			return nil, err
		}
		pin = "bedrock " + p.BedrockVersion
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "Drafted the %s root organization, without a cloud: GitHub organization %s, %d librar%s, %s.\n", p.Prefix, githubOrganization, len(p.Libraries), plural(len(p.Libraries), "y", "ies"), pin)
	if !p.Pinned() {
		fmt.Fprintf(out, "This bedrock is %s, which no placement can pin: the repository's workflow fetches the bedrock placement.json pins, and waits until bedrock upgrade in the repository records a release or an installed commit.\n", d.running().version)
	}

	return p, nil
}

// plural picks the ending for a count.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

// noCloudEpilogue says what follows the bootstrap of a root organization without a
// cloud, each where it happens.
func noCloudEpilogue(p *org.Placement, dir string, cloned bool) string {
	where := fmt.Sprintf("%s is a clone of %s/%s", dir, p.GithubOrganization, p.SourceRepo)
	if !cloned {
		where = fmt.Sprintf("clone %s/%s (git clone https://github.com/%s/%s.git), which holds what %s holds, at its first commit", p.GithubOrganization, p.SourceRepo, p.GithubOrganization, p.SourceRepo, dir)
	}
	pin := ""
	if !p.Pinned() {
		pin = `
  3. In a terminal, in that clone, once a bedrock release exists: bedrock upgrade, then the pull
     request. placement.json pins no bedrock yet, so the workflow's jobs stop at their first
     step until it does; that pull request's own plan runs the bedrock it pins.`
	}

	return fmt.Sprintf(`
Next, each where it happens:
  1. In a terminal: %s. Every change to the root
     organization goes from here by pull request (placement.json, then bedrock org render): the
     workflow's plan posts what the merge changes, and its apply makes it on the merge
     (README.md, "How the root organization is kept").
  2. On GitHub, in each library: its files go in by pull request like any change; the checks
     its entry in placement.json names are the ones its own workflows report (README.md,
     "Libraries").%s
The keys of the GitHub Apps are GitHub secrets now and nowhere else; README.md, "The GitHub
Apps and their keys", says how one is rotated.
`, where, pin)
}

// bootstrapDraft is the placement the bootstrap starts from: the one in the directory,
// from a run that stopped (which names everything, so no naming flag is taken), or a new
// one from the flags, the discovery of whose the credentials are and what they see, and
// the prompts for what neither gives. A run in a directory whose placement names a
// break-glass account goes on only with that account's credentials.
func (d deps) bootstrapDraft(ctx context.Context, cmd *cobra.Command, dir string, f *bootstrapFlags, out io.Writer) (*org.Placement, error) {
	path := filepath.Join(dir, orgPlacementFile)
	if _, err := os.Stat(path); err == nil {
		p, err := resumedDraft(path, f, cmd.Flags().Changed, out)
		if err != nil {
			return nil, err
		}
		if err := d.breakGlassCredentials(ctx, p, path); err != nil {
			return nil, err
		}

		return p, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Wrapf(err, "os.Stat(): %s", path)
	}
	version, sum, err := d.bootstrapPin(ctx)
	if err != nil {
		return nil, err
	}
	disc, err := d.rootOrg().Discovery(ctx)
	if err != nil {
		return nil, err
	}
	defer disc.Close()
	account, err := disc.Account(ctx)
	if err != nil {
		return nil, err
	}
	ask := d.asker(cmd)
	organization, err := chooseOrganization(ctx, disc, f.organization, ask)
	if err != nil {
		return nil, err
	}
	billing, err := chooseBillingAccount(ctx, disc, f.billingAccount, ask)
	if err != nil {
		return nil, err
	}
	prefix, err := named(f.prefix, "prefix", "The prefix the root organization's names start with (2 to 4 lowercase characters, a letter first):", ask)
	if err != nil {
		return nil, err
	}
	githubOrganization, err := named(f.githubOrganization, "github-organization", "The GitHub organization's login (the Bot Account is an owner of it):", ask)
	if err != nil {
		return nil, err
	}
	budget, err := monthlyBudget(f.monthlyBudget)
	if err != nil {
		return nil, err
	}
	organizationsBudget, err := organizationsMonthlyBudget(f.organizationsMonthlyBudget, ask)
	if err != nil {
		return nil, err
	}
	code := f.regionCode
	if code == "" {
		if code, err = org.RegionCode(f.region); err != nil {
			return nil, err
		}
	}
	p := &org.Placement{
		Kind: org.RootKind, Prefix: prefix, OrganizationDomain: organization.Domain, OrganizationID: organization.ID, DirectoryCustomerID: organization.DirectoryCustomerID,
		BillingAccount: billing, BreakGlassAccount: account, GithubOrganization: githubOrganization, GithubDefaultBranch: f.defaultBranch, GithubAppPrefix: f.appPrefix,
		SourceRepo: prefix + "-root-infrastructure", Regions: []org.Region{{Name: f.region, Code: code}}, KeyOperators: f.keyOperators, Labels: f.labels,
		BedrockVersion: version, BedrockSHA256: sum, MonthlyBudget: budget, OrganizationsMonthlyBudget: organizationsBudget,
		ApprovingReviews: approvingReviews(f), Domains: draftDomains(f.domains),
	}
	if err := p.ValidateDraft(); err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "Drafted the %s root organization: Google Cloud organization %s (%s), billing account %s, GitHub organization %s, region %s (%s), bedrock %s, as %s.\n",
		p.Prefix, organization.Domain, organization.ID, billing, githubOrganization, f.region, code, version, account)

	return p, nil
}

// approvingReviews is the number of approving reviews a draft names: none at the default
// of one, which the placement leaves unsaid.
func approvingReviews(f *bootstrapFlags) *int {
	if f.approvingReviews == 1 {
		return nil
	}
	reviews := f.approvingReviews

	return &reviews
}

// draftDomains are the domains a draft lists, each with nothing recorded yet; none when
// no --domain is given.
func draftDomains(domains []string) map[string]org.Domain {
	if len(domains) == 0 {
		return nil
	}
	listed := make(map[string]org.Domain, len(domains))
	for _, domain := range domains {
		listed[domain] = org.Domain{}
	}

	return listed
}

// breakGlassCredentials holds a run in a directory that holds a placement to the
// break-glass account the placement names: the bootstrap runs as that account alone, so
// another account's credentials are refused before the token is read and before anything
// is made or granted. A placement without a cloud, or one that names no account, has no
// credentials read here.
func (d deps) breakGlassCredentials(ctx context.Context, p *org.Placement, path string) error {
	if !p.HasCloud() || p.BreakGlassAccount == "" {
		return nil
	}
	disc, err := d.rootOrg().Discovery(ctx)
	if err != nil {
		return err
	}
	defer disc.Close()
	account, err := disc.Account(ctx)
	if err != nil {
		return err
	}
	if account != p.BreakGlassAccount {
		return errors.Newf("these credentials are %s's, but %s names %s as the break-glass account (breakGlassAccount), and the bootstrap runs as that account alone. This run made and granted nothing: sign in as %s (gcloud auth application-default login) and run bedrock org bootstrap again in the same directory", account, path, p.BreakGlassAccount, p.BreakGlassAccount)
	}

	return nil
}

// resumedDraft is the placement the directory already holds, written by a run that
// stopped or by hand: it names everything, and a flag that names something is refused,
// since the record decides. --region, --monthly-budget, --organizations-monthly-budget,
// --default-branch and --approving-reviews count when they were given, whatever the
// value, so one given at its default is refused too.
func resumedDraft(path string, f *bootstrapFlags, given func(name string) bool, out io.Writer) (*org.Placement, error) {
	p, err := org.ReadPlacementUnchecked(path)
	if err != nil {
		return nil, err
	}
	if !p.IsRoot() {
		return nil, errors.Newf("%s is a hosting organization's placement (kind): a hosting organization is created by its root organization (bedrock org create there); bedrock org bootstrap makes a root organization, in a new or empty directory or one of its own earlier run", path)
	}
	var named []string
	for flag, set := range map[string]bool{
		"prefix": f.prefix != "", "organization": f.organization != "", "billing-account": f.billingAccount != "", "github-organization": f.githubOrganization != "",
		domainFlag: len(f.domains) > 0, "key-operator": len(f.keyOperators) > 0, "label": len(f.labels) > 0, "app-prefix": f.appPrefix != "", "region-code": f.regionCode != "",
		"library": len(f.libraries) > 0, "public-library": len(f.publicLibraries) > 0,
		"region": given("region"), "monthly-budget": given("monthly-budget"), "organizations-monthly-budget": given("organizations-monthly-budget"), "default-branch": given("default-branch"), "approving-reviews": given("approving-reviews"),
	} {
		if set {
			named = append(named, "--"+flag)
		}
	}
	sort.Strings(named)
	if len(named) > 0 {
		return nil, errors.Newf("%s already records the %s root organization, and names everything: run again without %s, or start in an empty directory; to change what it records, edit the file", path, p.Prefix, strings.Join(named, ", "))
	}
	fmt.Fprintf(out, "%s records the %s root organization: the bootstrap makes what it names, and finishes what an earlier run left.\n", path, p.Prefix)

	return p, nil
}

// bootstrapPin is the bedrock running, as the placement pins it: a release with its
// checksum, or an installed commit; a build from a checkout pins nothing, and the triggers'
// runs need a pin, so it is refused.
func (d deps) bootstrapPin(ctx context.Context) (version, sum string, err error) {
	running := d.running()
	if !running.heldToPin() {
		return "", "", errors.Newf("this bedrock is %s, which no placement can pin, and the root organization's triggers fetch the bedrock placement.json pins: run bedrock org bootstrap with a released bedrock (a binary from its GitHub Release) or one installed at a pushed commit (go install %s@<commit>)", running.version, release.Module)
	}

	return d.firstPin(ctx)
}

// chooseOrganization is the Google Cloud organization: the one the credentials see, or
// the one --organization names among several (by id or domain), or the one chosen at the
// terminal.
func chooseOrganization(ctx context.Context, disc rootorg.Discovery, flag string, ask *prompt.Prompter) (rootorg.Organization, error) {
	organizations, err := disc.Organizations(ctx)
	if err != nil {
		return rootorg.Organization{}, err
	}
	if len(organizations) == 0 {
		return rootorg.Organization{}, errors.New("these credentials see no Google Cloud organization: sign in as the break-glass account (gcloud auth application-default login), which holds Organization Administrator at the organization node")
	}
	choices := make([]prompt.Choice, 0, len(organizations))
	for _, o := range organizations {
		if flag != "" && (o.ID == flag || o.Domain == flag) {
			return o, nil
		}
		choices = append(choices, prompt.Choice{Value: o.ID, Note: o.Domain})
	}
	if flag != "" {
		return rootorg.Organization{}, errors.Newf("--organization %s is none these credentials see: %s", flag, choiceList(choices))
	}
	if len(organizations) == 1 {
		return organizations[0], nil
	}
	if ask == nil {
		return rootorg.Organization{}, errors.Newf("these credentials see %d Google Cloud organizations and no terminal is here to choose on: pass --organization, one of %s", len(organizations), choiceList(choices))
	}
	id, err := ask.Choose("The Google Cloud organization:", choices)
	if err != nil {
		return rootorg.Organization{}, err
	}
	for _, o := range organizations {
		if o.ID == id {
			return o, nil
		}
	}

	return rootorg.Organization{}, errors.Newf("no organization %s", id)
}

// chooseBillingAccount is the billing account: the one open account the credentials see,
// or the one --billing-account names, or the one chosen at the terminal.
func chooseBillingAccount(ctx context.Context, disc rootorg.Discovery, flag string, ask *prompt.Prompter) (string, error) {
	accounts, err := disc.BillingAccounts(ctx)
	if err != nil {
		return "", err
	}
	var choices []prompt.Choice
	for _, a := range accounts {
		if flag != "" && a.ID == flag {
			return a.ID, nil
		}
		if a.Open {
			choices = append(choices, prompt.Choice{Value: a.ID, Note: a.DisplayName})
		}
	}
	switch {
	case flag != "":
		return "", errors.Newf("--billing-account %s is none these credentials see: %s. A billing account of another organization is seen once the break-glass account holds Billing Account Administrator on it", flag, choiceList(choices))
	case len(choices) == 0:
		return "", errors.New("these credentials see no open billing account: the break-glass account holds Billing Account Administrator on the one the organization's projects link to, granted by a billing administrator of the organization that owns it")
	case len(choices) == 1:
		return choices[0].Value, nil
	case ask == nil:
		return "", errors.Newf("these credentials see %d open billing accounts and no terminal is here to choose on: pass --billing-account, one of %s", len(choices), choiceList(choices))
	}

	return ask.Choose("The billing account the organization's projects link to:", choices)
}

// monthlyBudget is the spend budget on the whole billing account: the flag, a positive
// whole number; left out (0), the root organization names none, and none is made.
func monthlyBudget(flag int64) (int64, error) {
	if flag < 0 {
		return 0, errors.Newf("--monthly-budget %d is not a positive whole number", flag)
	}

	return flag, nil
}

// organizationsMonthlyBudget is the spend budget on the organization's folder and each of
// its hosting organizations' folders: the flag, or the answer at the terminal, a positive
// whole number.
func organizationsMonthlyBudget(flag int64, ask *prompt.Prompter) (int64, error) {
	if flag > 0 {
		return flag, nil
	}
	if flag < 0 {
		return 0, errors.Newf("--organizations-monthly-budget %d is not a positive whole number", flag)
	}
	answer, err := named("", "organizations-monthly-budget", "The spend budget on the organization's folder and each of its hosting organizations' folders, in whole units of the billing account's currency a month (alerts at 50, 90 and 100 percent of it go to the account's administrators and users):", ask)
	if err != nil {
		return 0, err
	}
	budget, err := strconv.ParseInt(strings.TrimSpace(answer), 10, 64)
	if err != nil || budget <= 0 {
		return 0, errors.Newf("%q is not a positive whole number for --organizations-monthly-budget", answer)
	}

	return budget, nil
}

// named is a value the flag gives, else the one typed at the terminal, else refused.
func named(flag, name, question string, ask *prompt.Prompter) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if ask == nil {
		return "", errors.Newf("no --%s given and no terminal to ask on", name)
	}
	value, err := ask.Line(question)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(value) == "" {
		return "", errors.Newf("nothing was typed for --%s", name)
	}

	return strings.TrimSpace(value), nil
}

// botToken is the Bot Account's token: GITHUB_TOKEN, or typed without echo at the
// terminal.
func (d deps) botToken(out io.Writer) ([]byte, error) {
	if token := os.Getenv(github.TokenEnv); token != "" {
		return []byte(token), nil
	}
	if !d.interactive() || d.readSecret == nil {
		return nil, errors.Newf("no token of the GitHub Bot Account: set %s to a classic personal access token of the Bot Account (an owner of the GitHub organization; scopes repo, read:user and read:org), or run at a terminal, which asks for it", github.TokenEnv)
	}
	token, err := d.readSecret(out, "The GitHub Bot Account's token (a classic personal access token; it goes into Secret Manager and nowhere else): ")
	if err != nil {
		return nil, err
	}
	token = []byte(strings.TrimSpace(string(token)))
	if len(token) == 0 {
		return nil, errors.New("no token was typed")
	}

	return token, nil
}

// readBrought reads the apps brought: each flag pair's id and key file.
func readBrought(flags map[org.AppRole]*broughtFlags) (map[org.AppRole]rootorg.BroughtApp, error) {
	brought := map[org.AppRole]rootorg.BroughtApp{}
	for _, role := range org.AppRoles {
		f := flags[role]
		if f == nil || (f.app == "" && f.key == "") {
			continue
		}
		if f.app == "" || f.key == "" {
			return nil, errors.Newf("--%s-app and --%s-key go together: the App ID of %s and the file holding its private key", role, role, role.Title())
		}
		key, err := os.ReadFile(f.key)
		if err != nil {
			return nil, errors.Wrapf(err, "os.ReadFile(): %s's key", role.Title())
		}
		brought[role] = rootorg.BroughtApp{ID: f.app, Key: key}
	}

	return brought, nil
}

// bootstrapEpilogue says what follows the bootstrap, each where it happens; cloned says
// whether the directory is a clone of the repository (at the pushed commit, or on whatever
// branch a run again found it), else the clone is the first step.
func bootstrapEpilogue(p *org.Placement, dir string, cloned bool) string {
	where := fmt.Sprintf("%s is a clone of %s/%s", dir, p.GithubOrganization, p.SourceRepo)
	if !cloned {
		where = fmt.Sprintf("clone %s/%s (git clone https://github.com/%s/%s.git), which holds what %s holds, at its first commit", p.GithubOrganization, p.SourceRepo, p.GithubOrganization, p.SourceRepo, dir)
	}

	return fmt.Sprintf(`
Next, each where it happens:
  1. In a terminal: %s. Every change to the root
     organization goes from here by pull request (placement.json, then bedrock org render): the
     plan trigger posts what the merge changes, and the apply trigger makes it on the merge
     (README.md, "How the root organization is kept").
  2. At each domain's registrar: point the delegation at its zone's name servers, which
     bedrock domain check prints here for each domain in placement.json (domains), and says
     when the world sees them.
  3. In the Billing console, as the break-glass account, once for the billing account: point
     its billing export (standard usage cost, detailed usage cost and pricing) at the dataset
     %s in the root project %s (README.md, "Spend budgets and the billing export"); bedrock
     org check reports a finding until the tables land.
  4. In a terminal, here: bedrock org create <prefix> for the first hosting organization, then
     the pull request; the merge creates it as the creating identity (README.md, "Creating a
     hosting organization").
The break-glass account keeps Folder Admin on the folder %s, its key for a recovery by hand,
and on the root project BigQuery Admin, for the export, and Service Usage Consumer, for the
quota its checks at a terminal bill to the project. At the organization node it holds
Organization Administrator, granted by hand; the Folder Creator and Project Creator a
bootstrap grants it there, to make the folder and the root project, stay until a person takes
them off. On the billing account it holds Billing Account Administrator, granted by hand.
Nothing of bedrock's takes any of these off (README.md, "Several organizations"). Nothing else
is done by hand, apart from the organization's Essential Contact where a notice above says it
has none (README.md, "Bootstrapped by one command", step 2).
`, where, org.ExportDataset, p.RootProject(), p.Prefix)
}
