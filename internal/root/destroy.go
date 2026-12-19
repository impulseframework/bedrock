// destroy.go is bedrock org destroy for a root organization: a person deletes the root
// project, and with it the secrets, the zones, the connection, the triggers, the
// identities and the state bucket, takes the creating identity's grants off the
// organization node and the billing account, and deletes the folder. The repository
// stays on GitHub, with its code and pull requests, and the apps stay with their
// installations: a bootstrap again brings them as brought apps, with their keys, or
// makes new ones.

package root

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/bedrock/internal/budgets"
	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/org"
)

// DestroyRequest is one destroy: the placement (the folder is found by its name), and
// the GitHub token the repository's ruleset is brought to the destroyed state with (the
// person's, since the Bot Account's goes with the project); nil leaves the ruleset alone.
type DestroyRequest struct {
	Placement   *org.Placement
	GithubToken func(context.Context) (string, error)
}

// CanDestroy is why the root organization cannot be destroyed yet, or nil: a hosting
// organization recorded as created (hostingOrganizations with a folder) is destroyed
// first, in its own repository, and its entry taken out.
func CanDestroy(p *org.Placement) error {
	if !p.IsRoot() {
		return errors.Newf("the %s organization is a hosting organization: bedrock org destroy destroys it through its layers", p.Prefix)
	}
	var created []string
	for _, h := range p.CreatedHostingOrganizations() {
		created = append(created, h.Prefix)
	}
	if len(created) > 0 {
		return errors.Newf("placement.json records %s as created hosting organizations (hostingOrganizations with a folder): destroy each in its own repository first (bedrock org destroy there), then take its entry out and destroy the root organization", strings.Join(created, ", "))
	}

	return nil
}

// Destroy deletes the root organization.
func Destroy(ctx context.Context, clients *Clients, req *DestroyRequest, out io.Writer) error {
	p := req.Placement
	if err := CanDestroy(p); err != nil {
		return err
	}
	if !p.HasCloud() {
		return destroyWithoutCloud(ctx, clients, req, out)
	}
	google, err := clients.Google(ctx, "") // the project goes mid-run, so no quota project
	if err != nil {
		return err
	}
	defer google.Close()
	iam, err := clients.IAM(ctx)
	if err != nil {
		return err
	}
	defer iam.Close()
	d := NewDesired(p)
	for _, g := range d.OrganizationGrants() {
		if err := iam.RevokeOrganization(ctx, p.OrganizationID, g.Member, []string{g.Role}); err != nil {
			return err
		}
	}
	for _, g := range d.BillingGrants() {
		if err := iam.RevokeBilling(ctx, p.BillingAccount, g.Member, []string{g.Role}); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "Took the creating identity's and the runners' grants off the organization node, and the creating identity's off billing account %s.\n", p.BillingAccount)
	project := p.Projects[org.RootProjectKey]
	exists := false
	if project != "" {
		if exists, err = google.ProjectExists(ctx, project); err != nil {
			return err
		}
	}
	if err := deleteBudget(ctx, clients, p, project, exists, out); err != nil {
		return err
	}
	if project != "" {
		if exists {
			if err := DeleteZones(ctx, clients, project, out); err != nil {
				return err
			}
			if err := iam.DeleteProject(ctx, project); err != nil {
				return err
			}
			fmt.Fprintf(out, "Deleted the project %s, with the secrets, the connection, the triggers, the identities and the state bucket: Google holds it for 30 days, and its id never returns.\n", project)
		} else {
			fmt.Fprintf(out, "The project %s is gone already.\n", project)
		}
	}
	folder, err := google.FindFolder(ctx, "organizations/"+p.OrganizationID, p.Prefix)
	if err != nil {
		return err
	}
	if folder != "" {
		if err := iam.DeleteFolder(ctx, folder); err != nil {
			return errors.Wrapf(err, "the folder %s refuses to go while a project under it is being deleted; run bedrock org destroy again in a little while", folder)
		}
		fmt.Fprintf(out, "Deleted the folder %s (%s).\n", p.Prefix, folder)
	}

	return dropPlanCheck(ctx, clients, req, out)
}

// deleteBudget takes the root organization's spend budgets off the billing account, each
// told by its name: the one on the organizations' folders (Desired.OrganizationsBudget),
// then the one on the whole account (Desired.TotalBudget) where one stands. It acts as
// the break-glass account running the destroy, a Billing Account Administrator. The
// Budgets API bills a person's calls to a quota project, the root project while it
// stands; a run again after the project is gone asks with none, and a refusal then
// leaves the budget to the Billing console, named.
func deleteBudget(ctx context.Context, clients *Clients, p *org.Placement, project string, exists bool, out io.Writer) error {
	if clients.Budgets == nil {
		return errors.New("no Budgets client is wired: the destroy takes the spend budget off the billing account")
	}
	quota := ""
	if exists {
		quota = project
	}
	client, err := clients.Budgets(ctx, quota)
	if err != nil {
		return err
	}
	defer client.Close()
	for _, name := range []string{org.OrganizationsBudgetName(p.Prefix), org.TotalBudgetName(p.Prefix)} {
		deleted, err := budgets.DeleteNamed(ctx, client, p.BillingAccount, name)
		switch {
		case err != nil && !exists:
			fmt.Fprintf(out, "The spend budgets of billing account %s could not be read with the root project gone (%v): if the budget %q still stands, it is deleted in the Billing console.\n", p.BillingAccount, errors.Cause(err), name)
		case err != nil:
			return err
		case deleted:
			fmt.Fprintf(out, "Deleted the spend budget %q off billing account %s.\n", name, p.BillingAccount)
		default:
			fmt.Fprintf(out, "No spend budget %q stands on billing account %s: nothing to delete.\n", name, p.BillingAccount)
		}
	}

	return nil
}

