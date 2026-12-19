#!/usr/bin/env bash
# Makes two applications with the impulse on the path and runs bedrock render, bedrock check
# and bedrock migration check in each with the bedrock on the path: the application impulse
# new makes with no option, and one with file storage and two sites, since bedrock reads the
# flat layout and the sites layout apart. Every command must exit 0; the first that does not
# stops the run with its status, its own output saying why. After each render the rendered
# locals.tf must say that the migrate command reads the core and data levels
# (migrate_reads).
#
# The new application workflow (.github/workflows/new-application.yml) runs it with bedrock
# built from the commit and the released impulse at the version this module's go.mod
# requires (README.md, "Development").
#
# usage: new-application.sh <directory>
#
# The directory is new or empty, and outside any repository: impulse new makes each
# application a repository of its own, with a first commit, so git needs an identity
# (GIT_AUTHOR_NAME and the like). impulse, bedrock, go, bun and git are on the path, the Go
# module proxy answers, and a container can start: the generators impulse new runs for the
# file storage and the sites start the Spanner emulator in one.
set -euo pipefail

work=${1:?usage: new-application.sh <directory>}
mkdir -p "$work"
work=$(cd "$work" && pwd)

# migrate_reads is the line of the rendered locals.tf that says which configuration levels
# bedrock read for the migrate command. impulse new writes a command that opens the data
# level (Open: config.NewDataConfiguration), so in both applications bedrock reads core and
# data. A release of impulse that writes another Open can change what bedrock reads, and
# with it the secrets the pipeline hands the migrate command, while every command here
# still exits 0: then this line is missing, the run stops, and the words are changed here
# once the new Open has been read. It shows a reading that changed, not a level an Open
# builds through a function it calls, which bedrock does not look inside.
migrate_reads='# cmd/deployment/migrate reads core and data and nothing above them'

# reads runs bedrock render, holds the rendered stack to the levels the migrate command
# reads, and runs bedrock check and bedrock migration check, in the application's
# directory.
reads() {
	local app=$1
	echo "== bedrock render in $app"
	(cd "$app" && bedrock render)
	echo "== the levels bedrock read for the migrate command of $app"
	if ! grep -F -- "$migrate_reads" "$app/infrastructure/locals.tf"; then
		echo "$app/infrastructure/locals.tf does not say: $migrate_reads" >&2
		exit 1
	fi
	echo "== bedrock check in $app"
	(cd "$app" && bedrock check)
	echo "== bedrock migration check in $app"
	(cd "$app" && bedrock migration check)
}

# The application impulse new makes with no option: one site, the flat layout.
impulse new "$work/plain" --module github.com/example/plain --auth staff
mkdir -p "$work/plain/infrastructure"
# A made-up placement: the prefix, the domains, the bucket and the projects are made up. So
# is the bedrockVersion pin and its digest: a bedrock built from a checkout renders any pin.
cat > "$work/plain/infrastructure/placement.json" <<'EOF'
{
  "prefix": "demo",
  "code": "plain",
  "environments": ["tst"],
  "productionEnvironment": "prd",
  "regions": [
    {"name": "us-central1", "code": "uc1"},
    {"name": "us-west3", "code": "uw3"}
  ],
  "appsDomain": "apps.example.com",
  "hostedDomain": "example.com",
  "stateBucket": "demo-boot-gbl-state-0000",
  "placeholderImage": "ghcr.io/impulseframework/welcome@sha256:2d292c5d0ef6a47b8bbe2457288f5a0aed7588d8abf394ef08a07f5df55634cf",
  "defaultBranch": "master",
  "repository": "plain",
  "releaseApp": "demo-release",
  "bedrockVersion": "v0.3.1",
  "bedrockSha256": "0000000000000000000000000000000000000000000000000000000000000000",
  "seed": ["tst"],
  "projects": {
    "tst": {"id": "demo-tst-gbl-core-0000", "number": "123456789012"}
  }
}
EOF
reads "$work/plain"

# The application with file storage and two sites: the sites layout, placed in three
# environments.
impulse new "$work/sites" --module github.com/example/sites --auth staff --files --site console --site portal
mkdir -p "$work/sites/infrastructure"
# Made up as the first one's is, the bedrockVersion pin among it: a bedrock built from a
# checkout renders any pin.
cat > "$work/sites/infrastructure/placement.json" <<'EOF'
{
  "prefix": "demo",
  "code": "sites",
  "environments": ["tst", "stg", "prd"],
  "productionEnvironment": "prd",
  "regions": [
    {"name": "us-central1", "code": "uc1"},
    {"name": "us-west3", "code": "uw3"}
  ],
  "appsDomain": "apps.example.com",
  "hostedDomain": "example.com",
  "stateBucket": "demo-boot-gbl-state-0000",
  "placeholderImage": "ghcr.io/impulseframework/welcome@sha256:2d292c5d0ef6a47b8bbe2457288f5a0aed7588d8abf394ef08a07f5df55634cf",
  "defaultBranch": "master",
  "repository": "sites",
  "releaseApp": "demo-release",
  "bedrockVersion": "v0.3.1",
  "bedrockSha256": "0000000000000000000000000000000000000000000000000000000000000000",
  "seed": ["tst"],
  "maintenance": {"prd": "anytime"},
  "projects": {
    "tst": {"id": "demo-tst-gbl-core-0000", "number": "123456789012"},
    "stg": {"id": "demo-stg-gbl-core-0000", "number": "123456789013"},
    "prd": {"id": "demo-prd-gbl-core-0000", "number": "123456789014"}
  }
}
EOF
reads "$work/sites"

echo "== both applications rendered, checked and their migrations checked"
