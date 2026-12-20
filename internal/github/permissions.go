// permissions.go holds GitHub's names of the permissions a GitHub App holds, as the app's
// own record, a manifest and a token's request carry them, and the two levels.

package github

// GitHub's names of the permissions the apps hold, and the two levels.
const (
	PermissionActions        = "actions"
	PermissionAdministration = "administration"
	PermissionChecks         = "checks"
	PermissionContents       = "contents"
	PermissionDeployments    = "deployments"
	PermissionEnvironments   = "environments"
	PermissionIssues         = "issues"
	PermissionMetadata       = "metadata"
	PermissionPullRequests   = "pull_requests"
	PermissionWorkflows      = "workflows"
	PermissionOrgAdmin       = "organization_administration"
	PermissionOrgVariables   = "organization_actions_variables"
	PermissionOrgRunners     = "organization_self_hosted_runners"
	PermissionOrgSecrets     = "organization_secrets"

	LevelRead  = "read"
	LevelWrite = "write"
)
