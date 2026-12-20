package github_test

import (
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/impulseframework/bedrock/internal/github"
	"github.com/impulseframework/bedrock/internal/github/githubtest"
)

// TestLatestPullRequest: the pull request opened last into a branch is answered whatever
// its state, with its head's commit; a branch nothing was opened into answers none.
func TestLatestPullRequest(t *testing.T) {
	t.Parallel()

	first := github.PullRequest{Number: 3, State: "closed", MergedAt: "2026-11-01T10:00:00Z", Title: "the first", HTMLURL: "https://github.com/acme/quill/pull/3", Head: github.PullRequestRef{Ref: "one", SHA: "c1"}, Base: github.PullRequestRef{Ref: "master", SHA: "c0"}}
	release := github.PullRequest{Number: 5, State: "open", Title: "a release", HTMLURL: "https://github.com/acme/quill/pull/5", Head: github.PullRequestRef{Ref: "two", SHA: "c2"}, Base: github.PullRequestRef{Ref: "release", SHA: "c0"}}
	closed := github.PullRequest{Number: 8, State: "closed", Title: "the abandoned one", HTMLURL: "https://github.com/acme/quill/pull/8", Head: github.PullRequestRef{Ref: "three", SHA: "c3"}, Base: github.PullRequestRef{Ref: "master", SHA: "c1"}}
	open := github.PullRequest{Number: 9, State: "open", Title: "the open one", HTMLURL: "https://github.com/acme/quill/pull/9", Head: github.PullRequestRef{Ref: "four", SHA: "c4"}, Base: github.PullRequestRef{Ref: "master", SHA: "c1"}}
	tests := []struct {
		name string
		repo string
		// pulls are the repository's pull requests, oldest first.
		pulls    []github.PullRequest
		base     string
		want     *github.PullRequest
		notFound bool
	}{
		{name: "a repository without a pull request has none", repo: "quill", base: "master"},
		{name: "a branch nothing was opened into has none", repo: "quill", pulls: []github.PullRequest{first, release}, base: "next"},
		{name: "the one opened last into the branch, open", repo: "quill", pulls: []github.PullRequest{first, release, closed, open}, base: "master", want: &open},
		{name: "the one opened last into the branch, closed unmerged", repo: "quill", pulls: []github.PullRequest{first, release, closed}, base: "master", want: &closed},
		{name: "the one opened last into the branch, merged", repo: "quill", pulls: []github.PullRequest{first, release}, base: "master", want: &first},
		{name: "another branch's latest is its own", repo: "quill", pulls: []github.PullRequest{first, release, closed, open}, base: "release", want: &release},
		{name: "a repository GitHub does not know is not found", repo: "nowhere", base: "master", notFound: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := githubtest.New(t)
			srv.AddRepo("acme", "quill", &githubtest.Repo{PullRequests: tt.pulls})
			got, err := srv.Client().LatestPullRequest(t.Context(), "acme", tt.repo, tt.base)
			if tt.notFound {
				if !github.NotFound(err) {
					t.Fatalf("LatestPullRequest() error = %v, want not found", err)
				}

				return
			}
			if err != nil {
				t.Fatalf("LatestPullRequest() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("LatestPullRequest() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// tokenStandIn is the stand-in with its one app registered and installed, and a client
// holding the app's JWT.
func tokenStandIn(t *testing.T) (*githubtest.Server, *github.Client) {
	t.Helper()

	// The stand-in's app key is the kind GitHub issues an app: RSA, 2048 bits.
	// nosemgrep: go.lang.security.audit.crypto.use_of_weak_rsa_key.use-of-weak-rsa-key
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := githubtest.New(t)
	srv.AppID, srv.AppKey, srv.AppInstallation = "4242", &key.PublicKey, 77

	return srv, github.New(srv.URL, githubtest.AppJWT(t, "4242", key))
}

// TestRepositoryToken: a token for one repository is asked for with the repository and
// the permissions in the body, as GitHub reads them, and the stand-in answers a token of
// that request's own; a call that names no repository or no permission is refused before
// anything is sent, since GitHub would answer it with the whole installation.
func TestRepositoryToken(t *testing.T) {
	t.Parallel()

	const refusal = "a token for one repository names the repository and at least one permission"
	tests := []struct {
		name        string
		repo        string
		permissions map[string]string
		wantErr     string
	}{
		{name: "the repository and its permissions", repo: "quill", permissions: map[string]string{github.PermissionPullRequests: github.LevelWrite, github.PermissionMetadata: github.LevelRead}},
		{name: "no repository", permissions: map[string]string{github.PermissionMetadata: github.LevelRead}, wantErr: refusal},
		{name: "no permission", repo: "quill", permissions: map[string]string{}, wantErr: refusal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv, app := tokenStandIn(t)
			token, err := app.RepositoryToken(t.Context(), 77, tt.repo, tt.permissions)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("RepositoryToken() error = %v, want %q", err, tt.wantErr)
				}
				if len(srv.Calls) != 0 || len(srv.TokenRequests) != 0 {
					t.Errorf("calls = %q, token requests = %+v, want none", srv.Calls, srv.TokenRequests)
				}

				return
			}
			if err != nil {
				t.Fatalf("RepositoryToken() error = %v", err)
			}
			want := []githubtest.TokenRequest{{Installation: 77, Body: `{"repositories":["quill"],"permissions":{"metadata":"read","pull_requests":"write"}}`}}
			if diff := cmp.Diff(want, srv.TokenRequests); diff != "" {
				t.Errorf("token requests mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{"POST /app/installations/77/access_tokens"}, srv.Calls); diff != "" {
				t.Errorf("calls mismatch (-want +got):\n%s", diff)
			}
			if token == "" || token == "test-token" {
				t.Errorf("RepositoryToken() = %q, want a token of the request's own", token)
			}
		})
	}
}

// TestInstallationTokenWhole: the token for the whole installation is asked for with no
// body, and is the stand-in's token of every route.
func TestInstallationTokenWhole(t *testing.T) {
	t.Parallel()

	srv, app := tokenStandIn(t)
	token, err := app.InstallationToken(t.Context(), 77)
	if err != nil {
		t.Fatalf("InstallationToken() error = %v", err)
	}
	if diff := cmp.Diff([]githubtest.TokenRequest{{Installation: 77}}, srv.TokenRequests); diff != "" {
		t.Errorf("token requests mismatch (-want +got):\n%s", diff)
	}
	if token != "test-token" {
		t.Errorf("InstallationToken() = %q, want test-token", token)
	}
}
