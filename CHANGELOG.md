# Changelog

## [0.4.0](https://github.com/impulseframework/bedrock/compare/v0.3.1...v0.4.0) (2026-12-20)


### ⚠ BREAKING CHANGES

* one spend budget per root organization takes the place of one per hosting organization. A root organization's placement.json must name organizationsMonthlyBudget, the amount of the budget on its own folder and each of its hosting organizations' folders (bedrock org bootstrap takes --organizations-monthly-budget, or asks for it). A hosting organization's placement.json, and its record in the root organization's repository, that names monthlyBudget is refused: take the line out. bedrock no longer makes, keeps or deletes a spend budget per hosting organization; one an earlier release made stays on the billing account until a person deletes it in the Billing console ([#39](https://github.com/impulseframework/bedrock/issues/39))
* bedrock refuses an application whose migrate command is a program of its own (a cmd/deployment/migrate/main.go that does not call the framework's deployment.Main). Write main as deployment.Main(deploy.Command()) and declare the deployment.Command in pkg/deploy, as impulse new writes them since impulse 0.7 ([#39](https://github.com/impulseframework/bedrock/issues/39))

### Features

* a root organization keeps one spend budget, `<prefix> organizations`, on its own folder and the folder of each hosting organization it created. A hosting organization's folder joins it when its creation makes the folder, and leaves it when its entry is taken out of hostingOrganizations. An alert does not say which organization spent; the billing export shows spend by project ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* a root organization's spend budget on the whole billing account is optional: bedrock org bootstrap makes one only when --monthly-budget is given and no longer asks for it at the terminal, and a root organization's placement.json may leave monthlyBudget out, so a billing account that several root organizations share is watched whole by the one that names it. A budget a root organization stops naming is no longer kept, and stays on the account until a person deletes it in the Billing console ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* an installation token bedrock mints for one repository's step (a plan's comment, what the pipeline says on a pull request, the talk-back, the release job) reaches that repository alone, with the permissions the step uses. The infrastructure app's tokens, whose work is across the organization, are unchanged ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* one spend budget per root organization takes the place of one per hosting organization. A root organization's placement.json must name organizationsMonthlyBudget, the amount of the budget on its own folder and each of its hosting organizations' folders (bedrock org bootstrap takes --organizations-monthly-budget, or asks for it). A hosting organization's placement.json, and its record in the root organization's repository, that names monthlyBudget is refused: take the line out. bedrock no longer makes, keeps or deletes a spend budget per hosting organization; one an earlier release made stays on the billing account until a person deletes it in the Billing console ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* the gcloud, docker and OpenTofu images the pipeline's and the triggers' steps run in are named by digest, as the Go and Node images are. A bedrock release moves them ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* the workload identity provider an application's operations workflow signs in through matches the GitHub organization and the repository by their numeric ids, which 1-org reads and publishes (github_organization_id, application_repository_ids), not by their names. An environment takes the rule when 1-org and then 2-env are applied, which the merge that brings this bedrock does. A repository deleted and made again under the same name has a new id: its operations workflow is refused until 1-org and then 2-env are applied again ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))


### Bug Fixes

* bedrock refuses an application whose migrate command is a program of its own (a cmd/deployment/migrate/main.go that does not call the framework's deployment.Main). Write main as deployment.Main(deploy.Command()) and declare the deployment.Command in pkg/deploy, as impulse new writes them since impulse 0.7 ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* bedrock render, check, migration check, secret, where and the deploy trigger read the migrate command an application made by impulse 0.7 declares, the Open of the deployment.Command its main hands the framework's deployment.Main; such an application was refused with "cmd/deployment/migrate/main.go does not import the config package" ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))


### Documentation

* the comment over the load balancer's SSL policy (2-net) no longer says the organization policy gcp.restrictTLSVersion keeps it from being loosened: that policy restricts Google Cloud's own domain names, and the SSL policy alone holds the load balancer to TLS 1.2 ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* the README says to build each level the migrate command needs by calling its constructor in Open itself; bedrock does not look inside the functions Open calls ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))


### Code Upgrade

* **deps:** bedrock builds on impulse v0.7.2 ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))
* **deps:** cloud.google.com/go/secretmanager 1.25.0, genproto and gax-go 2.27.1 ([#39](https://github.com/impulseframework/bedrock/issues/39)) ([7baa633](https://github.com/impulseframework/bedrock/commit/7baa63374fb194d9d435d91fe1d94511d4502da5))

## [0.3.1](https://github.com/impulseframework/bedrock/compare/v0.3.0...v0.3.1) (2026-12-11)


### Features

* bedrock org bootstrap and bedrock org preflight say so when the organization has no Essential Contact, the only address Google sends its notices about the organization to ([#36](https://github.com/impulseframework/bedrock/issues/36)) ([6ec24a9](https://github.com/impulseframework/bedrock/commit/6ec24a9ff6ec4ef48ebd2c7b401ff46af1fad4bb))


### Bug Fixes

* a bedrock org bootstrap stopped for the Cloud Build GitHub App records its GitHub Apps first, so the run again makes none a second time ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* a first bedrock org bootstrap writes placement.json before it makes or grants anything, so a run that stopped is finished by a run again as the same break-glass account ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* a new site's welcome page is the welcome image v2, the same page built with Go 1.27.5, which fixes GO-2026-7052 ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* bedrock org apply bills its API key list and restriction to the environment's project, whatever project GOOGLE_CLOUD_QUOTA_PROJECT names ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* bedrock org bootstrap grants the break-glass account Folder Creator and Project Creator itself, at the organization node, so the root project no longer depends on Google's domain-wide Project Creator ([#36](https://github.com/impulseframework/bedrock/issues/36)) ([6ec24a9](https://github.com/impulseframework/bedrock/commit/6ec24a9ff6ec4ef48ebd2c7b401ff46af1fad4bb))
* bedrock org bootstrap run again refuses --region, --monthly-budget, --default-branch and --approving-reviews, as it refuses the other flags that name what placement.json records ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* bedrock org bootstrap run again stops in its first seconds, naming both accounts and granting nothing, when its credentials are not the break-glass account placement.json names ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* bedrock org check bills each project's API key list to the project it reads, whatever quota project the credentials name ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* bedrock org preflight asks for one role on the organization, Organization Administrator ([#36](https://github.com/impulseframework/bedrock/issues/36)) ([6ec24a9](https://github.com/impulseframework/bedrock/commit/6ec24a9ff6ec4ef48ebd2c7b401ff46af1fad4bb))


### Documentation

* the README says that triggers applied before a Go bump do not build a commit pin of the newer bedrock, and the way across ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))
* the setup steps say who adds the organization's Essential Contact, and how ([#36](https://github.com/impulseframework/bedrock/issues/36)) ([6ec24a9](https://github.com/impulseframework/bedrock/commit/6ec24a9ff6ec4ef48ebd2c7b401ff46af1fad4bb))


### Code Upgrade

* **deps:** bedrock builds with Go 1.27.5, golang.org/x/net v0.64.0 and golang.org/x/crypto v0.60.0, and an organization's pipeline builds it in a Go 1.27.5 image, which fix GO-2026-7052 ([#38](https://github.com/impulseframework/bedrock/issues/38)) ([7646539](https://github.com/impulseframework/bedrock/commit/7646539293d686d23c0fd640bb47f96c05222ee8))

## [0.3.0](https://github.com/impulseframework/bedrock/compare/v0.2.0...v0.3.0) (2026-12-08)


### ⚠ BREAKING CHANGES

* `bedrock render` and `bedrock check` refuse an application whose Google registration builds its Workspaces where bedrock does not read them (a method of the settings, a value built in another file); everything `impulse add method` writes is read. Build them in the registration's slot function, from `google.Workspace`, `google.AnyWorkspace`, `google.AnyGoogleAccount` and `google.Workspaces`, and name that function's result in the configuration's `Workspaces` field.

### Bug Fixes

* a hosting organization is no longer told to set up a consent screen in every environment project ([#32](https://github.com/impulseframework/bedrock/issues/32)) ([41cffec](https://github.com/impulseframework/bedrock/commit/41cffecde9b92edf4940c16b79a31d63b7a97692))
* bedrock reads a Microsoft or Google sign-in whose organizations the session library reads from a setting (azure.ListedTenants, google.ListedWorkspaces), and its refusal of a sign-in it cannot read names that form ([#35](https://github.com/impulseframework/bedrock/issues/35)) ([1d8563e](https://github.com/impulseframework/bedrock/commit/1d8563eaa404b54579b6bb94aafaab695a300e9f))
* bedrock render and bedrock check refuse a Google registration whose Workspaces they cannot read, and say where to write them ([#32](https://github.com/impulseframework/bedrock/issues/32)) ([41cffec](https://github.com/impulseframework/bedrock/commit/41cffecde9b92edf4940c16b79a31d63b7a97692))
* bedrock render and bedrock check refuse a site address variable that names no site of the application ([#34](https://github.com/impulseframework/bedrock/issues/34)) ([6e66298](https://github.com/impulseframework/bedrock/commit/6e66298ac3106a0bc3db401662348faebe6d8edf))
* every process is given the address of each site the code declares one for (APP_PUBLIC_URL_&lt;SITE&gt;), so an auth that one site alone signs in mails links that open that site ([#34](https://github.com/impulseframework/bedrock/issues/34)) ([6e66298](https://github.com/impulseframework/bedrock/commit/6e66298ac3106a0bc3db401662348faebe6d8edf))
* the application README says a sign-in with no client in the first environment is left off its login page ([#34](https://github.com/impulseframework/bedrock/issues/34)) ([6e66298](https://github.com/impulseframework/bedrock/commit/6e66298ac3106a0bc3db401662348faebe6d8edf))
* the Google hand step says the client is made in the customer's own project or one the organization makes by hand, and names the consent screen audience the registration needs: Internal for one Workspace, External for listed Workspaces, any Workspace or any Google account ([#32](https://github.com/impulseframework/bedrock/issues/32)) ([41cffec](https://github.com/impulseframework/bedrock/commit/41cffecde9b92edf4940c16b79a31d63b7a97692))
* the hand steps say that the first environment signs in through the persona provider and needs no client ([#32](https://github.com/impulseframework/bedrock/issues/32)) ([41cffec](https://github.com/impulseframework/bedrock/commit/41cffecde9b92edf4940c16b79a31d63b7a97692))
* the identity-provider hand step says who makes the client and at which provider ([#32](https://github.com/impulseframework/bedrock/issues/32)) ([41cffec](https://github.com/impulseframework/bedrock/commit/41cffecde9b92edf4940c16b79a31d63b7a97692))
* the Microsoft hand step says who makes the app registration and in which tenant ([#32](https://github.com/impulseframework/bedrock/issues/32)) ([41cffec](https://github.com/impulseframework/bedrock/commit/41cffecde9b92edf4940c16b79a31d63b7a97692))
* the steps say that role groups are made in the Workspace whose people they hold, a customer's by the customer ([#32](https://github.com/impulseframework/bedrock/issues/32)) ([41cffec](https://github.com/impulseframework/bedrock/commit/41cffecde9b92edf4940c16b79a31d63b7a97692))


### Code Upgrade

* **deps:** bedrock builds on impulse v0.7.0 ([#35](https://github.com/impulseframework/bedrock/issues/35)) ([1d8563e](https://github.com/impulseframework/bedrock/commit/1d8563eaa404b54579b6bb94aafaab695a300e9f))

## [0.2.0](https://github.com/impulseframework/bedrock/compare/v0.1.4...v0.2.0) (2026-12-03)


### ⚠ BREAKING CHANGES

* `bedrock check` and `bedrock render` refuse an application that declares `APP_<AUTH>_ADMINISTRATOR_PASSWORD`, and the rendered stack holds no password secret for a first administrator and grants no read of one. The first administrator is invited instead: the application needs an impulse release whose migrate command mails the invitation, it takes the declaration out, and its placement names the person's email address in `<auth>_administrator` for each environment. An environment already deployed with the generated password cannot release under this bedrock: the declaration can be neither kept nor removed there, so the environment is made again.

### Features

* a `version` or `reinvite` run waits for no maintenance window, takes no release backup, and leaves a task queue an earlier run's maintenance paused as it is ([#26](https://github.com/impulseframework/bedrock/issues/26)) ([d8da7b9](https://github.com/impulseframework/bedrock/commit/d8da7b9984d44974cc6aad9af6a6f9738193cbe3))
* a rendered stack names the first administrator's email address per environment, its README puts the mailbox's hand step before the first release and says how the person signs in the first time, and that a missing mailbox or address reaches an environment with the next release ([#26](https://github.com/impulseframework/bedrock/issues/26)) ([d8da7b9](https://github.com/impulseframework/bedrock/commit/d8da7b9984d44974cc6aad9af6a6f9738193cbe3))
* no password is generated for an application's first administrator, and `bedrock check` and `bedrock render` refuse an application that still declares `APP_<AUTH>_ADMINISTRATOR_PASSWORD` ([#26](https://github.com/impulseframework/bedrock/issues/26)) ([d8da7b9](https://github.com/impulseframework/bedrock/commit/d8da7b9984d44974cc6aad9af6a6f9738193cbe3))
* the operations workflow's `reinvite` action mails an auth's first administrator a fresh invitation, in every environment, through a release build whose migrate step runs the migrate command with `-reinvite-administrator` alone ([#26](https://github.com/impulseframework/bedrock/issues/26)) ([d8da7b9](https://github.com/impulseframework/bedrock/commit/d8da7b9984d44974cc6aad9af6a6f9738193cbe3))


### Bug Fixes

* 0-bootstrap's and 1-org's READMEs say that the root organization sets the organization policies, where they said 1-org sets them, and the public-invoker tag key's description names the root organization's policy that uses the tag, where it named a file that does not exist ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* 1-org's README says what a hand apply's token must reach: the repositories, their rulesets and Environments, and the infrastructure team ([#22](https://github.com/impulseframework/bedrock/issues/22)) ([9a76cd6](https://github.com/impulseframework/bedrock/commit/9a76cd62adec97c4d292c53d924866dd823bebc7))
* a hosting organization's creation that stops after it has pushed its foundation finishes when the root organization's apply runs again: it records the commit of its push before the branch moves to it, goes on from that commit whatever the branch has taken since, takes off every grant the creating identity still holds, also when one was taken off by other means, records the creation and opens the hand-off, with no grant given by hand, and refuses to go on from a push or a folder that is not the one its record names, or from a branch that no longer holds the commit it recorded; a creation that recorded no commit, stopped under an earlier bedrock, goes on from what the branch carries, and is refused, while the identity still administers the organization's folder, a placement file that names a folder or a project not under it; a refusal for grants that are no longer the identity's own to take off names every folder and project a person takes it out of ([#22](https://github.com/impulseframework/bedrock/issues/22)) ([9a76cd6](https://github.com/impulseframework/bedrock/commit/9a76cd62adec97c4d292c53d924866dd823bebc7))
* a hosting organization's layers and an application's stack cite the creation's seed where they cited a gcloud seed, say what the break-glass account holds beside Folder Admin and whose billing account the billing grant is on, and say that every render writes the state bucket's name ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* a hosting organization's placement without root is refused with a message that asks for the root organization's root project, not a boot project ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* bedrock domain check in a root organization names the root project (projects.root) when the placement records none, the stateBucket and directoryCustomerId errors say which command records each, and the 1-org README sends a clean-slate wipe to bedrock org destroy ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* bedrock org bootstrap's closing text and help, bedrock org check and the READMEs name every role the break-glass account keeps (Folder Admin on the organization's folder, BigQuery Admin and Service Usage Consumer on a root organization's root project, and the roles the bootstrap ran with above the folder) and say that the bootstrap takes Owner off the root project and Folder Editor off the folder ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* bedrock org create and the creation refuse a hosting organization's record that names a billing account other than the root organization's, before anything is made, and say which file, which accounts and what to do; the creation made two folders and a boot project and then stopped at the billing link on every push ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* bedrock org destroy deletes a hosting organization's zones, the apps domain's and each vanity domain's, before it deletes the network project, so each domain's name servers are free again at once and are not held for the thirty days Google keeps a deleted project; the zones go only once the destroy's plan and the apply that records the deletion policies have passed, a network project the destroy may not read stops it before anything of 1-org changes, a destroy run again after the project went reads no project and deletes no zone, and a zone whose records went while the zone stayed is named ([#22](https://github.com/impulseframework/bedrock/issues/22)) ([9a76cd6](https://github.com/impulseframework/bedrock/commit/9a76cd62adec97c4d292c53d924866dd823bebc7))
* bedrock org destroy plans 1-org's destroy before it lifts the projects' and folders' protection, so a GitHub token that cannot read a ruleset or an Environment stops the destroy with every protection and every zone standing and nothing of 1-org deleted, also when the network project is kept for its registrations: 2-net, whose destroy deletes the zones there, is destroyed after the plan and no longer first ([#22](https://github.com/impulseframework/bedrock/issues/22)) ([9a76cd6](https://github.com/impulseframework/bedrock/commit/9a76cd62adec97c4d292c53d924866dd823bebc7))
* bedrock org destroy says a billing account's refusal in one line, for a hosting organization and for the root organization, and no longer prints the error's chain of source locations ([#23](https://github.com/impulseframework/bedrock/issues/23)) ([30b2e75](https://github.com/impulseframework/bedrock/commit/30b2e7561d4f064738dc073da84cef6cc91a8c8a))
* bedrock org destroy takes the Billing Account User the creation granted a hosting organization's boot and org identities off the billing account, right after the spend budget and before any project is deleted; it takes off those two members alone, also when Google spells them as deleted service accounts on a run again after the projects went, writes the policy once with the etag it read, and when the policy cannot be read or changed says so in one line and goes on ([#23](https://github.com/impulseframework/bedrock/issues/23)) ([30b2e75](https://github.com/impulseframework/bedrock/commit/30b2e7561d4f064738dc073da84cef6cc91a8c8a))
* bedrock org destroy's help, its closing line and its refusal for a missing GitHub token name what goes on GitHub, the rulesets and the operations environments, and no longer a runner group or an organization variable, which the destroy does not touch ([#22](https://github.com/impulseframework/bedrock/issues/22)) ([9a76cd6](https://github.com/impulseframework/bedrock/commit/9a76cd62adec97c4d292c53d924866dd823bebc7))
* the Dockerfile bedrock seeds passes hadolint 2.15 ([#30](https://github.com/impulseframework/bedrock/issues/30)) ([ab8bae0](https://github.com/impulseframework/bedrock/commit/ab8bae023e104447baf2246e91f6c940a5db0419))
* the pull request that hands a new hosting organization off says that its creation made the organization's spend budget, so nothing is left for a billing administrator to do, and that the root organization's apply keeps the new boot identity's grant on the shared secrets and the organization-policy baseline on its folders; a trigger that refuses a commit pin tells you to apply 0-bootstrap by hand as the break-glass account ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* the root organization's apply sets the organization-policy baseline on a new hosting organization's four folders in the creation, right after 1-org's first apply and before the first push; it set them only after every pending creation had finished, so the new organization's own apply trigger could apply its layers before the baseline stood, and a creation that stopped after its push left the folders without it ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))
* the root organization's plan comment, apply log and check name each grant once, "IAM: grants …" where they read "grants: grants …" ([#19](https://github.com/impulseframework/bedrock/issues/19)) ([b8c360d](https://github.com/impulseframework/bedrock/commit/b8c360d2d0d0fc1d80501875d2216b7c1669e6e6))


### Documentation

* bedrock's README says how an application's first administrator comes in, and how a lost invitation is sent again ([#26](https://github.com/impulseframework/bedrock/issues/26)) ([d8da7b9](https://github.com/impulseframework/bedrock/commit/d8da7b9984d44974cc6aad9af6a6f9738193cbe3))


### Code Upgrade

* **deps:** bedrock builds on impulse v0.6.0 ([#31](https://github.com/impulseframework/bedrock/issues/31)) ([e3caf74](https://github.com/impulseframework/bedrock/commit/e3caf749bba4698feb60686127a642a77a519a4d))
* **deps:** Cloud Storage v1.71.0, golang.org/x/net v0.63.0, the Google API client v0.316.0 and five GitHub Actions ([#29](https://github.com/impulseframework/bedrock/issues/29)) ([083c48b](https://github.com/impulseframework/bedrock/commit/083c48b77c80af7f412d8ed8d32eed0ca0a0255f))

## [0.1.4](https://github.com/impulseframework/bedrock/compare/v0.1.3...v0.1.4) (2026-11-20)


### Bug Fixes

* 0-bootstrap's billing grants variable and the seeded terraform.tfvars say the root organization's creating identity makes the billing grants, in step 2 of its creation; they said a billing administrator makes them by hand, named another step, and named a company's billing account ([#17](https://github.com/impulseframework/bedrock/issues/17)) ([ceaaaee](https://github.com/impulseframework/bedrock/commit/ceaaaee6ef325dfa4300217d42756fd61de5f11e))
* a hosting organization's README and its 0-bootstrap files say that 0-bootstrap's first apply runs against the state bucket, with no local state to migrate, and that `manage_billing_iam` is false because the apply trigger applies the layer as the boot layer identity, a Billing Account User; the break-glass account holds Billing Account Administrator on the root organization's billing account ([#17](https://github.com/impulseframework/bedrock/issues/17)) ([ceaaaee](https://github.com/impulseframework/bedrock/commit/ceaaaee6ef325dfa4300217d42756fd61de5f11e))
* a root organization's apply brings its plan and apply triggers to the steps of a new pin, where it stopped with "Error 403: The caller does not have permission": the applier holds Service Account User on the planner and on itself, which Cloud Build asks of whoever creates or changes a trigger that runs as them; the bootstrap makes the two grants, every apply keeps them, a plan lists one that is missing, and an apply that has just made a grant waits up to 7 minutes for IAM to apply it before a trigger change fails ([#17](https://github.com/impulseframework/bedrock/issues/17)) ([ceaaaee](https://github.com/impulseframework/bedrock/commit/ceaaaee6ef325dfa4300217d42756fd61de5f11e))
* bedrock upgrade's help says why it applies 0-bootstrap itself when the pin changes kind: the apply trigger applies 0-bootstrap like every layer, but its steps in the release shape refuse a commit pin, so after a move from a release to a commit no run would reach the layer; the help said that no trigger applies 0-bootstrap ([#17](https://github.com/impulseframework/bedrock/issues/17)) ([ceaaaee](https://github.com/impulseframework/bedrock/commit/ceaaaee6ef325dfa4300217d42756fd61de5f11e))

## [0.1.3](https://github.com/impulseframework/bedrock/compare/v0.1.2...v0.1.3) (2026-11-20)


### Bug Fixes

* a command that cannot open all of its Google clients closes the ones it had opened: the root organization's run, bootstrap and destroy, and the creation of a hosting organization ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* a rendered value cannot close a heredoc with the text beside it, a name the stack writes bare is held to being one, and a placement's branch, regions and project ids are refused when they are not names ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* a root organization that lists no library bootstraps and applies: its runs no longer stop at the release app's organization secrets, which its infrastructure app holds no permission to read ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* a root organization's plan no longer says to take the organization Secrets permission off the infrastructure app while a former library still reads the release app's key ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* a root organization's plan, apply, check or bootstrap that stops on an error says what it had gathered before the stop, and a stopped plan posts it with the error on the pull request ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* a stack renders as OpenTofu parses it whatever the code's comments and the placement's words hold, and render and check refuse a file that does not parse ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* bedrock domain check says a domain does not resolve and prints the zone's name servers to set, where the failed lookup of a domain whose name servers do not answer ended the check with an error ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* bedrock org create fills in the word the root organization's GitHub Apps' names start with, so a hosting organization is recorded without a hand edit ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))
* the Dockerfile bedrock render seeds is built on current base images, so a new application's image check passes on the seed, and a workflow scans the seed's base every day at the application's cutoff ([#15](https://github.com/impulseframework/bedrock/issues/15)) ([a61f958](https://github.com/impulseframework/bedrock/commit/a61f958387c7e5190136e2b4cddfbf0b0d04a52c))

## [0.1.2](https://github.com/impulseframework/bedrock/compare/v0.1.1...v0.1.2) (2026-11-18)


### Features

* a root organization turns immutable releases on for every repository of its GitHub organization, as the organization's own policy, which the apply sets as the infrastructure app and never narrows or turns off, so a published release keeps its tag and its assets; a plan and a check name the change while the policy names no repository or selected ones, and a token that cannot read the policy is noted as not checked ([#10](https://github.com/impulseframework/bedrock/issues/10)) ([2141261](https://github.com/impulseframework/bedrock/commit/214126138296d7c1d0b6581b1148ab72405ece97))
* a secret declared `secret:"versioned"` is generated by bedrock and reaches the service in every enabled version, one variable for each (APP_SECRET_KEY_1, APP_SECRET_KEY_2); `bedrock secret rotate` adds a version, and the new `bedrock secret retire <env> <VARIABLE> <version>` has the application rewrite what names a version, runs the live release without it and disables it ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))
* a site answers the framework's welcome page from its registration until its first release, over HTTP/1.1 and HTTP/2 alike: a first placement names the welcome image this repository publishes (ghcr.io/impulseframework/welcome:v1) where it named Cloud Run's sample, which answered 502 at a site on the framework's server ([#6](https://github.com/impulseframework/bedrock/issues/6)) ([78923fd](https://github.com/impulseframework/bedrock/commit/78923fd96dcc08041edc9a0a8498aac089573336))
* bedrock org library add lists a new library in a root organization's placement, run in a clone of the root organization's repository: it takes the repository's name, --public, --check for each check a pull request must pass and --adopted, holds the placement to the rules a hand edit is held to, renders, writes the journal line and leaves the change for a pull request, whose merge makes the repository ([#11](https://github.com/impulseframework/bedrock/issues/11)) ([ff9a8e7](https://github.com/impulseframework/bedrock/commit/ff9a8e7d8a9bb99d663f1776c83b0fab678c6338))


### Bug Fixes

* a first placement names the welcome image by its digest, not its tag, so a service is created with the image that was published and with nothing the tag is moved to later; the workflow that publishes the image holds that digest to the registry at every run ([#9](https://github.com/impulseframework/bedrock/issues/9)) ([dbc7d4f](https://github.com/impulseframework/bedrock/commit/dbc7d4fab33763b97baedfd2d72525e950699b50))
* a rendered stack takes an identity provider's issuer as an `https` URL and refuses an `http` one at the plan ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))
* an application with a Cloud Tasks queue grants its deploy identity the queue's maintenance by its own environment's role, so its stack plans ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))
* an application's generic OpenID Connect sign-in is given its settings ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))
* bedrock upgrade in a root organization's repository applies no 0-bootstrap, a layer a root organization does not have: where the pin changes kind it says what the move does to the two triggers, asks for nothing, and after a move from a release to a commit names what brings them to the commit shape, bedrock org bootstrap again in the clone ([#6](https://github.com/impulseframework/bedrock/issues/6)) ([78923fd](https://github.com/impulseframework/bedrock/commit/78923fd96dcc08041edc9a0a8498aac089573336))
* the GitHub Apps page of bedrock org bootstrap refuses an App GitHub made under an account other than the organization, which can never be installed there, and says whose it is, where to delete it and that the browser must be signed in as an owner of the organization; the page asks for that up front ([#12](https://github.com/impulseframework/bedrock/issues/12)) ([002a3b0](https://github.com/impulseframework/bedrock/commit/002a3b0387474c923a0ecb8967f0735ddcfb2cdc))
* the operations workflow holds every input whole before it starts a build, so a version, a release, a backup, a database, an action, a table, a reason or an environment that carries a line break or the separator of the build's substitutions is refused instead of adding substitutions of its own; the pipeline refuses a build that carries two instructions or says it is both a tag's and a pull request's ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))
* the operations workflow holds what it reads from an environment's deployment records whole before it starts a build with it, so a live release, a rollback's release, a cut's backup or production's database that is not of its kind stops the job with the name of the record's object ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))
* the root organization's apply removes a larger runner the placement no longer names ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))


### Code Upgrade

* **deps:** bump the go-dependencies group across 1 directory with 6 updates ([#8](https://github.com/impulseframework/bedrock/issues/8)) ([f657999](https://github.com/impulseframework/bedrock/commit/f657999e4beb3c55bc9f83f30113d7344b967561))
* **deps:** Go 1.27.4; the Go image moves to go1.27.4, so built images carry net/http GO-2026-6859's fix ([#6](https://github.com/impulseframework/bedrock/issues/6)) ([78923fd](https://github.com/impulseframework/bedrock/commit/78923fd96dcc08041edc9a0a8498aac089573336))
* **deps:** the Go modules move to the newest versions out a week or more: secretmanager v1.24.0, go-cty v1.20.0, google.golang.org/api v0.313.0 and the golang.org/x modules ([#14](https://github.com/impulseframework/bedrock/issues/14)) ([7e633f3](https://github.com/impulseframework/bedrock/commit/7e633f3d45cd227fa4334b77daae80c30b7b9339))

## [0.1.1](https://github.com/impulseframework/bedrock/compare/v0.1.0...v0.1.1) (2026-11-10)


### Bug Fixes

* bedrock upgrade's help names bedrock's own repository as the home of a commit pin ([#4](https://github.com/impulseframework/bedrock/issues/4)) ([3681ef8](https://github.com/impulseframework/bedrock/commit/3681ef83583735535d30874be8ac9d8425c7865e))

## 0.1.0 (2026-11-10)


### Features

* bedrock, the deployment tool for applications built on the Impulse Framework ([#1](https://github.com/impulseframework/bedrock/issues/1)) ([f7764d3](https://github.com/impulseframework/bedrock/commit/f7764d3a6d459851662de2c40e8eb413fe884fb8))
