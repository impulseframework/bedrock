// apptoken.go lends the pipeline's GitHub App sign-in to the organization's commands, and
// holds the permissions a token for one repository's step carries: bedrock org plan posts
// the layers' plans as the deployer app, with a token for the infrastructure repository
// alone (the one-repository mint), and mints 1-org's GitHub token from the infrastructure
// app's key, for the whole installation, with the same JWT the pipeline's talk-back makes.

package deploy

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/bedrock/internal/github"
)

// The permissions a token for one repository's step carries, by GitHub's name of each to
// its level: what the step's calls take in GitHub's table of the permissions each
// endpoint requires, and no more. Each names Metadata read, which every app holds.
var (
	// CommentPermissions are for a step that posts comments on a pull request: what the
	// pipeline says on a pull request.
	CommentPermissions = map[string]string{
		github.PermissionMetadata:     github.LevelRead,
		github.PermissionPullRequests: github.LevelWrite,
	}
	// PlanCommentPermissions are for a plan's one comment, which the next push's plan finds
	// and rewrites: finding it reads the pull request as an issue, for its count of
	// comments, which takes Issues read (GitHub's "Get an issue").
	PlanCommentPermissions = map[string]string{
		github.PermissionIssues:       github.LevelRead,
		github.PermissionMetadata:     github.LevelRead,
		github.PermissionPullRequests: github.LevelWrite,
	}
	// TalkBackPermissions are for the talk-back, which also reads and makes the pull
	// request's deployments and their statuses.
	TalkBackPermissions = map[string]string{
		github.PermissionDeployments:  github.LevelWrite,
		github.PermissionMetadata:     github.LevelRead,
		github.PermissionPullRequests: github.LevelWrite,
	}
	// ReleasePermissions are for the release job, the merge-back guard and release-please:
	// the four the release app holds in every root organization (internal/org's
	// declaration), not a reading of release-please's calls, which were not all read. The
	// job's own calls take Contents read and Pull requests read; release-please's comment
	// and label calls take Pull requests write.
	ReleasePermissions = map[string]string{
		github.PermissionContents:     github.LevelWrite,
		github.PermissionIssues:       github.LevelWrite,
		github.PermissionMetadata:     github.LevelRead,
		github.PermissionPullRequests: github.LevelWrite,
	}
)

// AppInstallationToken mints a GitHub App's installation token on the repository from
// the app's private key in PEM: a JWT signed with the key asks GitHub for the app's
// installation on the repository and then for a token good for an hour, which carries all
// of the app's permissions on every repository of the installation. It is for the
// infrastructure app, whose work is across the organization. what names the app in a
// refusal.
func AppInstallationToken(ctx context.Context, gh GitHubFunc, appID string, pemKey []byte, owner, repo, what string) (string, error) {
	app, installation, err := appInstallation(ctx, gh, appID, pemKey, owner, repo, what)
	if err != nil {
		return "", err
	}
	token, err := app.InstallationToken(ctx, installation)
	if err != nil {
		return "", errors.Wrapf(err, "a token for %s %s's installation %d", what, appID, installation)
	}

	return token, nil
}

// AppRepositoryToken mints a GitHub App's installation token that reaches the repository
// alone, with the permissions given and no others, from the app's private key in PEM.
// what names the app in a refusal.
func AppRepositoryToken(ctx context.Context, gh GitHubFunc, appID string, pemKey []byte, owner, repo, what string, permissions map[string]string) (string, error) {
	app, installation, err := appInstallation(ctx, gh, appID, pemKey, owner, repo, what)
	if err != nil {
		return "", err
	}
	token, err := app.RepositoryToken(ctx, installation, repo, permissions)
	if err != nil {
		return "", repositoryTokenRefused(err, what, appID, installation, owner, repo, permissions)
	}

	return token, nil
}

