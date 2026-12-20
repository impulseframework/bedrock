// steps.go is what the Cloud Build triggers 0-bootstrap renders run (cloud-build.tf):
// the images, the scripts of the two steps that put the pinned bedrock in place, and the
// timeouts. The steps are the trigger's, so a pull request cannot change them; what they
// run is read at run time, off placement.json in the checkout, so the trigger's steps
// never hold a bedrock version: a trigger's steps lag one apply behind the repository,
// and a pull request that moves the pin already runs the new bedrock under the old
// steps. The images and the install environment are the application pipeline's
// (internal/render), restated here; a test holds the two together.

package org

import (
	"strings"

	"github.com/impulseframework/bedrock/internal/release"
)

// The images the steps run in: gcloud's (bash, curl and python3), the Go image a commit
// pin is built in, pinned at the digest the application pipeline builds with, and the
// OpenTofu image the check and the commands run in, each at the digest the application
// pipeline names.
const (
	gcloudImage   = "gcr.io/cloud-builders/gcloud@sha256:9dbfff03c99ecaf0c49f50503fac6b739495f68ad8c31b7409ce76bdf4dedfb2"
	goImage       = "cgr.dev/chainguard/go@sha256:e92407de7ac3dc24dea6a588eb0edd3eb3d11730f1adb4b9acd5bde6ed293ae8"
	openTofuImage = "ghcr.io/opentofu/opentofu@sha256:22cb52f6c5bf5c72a48a8f56d993d8df3e9462b1cdfb5db7e77143c87e8d159f"
)

// goInstallEnv is the environment go install builds a commit pin in, the application
// pipeline's: a static binary the OpenTofu image can run, the image's Go and no other,
// the caches under /tmp, the module proxy, and Go's checksum database verifying the
// module whatever the image would set.
var goInstallEnv = []string{
	"CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOFLAGS=-trimpath",
	"GOPATH=/tmp/go", "GOCACHE=/tmp/go-build", "GOMODCACHE=/tmp/go-mod",
	"GOPROXY=https://proxy.golang.org", "GOSUMDB=sum.golang.org", "GONOSUMDB=", "GOPRIVATE=", "GOINSECURE=",
}

// Where the steps leave the pinned bedrock: the home directory Cloud Build shares between
// a build's steps, the binary in it, and the note the fetch step leaves for the build
// step when the pin is a commit.
const (
	bedrockHome   = "/builder/home"
	bedrockPath   = bedrockHome + "/bedrock"
	commitPinNote = bedrockHome + "/bedrock-commit"
)

// stepsEnv is the variable 0-bootstrap's triggers set in the fetch step's environment
// to the shape of their steps (StepsShape: 2-release, 2-commit). In the release shape
// the fetch step refuses a commit pin, since no build step follows. The apply trigger
// applies 0-bootstrap, the layer that holds the triggers, in a run on the steps as they
// stand, so a pull request that moves the pin from a release to a commit runs on the
// release shape, and no run reaches the layer's apply, until 0-bootstrap is applied in
// the commit shape, which bedrock upgrade does by hand when the pin changes kind.
// 2-env's stack trigger leaves the variable unset: its build step is always there.
const stepsEnv = "BEDROCK_STEPS"

// The steps' timeouts in seconds: a release's download (three tries of a minute each,
// with room to spare), a commit pin's build, the check, a plan of every layer side by
// side, and the apply of every layer in order (1-org's projects and 2-env three times
// among them).
const (
	fetchSeconds = 300
	buildSeconds = 600
	checkSeconds = 600
	planSeconds  = 3600
	applySeconds = 7200
)

// What the fetch step's refusal of a commit pin under steps in the release shape says
// applies the commit shape. In a hosting organization it is 0-bootstrap, the layer that
// holds the triggers, which bedrock upgrade applies when it moves the pin across kinds.
// A root organization has no layer: the engine makes its triggers, and the bootstrap run
// again in a clone is its recovery by hand. Neither holds a quote or a $, which the
// script's string and Cloud Build would read.
const (
	commitShapeByHand     = "A commit pin needs the commit shape, which bedrock upgrade applies to 0-bootstrap when it moves the pin from a release to a commit; when the pin was moved without that apply, apply 0-bootstrap from this branch by hand (in 0-bootstrap: tofu init, then tofu apply, as the break-glass account) before this pull request's plan, or the merge's apply, can run"
	rootCommitShapeByHand = "A commit pin needs the commit shape, and a root organization has no layer to apply: the engine makes its triggers. Run bedrock org bootstrap again in a clone at this branch, as the break-glass account, which makes the organization as the branch's placement.json says and brings the two triggers to the commit shape, before this pull request's plan, or the merge's apply, can run"
)

