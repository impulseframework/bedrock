// billing.go is what the root organization keeps on the billing account and for its
// reporting: the spend budgets, its own on the whole account, where its placement names
// one, and its one budget on its own folder and each of its hosting organizations'
// folders, which the apply keeps at the end of every run and a creation's hook at the
// moment the new organization's folder stands; and the dataset in the root project the
// billing export lands in, whose tables say whether the export was pointed at it and
// still lands.

package root

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-playground/errors/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/impulseframework/bedrock/internal/org"
)

// The two sections, as the report names them.
const (
	sectionBudgets       = "budgets"
	sectionBillingExport = "billing export"
)

// exportStale is how long a usage cost table may go unwritten before the export is
// reported stopped: Cloud Billing writes the tables several times a day, and an account
// with projects is charged every day.
const exportStale = 3 * 24 * time.Hour

// ExportTables are the tables the three exports make in the dataset for the billing
// account, in the order of exportNames: the standard usage cost export's, the detailed
// usage cost export's and the pricing export's. The usage tables are written daily; the
// pricing table when prices change, so its age says nothing.
func ExportTables(billingAccount string) []string {
	id := strings.ReplaceAll(billingAccount, "-", "_")

	return []string{"gcp_billing_export_v1_" + id, "gcp_billing_export_resource_v1_" + id, "cloud_pricing_export"}
}

// exportNames name the three exports as the Billing console does, in ExportTables' order;
// usageTables is how many of them are usage cost exports, whose tables are written daily.
var exportNames = []string{"standard usage cost export", "detailed usage cost export", "pricing export"}

const usageTables = 2

// budgetsSection makes the spend budgets the billing account lacks and brings one that
// differs to what the placement names: the root organization's own on the whole account,
// where its placement names one, and its one budget on its own folder and each of its
// hosting organizations' folders (keepOrganizationsBudget), which a creation's hook keeps
// too, at the moment the new organization's folder stands. A budget is told by its display
// name; its amount, its folders and its thresholds are compared. A run refused the read
// of the account's budgets (a plan trigger's, whose runner holds nothing on the billing
// account) notes it and goes on.
func (e *engine) budgetsSection(ctx context.Context) error {
	got, err := e.budgets.Budgets(ctx, e.p.BillingAccount)
	if err != nil {
		if e.req.Bootstrap || status.Code(errors.Cause(err)) != codes.PermissionDenied {
			return err
		}
		e.note("the spend budgets on billing account " + e.p.BillingAccount + " were not compared: this run holds no read of the billing account, as the triggers' runners hold their roles under the organization's folder alone; the apply keeps them as the creating identity, and so does bedrock org check run by a Billing Account Administrator")

		return nil
	}
	if total, ok := e.d.TotalBudget(); ok {
		if err := e.keepBudget(ctx, got, total); err != nil {
			return err
		}
	}

	return e.keepOrganizationsBudget(ctx, got)
}

// organizationsFolders are the folders of the organizations' budget this run knows: the
// root organization's own when found, then, in the placement's order, each hosting
// organization's that has one (organizationFolder). all says whether the run knows every
// folder: false when the root organization's own was not found or an entry has none (a
// hand-off whose pull request waits, or, inside a creation's hook, an entry not reached
// yet).
func (e *engine) organizationsFolders(ctx context.Context) (folders []string, all bool, err error) {
	own, err := e.folder(ctx)
	if err != nil {
		return nil, false, err
	}
	all = own != ""
	if own != "" {
		folders = append(folders, own)
	}
	for _, record := range e.p.HostingOrganizations {
		folder := e.organizationFolder(record)
		if folder == "" {
			all = false

			continue
		}
		folders = append(folders, folder)
	}

	return folders, all, nil
}

// keepOrganizationsBudget makes the root organization's budget on its own folder and its
// hosting organizations' folders, or brings it to them, from the account's budgets as
// read. A run that knows no folder makes and compares nothing, since a budget on no
// folder would count the whole account under this name. A run that does not know every
// folder leaves each folder the standing budget counts beyond the known ones in place,
// and still holds the amount, the thresholds and the known folders.
func (e *engine) keepOrganizationsBudget(ctx context.Context, got []org.Budget) error {
	folders, all, err := e.organizationsFolders(ctx)
	if err != nil {
		return err
	}
	name := org.OrganizationsBudgetName(e.p.Prefix)
	if len(folders) == 0 {
		e.note(fmt.Sprintf("the spend budget %q on billing account %s was not compared: this run knows no folder of the organization's, and a budget on no folder would count the whole account", name, e.p.BillingAccount))

		return nil
	}
	want := e.d.OrganizationsBudget(folders)
	if i := slices.IndexFunc(got, func(b org.Budget) bool { return b.DisplayName == name }); !all && i >= 0 {
		for _, ancestor := range got[i].Ancestors {
			if !slices.Contains(want.Ancestors, ancestor) {
				want.Ancestors = append(want.Ancestors, ancestor)
			}
		}
	}

	return e.keepBudget(ctx, got, want)
}

