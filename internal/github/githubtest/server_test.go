package githubtest_test

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"

	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/github/githubtest"
)

// TestNarrowedToken: a token minted for one repository and one permission is served the
// requests that permission covers on that repository and refused the rest, 403 as GitHub
// answers a token without the permission; a request the stand-in's routes do not list is
// refused naming its method and path. The whole token, test-token, is refused none.
func TestNarrowedToken(t *testing.T) {
	t.Parallel()

	const refused = "answered 403: Resource not accessible by integration"
	tests := []struct {
		name string
		call func(c *github.Client) error
		// wantNarrowed is what the narrowed token's refusal holds; empty, it is served.
		wantNarrowed string
	}{
		{
			name: "a comment on the token's repository",
			call: func(c *github.Client) error { return c.CreateComment(t.Context(), "acme", "quill", 7, "a plan") },
		},
		{
			name: "a deployment, which takes a permission the token lacks",
			call: func(c *github.Client) error {
				_, err := c.CreateDeployment(t.Context(), "acme", "quill", &github.DeploymentRequest{Ref: "c9", Environment: "quill-pr7"})

				return err
			},
			wantNarrowed: "GitHub POST /repos/acme/quill/deployments " + refused,
		},
		{
			name:         "a comment on a repository the token does not name",
			call:         func(c *github.Client) error { return c.CreateComment(t.Context(), "acme", "other", 7, "a plan") },
			wantNarrowed: "GitHub POST /repos/acme/other/issues/7/comments " + refused,
		},
		{
			name: "a request the routes do not list",
			call: func(c *github.Client) error {
				_, err := c.PullRequestState(t.Context(), "acme", "quill", 7)

				return err
			},
			wantNarrowed: "GitHub GET /repos/acme/quill/pulls/7 " + refused + ": the stand-in's routes a narrowed token is admitted to (narrowedRoutes) lack GET /repos/acme/quill/pulls/7",
		},
	}
	// The stand-in's app key is the kind GitHub issues an app: RSA, 2048 bits.
	// nosemgrep: go.lang.security.audit.crypto.use_of_weak_rsa_key.use-of-weak-rsa-key
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := githubtest.New(t)
			srv.AppID, srv.AppKey, srv.AppInstallation = "4242", &key.PublicKey, 77
			srv.AddRepo("acme", "quill", &githubtest.Repo{PullStates: map[int]string{7: "open"}})
			srv.AddRepo("acme", "other", &githubtest.Repo{})
			app := github.New(srv.URL, githubtest.AppJWT(t, "4242", key))
			narrowed, err := app.RepositoryToken(t.Context(), 77, "quill", map[string]string{github.PermissionPullRequests: github.LevelWrite})
			if err != nil {
				t.Fatalf("RepositoryToken() error = %v", err)
			}
			err = tt.call(github.New(srv.URL, narrowed))
			switch {
			case tt.wantNarrowed == "" && err != nil:
				t.Errorf("the narrowed token: error = %v, want served", err)
			case tt.wantNarrowed != "" && (err == nil || !strings.Contains(err.Error(), tt.wantNarrowed) || !github.NotAccessible(err)):
				t.Errorf("the narrowed token: error = %v, want refused with %q", err, tt.wantNarrowed)
			}
			if err := tt.call(srv.Client()); err != nil {
				t.Errorf("test-token: error = %v, want served", err)
			}
		})
	}
}
