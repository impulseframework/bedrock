package layers

import (
	"maps"
	"slices"
	"testing"

	"github.com/impulseframework/bedrock/internal/deploy"
	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/org"
)

// beyond names what a list of permissions asks that the app does not hold at that level
// or above, sorted by name.
func beyond(asked, held map[string]string) []string {
	rank := map[string]int{github.LevelRead: 1, github.LevelWrite: 2}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(asked)) {
		if rank[held[name]] < rank[asked[name]] {
			out = append(out, name+": "+asked[name])
		}
	}

	return out
}

// TestTokenPermissionsWithinApps: a token for one repository's step asks for nothing the
// app minting it does not hold, which GitHub would refuse: the deployer app's lists within
// the deployer app's declaration, the release job's within the release app's, for a
// hosting organization's placement and a root organization's.
func TestTokenPermissionsWithinApps(t *testing.T) {
	t.Parallel()

	helper := []struct {
		name        string
		asked, held map[string]string
		want        []string
	}{
		{
			name:  "nothing beyond",
			asked: map[string]string{github.PermissionMetadata: github.LevelRead, github.PermissionPullRequests: github.LevelRead},
			held:  map[string]string{github.PermissionMetadata: github.LevelRead, github.PermissionPullRequests: github.LevelWrite},
		},
		{
			name:  "a permission not held",
			asked: map[string]string{github.PermissionDeployments: github.LevelWrite, github.PermissionMetadata: github.LevelRead},
			held:  map[string]string{github.PermissionMetadata: github.LevelRead},
			want:  []string{"deployments: write"},
		},
		{
			name:  "write asked where read is held",
			asked: map[string]string{github.PermissionContents: github.LevelWrite},
			held:  map[string]string{github.PermissionContents: github.LevelRead},
			want:  []string{"contents: write"},
		},
	}
	for _, tt := range helper {
		if got := beyond(tt.asked, tt.held); !slices.Equal(got, tt.want) {
			t.Errorf("beyond(), %s = %q, want %q", tt.name, got, tt.want)
		}
	}

	lists := []struct {
		name  string
		asked map[string]string
		app   org.AppRole
	}{
		{name: "CommentPermissions", asked: deploy.CommentPermissions, app: org.DeployerApp},
		{name: "PlanCommentPermissions", asked: deploy.PlanCommentPermissions, app: org.DeployerApp},
		{name: "TalkBackPermissions", asked: deploy.TalkBackPermissions, app: org.DeployerApp},
		{name: "ReleasePermissions", asked: deploy.ReleasePermissions, app: org.ReleaseApp},
	}
	for _, fixture := range []string{fixturePlacement, "../org/testdata/imr/placement.json"} {
		p, err := org.ReadPlacement(fixture)
		if err != nil {
			t.Fatalf("ReadPlacement(%s) error = %v", fixture, err)
		}
		for _, l := range lists {
			if got := beyond(l.asked, p.AppManifest(l.app).Permissions); len(got) > 0 {
				t.Errorf("%s asks %q beyond %s's declaration in %s", l.name, got, l.app.Title(), fixture)
			}
		}
	}
}