// appInstallation signs a JWT as the app with its private key in PEM and asks GitHub for
// the app's installation on the repository: the client holding the JWT, and the
// installation's id.
func appInstallation(ctx context.Context, gh GitHubFunc, appID string, pemKey []byte, owner, repo, what string) (*github.Client, int64, error) {
	jwt, err := appJWT(appID, pemKey, time.Now())
	if err != nil {
		return nil, 0, errors.Wrapf(err, "%s's key", what)
	}
	app := gh(jwt)
	installation, err := app.RepositoryInstallation(ctx, owner, repo)
	if err != nil {
		return nil, 0, errors.Wrapf(err, "%s %s's installation on %s/%s", what, appID, owner, repo)
	}

	return app, installation, nil
}

// repositoryTokenRefused wraps a refused mint for one repository with the app, its
// installation, the repository and the permissions asked for, each as name: level, by
// name.
func repositoryTokenRefused(err error, what, appID string, installation int64, owner, repo string, permissions map[string]string) error {
	asked := make([]string, 0, len(permissions))
	for _, name := range slices.Sorted(maps.Keys(permissions)) {
		asked = append(asked, name+": "+permissions[name])
	}

	return errors.Wrapf(err, "a token for %s %s's installation %d, for %s/%s with %s", what, appID, installation, owner, repo, strings.Join(asked, ", "))
}

// AppIdentity asks GitHub which app a key signs as: a JWT issued by appID and signed with
// the key in PEM fetches the app's own record, which GitHub gives for the app's own key
// alone. A key that is not the app's, or an App ID that is another app's, is refused by
// GitHub. bedrock org secrets check proves a key's version with it.
func AppIdentity(ctx context.Context, gh GitHubFunc, appID string, pemKey []byte) (*github.App, error) {
	jwt, err := appJWT(appID, pemKey, time.Now())
	if err != nil {
		return nil, errors.Wrap(err, "the key")
	}
	app, err := gh(jwt).App(ctx)
	if err != nil {
		return nil, errors.Wrapf(err, "GitHub, asked for the app a token signed with the key is (App %s)", appID)
	}

	return app, nil
}

// ParseBuild reads a build as Cloud Build's API describes it: its id and substitutions.
func ParseBuild(data []byte) (*Build, error) {
	return parseBuild(data)
}

// AppInstallations asks GitHub where the app a key signs as is installed: a JWT issued by
// appID and signed with the key in PEM lists the app's installations, which GitHub gives
// for the app's own key alone. bedrock org check holds an app to its declaration with it.
func AppInstallations(ctx context.Context, gh GitHubFunc, appID string, pemKey []byte) ([]github.Installation, error) {
	jwt, err := appJWT(appID, pemKey, time.Now())
	if err != nil {
		return nil, errors.Wrap(err, "the key")
	}
	installations, err := gh(jwt).AppInstallations(ctx)
	if err != nil {
		return nil, errors.Wrapf(err, "GitHub, asked where App %s is installed", appID)
	}

	return installations, nil
}

// AppOrgInstallationToken mints a GitHub App's installation token on the organization
// from the app's private key in PEM, for an organization that has no repository of the
// app's yet: the app's own listing of its installations names the organization's, and
// a token is minted for it. It answers the installation's id with the token.
func AppOrgInstallationToken(ctx context.Context, gh GitHubFunc, appID string, pemKey []byte, organization, what string) (token string, installation int64, err error) {
	jwt, err := appJWT(appID, pemKey, time.Now())
	if err != nil {
		return "", 0, errors.Wrapf(err, "%s's key", what)
	}
	app := gh(jwt)
	installations, err := app.AppInstallations(ctx)
	if err != nil {
		return "", 0, errors.Wrapf(err, "%s %s's installations", what, appID)
	}
	for _, in := range installations {
		if in.Account.Login == organization {
			token, err := app.InstallationToken(ctx, in.ID)
			if err != nil {
				return "", 0, errors.Wrapf(err, "a token for %s %s's installation %d", what, appID, in.ID)
			}

			return token, in.ID, nil
		}
	}

	return "", 0, errors.Newf("%s (App %s) is not installed on the %s organization: install it there, for all repositories", what, appID, organization)
}