// fetchScript is the FetchBedrock step's script for the organization's own triggers:
// fetchBedrockScript, with the refusal's last sentence the root organization's when the
// placement is one. A hosting organization's script is the constant, byte for byte, as
// its layers render it.
func (p *Placement) fetchScript() string {
	if !p.IsRoot() {
		return fetchBedrockScript
	}

	return strings.Replace(fetchBedrockScript, commitShapeByHand, rootCommitShapeByHand, 1)
}

// fetchBedrockScript is the FetchBedrock step, run by python3 in the gcloud image with
// the home directory, the download host and the repository's clone URL as its arguments.
// It reads the pin off placement.json in the checkout (or the placement a fourth argument
// names: an application's infrastructure/placement.json, for 2-env's stack trigger). A release: the linux/amd64 binary
// of the release is downloaded from GitHub and verified against bedrockSha256, as the
// application pipeline's first step does with curl and sha256sum. A commit pin: the
// commit must be reachable from a branch of the repository, decided with git (a
// commits-only clone of the repository's branches, no tags, then merge-base
// --is-ancestor against each head), as bedrock upgrade decides by hand; a commit no
// branch reaches, or a repository that cannot be read, stops the run, and otherwise the
// version is left in a note for the next step, which builds it. A commit pin under steps
// in the release shape (stepsEnv ends in -release) is refused before the branches are
// read, since no step follows to build it, and the refusal says what applies the commit
// shape (commitShapeByHand; a root organization's triggers carry its own sentence,
// fetchScript). No pin: the run stops here and says what records one; a pin that is not a
// version's shape stops it too, before the version goes into the download's address,
// since the placement read is a pull request's. The script holds no $, which Cloud Build
// would read as a substitution.
const fetchBedrockScript = `import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import time
import urllib.request

home, host, repository = sys.argv[1], sys.argv[2], sys.argv[3]
placement_path = sys.argv[4] if len(sys.argv) > 4 else "placement.json"
steps = os.environ.get("` + stepsEnv + `", "")
with open(placement_path, encoding="utf-8") as f:
    placement = json.load(f)
version = placement.get("bedrockVersion", "")
digest = placement.get("bedrockSha256", "")
if not version:
    sys.exit(placement_path + " pins no bedrock (bedrockVersion): run bedrock upgrade in this repository, which records the pin and renders, and commit what it changed")
if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)*", version):
    sys.exit(placement_path + " pins bedrock " + version + ", which is neither a release nor a commit pin: the version goes into the address the release is downloaded from, so nothing else is taken; bedrock upgrade records the pin")
if re.search(r"[-.][0-9]{14}-[0-9a-f]{12}\Z", version):
    if steps.endswith("-` + ReleaseKind + `"):
        sys.exit(placement_path + " pins bedrock " + version + ", a commit pin, and this trigger's steps are in the release shape (" + steps + "): this step downloads a release, and no step follows to build a commit. ` + commitShapeByHand + `")
    commit = version[-12:]
    branches = tempfile.mkdtemp(prefix="bedrock-branches-")
    cloned = subprocess.run(["git", "clone", "--quiet", "--bare", "--no-tags", "--filter=tree:0", repository, branches], capture_output=True, text=True, check=False)
    if cloned.returncode != 0:
        sys.exit("could not read the branches of " + repository + " to check the commit pin " + version + " against: " + cloned.stderr.strip())
    heads = subprocess.run(["git", "-C", branches, "for-each-ref", "--format=%(refname)", "refs/heads/"], capture_output=True, text=True, check=False)
    if heads.returncode != 0:
        sys.exit("could not list the branches of " + repository + " to check the commit pin " + version + " against: " + heads.stderr.strip())
    on = ""
    for head in heads.stdout.split():
        if subprocess.run(["git", "-C", branches, "merge-base", "--is-ancestor", commit, head], capture_output=True, check=False).returncode == 0:
            on = head[len("refs/heads/"):]
            break
    if not on:
        sys.exit("bedrock " + version + " pins commit " + commit + ", which no branch of " + repository + " reaches: the triggers build only a commit on a branch of github.com/` + release.Repository + `, as bedrock upgrade accepts; move the pin to one, or to a release")
    with open(home + "/bedrock-commit", "w", encoding="utf-8") as f:
        f.write(version)
    print("bedrock " + version + " is a commit pin on " + on + ": the next step builds it with go install")
    sys.exit(0)
if not re.fullmatch(r"[0-9a-f]{64}", digest):
    sys.exit(placement_path + " pins bedrock " + version + " without the checksum of its linux/amd64 binary (bedrockSha256): bedrock upgrade " + version + " records it from the release's checksums.txt")
url = host + "/` + release.Repository + `/releases/download/" + version + "/` + release.Name + `-` + release.PipelineOS + `-` + release.PipelineArch + `"
data = None
for attempt in range(3):
    try:
        with urllib.request.urlopen(url, timeout=60) as response:
            data = response.read()
        break
    except OSError as err:
        print("attempt " + str(attempt + 1) + " of 3 to download " + url + " failed: " + str(err))
        time.sleep(10)
if data is None:
    sys.exit("could not download " + url)
if hashlib.sha256(data).hexdigest() != digest:
    sys.exit(url + " does not match bedrockSha256 in " + placement_path + ": the file downloaded is not the release's binary")
with open(home + "/bedrock", "wb") as f:
    f.write(data)
os.chmod(home + "/bedrock", 0o755)
os.execv(home + "/bedrock", [home + "/bedrock", "--version"])
`