// DeleteZones deletes the project's zones ahead of the project, each zone's record sets
// but its apex NS and SOA first: a zone deleted with its project keeps its name servers
// until the project purges, thirty days later, and Cloud DNS gives a name and its
// subdomains five name-server sets in all across every project, so an organization made
// again within the month would be refused its zone. A zone whose record sets went and
// whose own deletion then fails is said so in the error, since the names under it have
// stopped answering by then; a run again finds the zone without them and goes on from
// its deletion. The root organization's destroy runs it on the root project, and a
// hosting organization's on its network project (internal/cli).
func DeleteZones(ctx context.Context, clients *Clients, project string, out io.Writer) error {
	dns, err := clients.DNS(ctx)
	if err != nil {
		return err
	}
	defer dns.Close()
	zones, err := dns.Zones(ctx, project)
	if err != nil {
		return err
	}
	for _, z := range zones {
		records, err := dns.RecordSets(ctx, project, z.Name)
		if err != nil {
			return err
		}
		var deletions []RecordSet
		for _, r := range records {
			if r.Name == z.DNSName && (r.Type == recordTypeNS || r.Type == recordTypeSOA) {
				continue
			}
			deletions = append(deletions, r)
		}
		if len(deletions) > 0 {
			if err := dns.ChangeRecordSets(ctx, project, z.Name, nil, deletions); err != nil {
				return err
			}
		}
		domain := strings.TrimSuffix(z.DNSName, ".")
		if err := dns.DeleteZone(ctx, project, z.Name); err != nil {
			if len(deletions) == 0 {
				return err
			}

			return errors.Wrapf(err, "the %d record set(s) of zone %s (%s) are deleted and the zone is not, so the names under %s have stopped answering while the zone still holds its name servers; the destroy run again goes on from the zone's deletion", len(deletions), z.Name, domain, domain)
		}
		fmt.Fprintf(out, "Deleted the zone %s (%s) ahead of the project: its name servers are free for a zone of the name at once, where a zone deleted with its project holds them until the project purges, thirty days later.\n", z.Name, domain)
	}

	return nil
}

// dropPlanCheck takes the plan's check out of the repository's default-branch ruleset,
// since what reported it is gone (the plan trigger with the project; the workflow's plan
// with the infrastructure app's key): the journal line's pull request then merges on the
// review alone, until a bootstrap again requires the check. It looks before it changes,
// so a destroy run again finds nothing to do.
func dropPlanCheck(ctx context.Context, clients *Clients, req *DestroyRequest, out io.Writer) error {
	if req.GithubToken == nil || clients.GitHub == nil {
		return nil
	}
	p := req.Placement
	owner, repo := p.GithubOrganization, p.SourceRepo
	plan, gone := "the plan trigger's check", "the trigger is gone with the project"
	if !p.HasCloud() {
		plan, gone = "the workflow's plan ("+org.PlanJobName+")", "the workflow has no key to run it with"
	}
	token, err := req.GithubToken(ctx)
	if err != nil {
		return errors.Wrapf(err, "the ruleset of %s/%s still requires %s, and %s; taking it out needs a GitHub token (GITHUB_TOKEN, or gh's)", owner, repo, plan, gone)
	}
	gh := clients.GitHub(token)
	listed, err := gh.Rulesets(ctx, owner, repo)
	if err != nil {
		return errors.Wrapf(err, "listing the rulesets of %s/%s", owner, repo)
	}
	i := slices.IndexFunc(listed, func(rs github.Ruleset) bool { return rs.Name == rulesetName })
	if i < 0 {
		fmt.Fprintf(out, "The repository %s/%s has no ruleset %q: no check to take out.\n", owner, repo, rulesetName)

		return nil
	}
	rs, err := gh.Ruleset(ctx, owner, repo, listed[i].ID)
	if err != nil {
		return errors.Wrapf(err, "reading the ruleset %s of %s/%s", rulesetName, owner, repo)
	}
	j := slices.IndexFunc(rs.Rules, func(r github.Rule) bool { return r.Type == ruleRequiredChecks })
	if j < 0 {
		fmt.Fprintf(out, "The ruleset %q of %s/%s requires no check already: the journal line's pull request merges on the review alone.\n", rulesetName, owner, repo)

		return nil
	}
	rs.Rules = slices.Delete(rs.Rules, j, j+1)
	if err := gh.UpdateRuleset(ctx, owner, repo, rs.ID, rs); err != nil {
		return errors.Wrapf(err, "taking %s out of the ruleset %s of %s/%s", plan, rulesetName, owner, repo)
	}
	fmt.Fprintf(out, "Took %s out of the ruleset %q of %s/%s: %s, and the journal line's pull request merges on the review alone until a bootstrap again requires the check.\n", plan, rulesetName, owner, repo, gone)

	return nil
}
