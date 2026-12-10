package roottest_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/impulseframework/bedrock/internal/root"
	"github.com/impulseframework/bedrock/internal/root/roottest"
)

// TestDeleteZoneRefusesAZoneThatHoldsRecords: the stand-in deletes a zone only once its
// apex NS and SOA are all it holds, as Cloud DNS does, so a destroy that passes on it
// deleted the zone's record sets first.
func TestDeleteZoneRefusesAZoneThatHoldsRecords(t *testing.T) {
	t.Parallel()

	const (
		project = "imp-net-gbl-core-9c0d"
		zone    = "imp-net-gbl-dns-apps"
		apex    = "apps.imp.example."
	)
	ctx := context.Background()
	fake := roottest.New()
	if err := fake.CreateZone(ctx, project, root.Zone{Name: zone, DNSName: apex}); err != nil {
		t.Fatal(err)
	}
	// One record set under the apex and one at it, neither the zone's own NS or SOA.
	under := root.RecordSet{Name: "quill." + apex, Type: "A", TTL: 300, Data: []string{"203.0.113.10"}}
	atApex := root.RecordSet{Name: apex, Type: "TXT", TTL: 300, Data: []string{`"v=spf1 -all"`}}
	if err := fake.ChangeRecordSets(ctx, project, zone, []root.RecordSet{under, atApex}, nil); err != nil {
		t.Fatal(err)
	}
	for _, left := range []root.RecordSet{under, atApex} {
		err := fake.DeleteZone(ctx, project, zone)
		if err == nil || !strings.Contains(err.Error(), "cannot be deleted because it is not empty") {
			t.Fatalf("DeleteZone() with %s %s still in the zone = %v, want Cloud DNS's refusal of a zone that is not empty", left.Type, left.Name, err)
		}
		if _, stands := fake.ZoneMap[project][zone]; !stands || len(fake.Deletions) != 0 {
			t.Fatalf("the refused zone is gone, or a deletion is recorded: %v, %v", fake.ZoneMap[project], fake.Deletions)
		}
		if err := fake.ChangeRecordSets(ctx, project, zone, nil, []root.RecordSet{left}); err != nil {
			t.Fatal(err)
		}
	}
	if err := fake.DeleteZone(ctx, project, zone); err != nil {
		t.Fatalf("DeleteZone() of a zone holding its apex NS and SOA alone = %v, want it deleted", err)
	}
	if _, stands := fake.ZoneMap[project][zone]; stands || !slices.Equal(fake.Deletions, []string{"zone " + project + "/" + zone}) {
		t.Errorf("after the deletion the project holds %v and the deletions are %v, want no zone and the one deletion", fake.ZoneMap[project], fake.Deletions)
	}
}

// TestCreationWantsTheCreatorRoles: with no creator named the stand-in makes every folder
// and project; with one named it keeps Resource Manager's rule, Folder Creator on the
// parent for a folder and Project Creator on the folder or above it for a project, and
// refuses Unhonored creations more once the role is held, as IAM does moments after a
// grant.
func TestCreationWantsTheCreatorRoles(t *testing.T) {
	t.Parallel()

	const (
		node           = "organizations/123456789012"
		account        = "user:bedrock@imp.example"
		folderCreator  = "roles/resourcemanager.folderCreator"
		projectCreator = "roles/resourcemanager.projectCreator"
	)
	ctx := context.Background()

	open := roottest.New()
	folder, err := open.CreateFolder(ctx, node, "imr")
	if err != nil {
		t.Fatalf("CreateFolder() with no creator named = %v, want it made", err)
	}
	if err := open.CreateProject(ctx, "imr-root-gbl-core-54b1", "imr-root-gbl-core", folder, nil); err != nil {
		t.Fatalf("CreateProject() with no creator named = %v, want it made", err)
	}

	fake := roottest.New()
	fake.Creator = account
	refused := func(err error, permission, resource string) bool {
		return status.Code(err) == codes.PermissionDenied && status.Convert(err).Message() == "Permission '"+permission+"' denied on resource '"+resource+"' (or it may not exist)."
	}
	if _, err := fake.CreateFolder(ctx, node, "imr"); !refused(err, "resourcemanager.folders.create", node) || len(fake.Folders) != 0 {
		t.Fatalf("CreateFolder() without Folder Creator = %v, folders %v; want Resource Manager's refusal and no folder", err, fake.Folders)
	}
	fake.SeedGrant(node, folderCreator, account)
	held, err := fake.CreateFolder(ctx, node, "imr")
	if err != nil {
		t.Fatalf("CreateFolder() with Folder Creator at the node = %v, want it made", err)
	}
	if err := fake.CreateProject(ctx, "imr-root-gbl-core-54b1", "imr-root-gbl-core", held, nil); !refused(err, "resourcemanager.projects.create", "folders/"+held) || fake.Projects["imr-root-gbl-core-54b1"] {
		t.Fatalf("CreateProject() without Project Creator = %v; want Resource Manager's refusal and no project", err)
	}
	fake.SeedGrant("folders/"+held, projectCreator, account)
	if err := fake.CreateProject(ctx, "imr-root-gbl-core-54b1", "imr-root-gbl-core", held, nil); err != nil || !fake.Projects["imr-root-gbl-core-54b1"] {
		t.Fatalf("CreateProject() with Project Creator on the folder = %v, want it made", err)
	}
	other, err := fake.CreateFolder(ctx, node, "imp")
	if err != nil {
		t.Fatal(err)
	}
	if err := fake.CreateProject(ctx, "imp-org-gbl-core-9c0d", "imp-org-gbl-core", other, nil); !refused(err, "resourcemanager.projects.create", "folders/"+other) {
		t.Fatalf("CreateProject() under a folder whose sibling holds the grant = %v, want Resource Manager's refusal", err)
	}
	fake.SeedGrant(node, projectCreator, account)
	if err := fake.CreateProject(ctx, "imp-org-gbl-core-9c0d", "imp-org-gbl-core", other, nil); err != nil {
		t.Fatalf("CreateProject() with Project Creator at the node above the folder = %v, want it made", err)
	}

	fake.Unhonored = 2
	for i := range 2 {
		if _, err := fake.CreateFolder(ctx, node, "ims"); !refused(err, "resourcemanager.folders.create", node) {
			t.Fatalf("CreateFolder() try %d with the grant not honored yet = %v, want Resource Manager's refusal", i+1, err)
		}
	}
	if _, err := fake.CreateFolder(ctx, node, "ims"); err != nil || fake.Unhonored != 0 {
		t.Fatalf("CreateFolder() once the grant is honored = %v, Unhonored %d; want it made and 0", err, fake.Unhonored)
	}
}