// buildBedrockScript is the BuildBedrock step, run by sh in the Go image: it builds the
// commit pin the fetch step noted, with go install into the home directory, where Go's
// checksum database verifies the module; with a release pin it has nothing to do. The $
// is doubled for Cloud Build, which reads a single one as a substitution.
const buildBedrockScript = `set -eu
if [ ! -f ` + commitPinNote + ` ]; then
  echo "a release pin: nothing to build"
  exit 0
fi
go install -ldflags="-s -w" ` + release.Module + `@"$$(cat ` + commitPinNote + `)"
` + bedrockPath + ` --version
`

// stepScript indents a step's script for an HCL heredoc at the depth of a locals block.
func stepScript(script string) string {
	lines := strings.Split(strings.TrimRight(script, "\n"), "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = "    " + line
		}
	}

	return strings.Join(lines, "\n")
}

// TriggerStep is one step of the triggers' builds, as the root organization's apply
// makes a trigger from it and as 0-bootstrap's render writes it (cloud-build.tf).
type TriggerStep struct {
	ID             string
	Image          string
	Entrypoint     string
	Args           []string
	Env            []string
	TimeoutSeconds int
}

// The two commands the triggers end in, and the environment they read the build from.
const (
	PlanCommand  = "plan"
	ApplyCommand = "apply"
)

// runEnv is the environment the plan and apply steps read their build from.
var runEnv = []string{"BUILD_ID=$BUILD_ID", "PROJECT_ID=$PROJECT_ID", "LOCATION=$LOCATION"}

// TriggerSteps are the steps of the trigger that ends in the command (plan or apply):
// FetchBedrock, which puts the pinned bedrock in place from placement.json at run time
// (and BuildBedrock after it for a commit pin), Check, and the command's own step.
func (p *Placement) TriggerSteps(command string) []TriggerStep {
	steps := []TriggerStep{{
		ID: "FetchBedrock", Image: gcloudImage, Entrypoint: "python3",
		Args:           []string{"-c", p.fetchScript(), bedrockHome, "https://github.com", release.CloneURL()},
		Env:            []string{stepsEnv + "=" + StepsShape(p)},
		TimeoutSeconds: fetchSeconds,
	}}
	if release.IsCommitPin(p.BedrockVersion) {
		steps = append(steps, TriggerStep{
			ID: "BuildBedrock", Image: goImage, Entrypoint: "sh", Args: []string{"-c", buildBedrockScript},
			Env: append([]string{"GOBIN=" + bedrockHome}, goInstallEnv...), TimeoutSeconds: buildSeconds,
		})
	}
	steps = append(steps, TriggerStep{ID: "Check", Image: openTofuImage, Entrypoint: bedrockPath, Args: []string{"org", "check"}, Env: []string{}, TimeoutSeconds: checkSeconds})
	seconds := planSeconds
	if command == ApplyCommand {
		seconds = applySeconds
	}

	return append(steps, TriggerStep{ID: commandStepID(command), Image: openTofuImage, Entrypoint: bedrockPath, Args: []string{"org", command}, Env: runEnv, TimeoutSeconds: seconds})
}

// commandStepID names the last step after its command (Plan, Apply).
func commandStepID(command string) string {
	return strings.ToUpper(command[:1]) + command[1:]
}

// TriggerBuildTimeoutSeconds is the whole build's timeout for the trigger that ends in
// the command: the sum of its steps' timeouts.
func (p *Placement) TriggerBuildTimeoutSeconds(command string) int {
	total := 0
	for _, step := range p.TriggerSteps(command) {
		total += step.TimeoutSeconds
	}
	if !release.IsCommitPin(p.BedrockVersion) {
		total += buildSeconds
	}

	return total
}

// TriggerSubstitutions are the substitutions both triggers carry: the shape of their
// steps, which bedrock org plan and apply compare with their own; a hosting
// organization's triggers add _LAYER and _ENVIRONMENT (cloud-build.tf).
func (p *Placement) TriggerSubstitutions() map[string]string {
	return map[string]string{"_BEDROCK_STEPS": StepsShape(p)}
}