// keepBudget makes the budget when the account's budgets as read lack one of its name,
// and brings the one that stands to it when it differs.
func (e *engine) keepBudget(ctx context.Context, got []org.Budget, w org.Budget) error {
	i := slices.IndexFunc(got, func(b org.Budget) bool { return b.DisplayName == w.DisplayName })
	switch {
	case i < 0:
		return e.change(ctx, sectionBudgets, fmt.Sprintf("makes the spend budget %q on billing account %s: %d a month in the account's currency %s, with alerts at 50, 90 and 100 percent of it to the account's administrators and users", w.DisplayName, e.p.BillingAccount, w.Units, counting(w)), func(ctx context.Context) error {
			b := w

			return e.budgets.CreateBudget(ctx, e.p.BillingAccount, &b)
		})
	case !got[i].Same(w):
		w.Name = got[i].Name

		return e.change(ctx, sectionBudgets, fmt.Sprintf("brings the spend budget %q on billing account %s to %d a month %s, with alerts at 50, 90 and 100 percent", w.DisplayName, e.p.BillingAccount, w.Units, counting(w)), func(ctx context.Context) error {
			b := w

			return e.budgets.UpdateBudget(ctx, &b)
		})
	}

	return nil
}

// counting says what a budget counts: every project of the account, or its folders.
func counting(b org.Budget) string {
	if len(b.Ancestors) == 0 {
		return "on every project of the account"
	}
	folders := make([]string, 0, len(b.Ancestors))
	for _, a := range b.Ancestors {
		folders = append(folders, strings.TrimPrefix(a, "folders/"))
	}

	if len(folders) == 1 {
		return "on folder " + folders[0]
	}

	return "on folders " + strings.Join(folders, ", ")
}

// billingExport makes the dataset the billing export lands in when the root project
// lacks it, and otherwise looks for the three exports' tables: one missing, or a usage
// table unwritten for exportStale, is a finding, since the export is pointed at the
// dataset by hand, once per billing account, and nothing else would say it was not, or
// was turned off. A dataset made this run has nothing to look for yet.
func (e *engine) billingExport(ctx context.Context) error {
	project := e.d.Project()
	_, exists, err := e.datasets.Dataset(ctx, project, org.ExportDataset)
	if err != nil {
		return err
	}
	if !exists {
		return e.change(ctx, sectionBillingExport, fmt.Sprintf("makes the dataset %s in %s (%s), where the billing export lands", org.ExportDataset, project, e.p.ExportLocation()), func(ctx context.Context) error {
			return e.datasets.CreateDataset(ctx, project, org.ExportDataset, e.p.ExportLocation(), e.d.Labels())
		})
	}
	tables, err := e.datasets.Tables(ctx, project, org.ExportDataset)
	if err != nil {
		return err
	}
	where := project + "." + org.ExportDataset
	now := e.now()
	for i, want := range ExportTables(e.p.BillingAccount) {
		j := slices.IndexFunc(tables, func(t TableInfo) bool { return t.ID == want })
		switch {
		case j < 0:
			e.finding(fmt.Sprintf("the billing export has not landed in %s: the table %s is not there; in the Billing console, a person points the %s of billing account %s at the dataset, once (README.md, \"Spend budgets and the billing export\"), and the table appears within hours, the pricing export's within two days", where, want, exportNames[i], e.p.BillingAccount))
		case i < usageTables && now.Sub(tables[j].LastModified) > exportStale:
			e.finding(fmt.Sprintf("the billing export to %s stopped: the table %s was last written %d days ago; in the Billing console, the %s of billing account %s should still point at the dataset (README.md, \"Spend budgets and the billing export\")", where, want, int(now.Sub(tables[j].LastModified).Hours()/24), exportNames[i], e.p.BillingAccount))
		}
	}

	return nil
}

// now is the run's clock: the clients' when a test sets one.
func (e *engine) now() time.Time {
	if e.clients.Now != nil {
		return e.clients.Now()
	}

	return time.Now()
}
