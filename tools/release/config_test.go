package release_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func repoPath(parts ...string) string {
	return filepath.Join(append([]string{"..", ".."}, parts...)...)
}

func loadYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return doc
}

func modulePath(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(repoPath("go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(rest)
		}
	}
	t.Fatalf("go.mod has no module line")
	return ""
}

func asMap(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s must be a mapping, got %T", what, v)
	}
	return m
}

// onlyEntry returns the list under key, requiring exactly one mapping entry.
func onlyEntry(t *testing.T, doc map[string]any, key string) map[string]any {
	t.Helper()
	list, ok := doc[key].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("%s must be a list with exactly one entry, got %v", key, doc[key])
	}
	return asMap(t, list[0], key+"[0]")
}

// entryByID returns the mapping entry under key whose id is id.
func entryByID(t *testing.T, doc map[string]any, key, id string) map[string]any {
	t.Helper()
	list, _ := doc[key].([]any)
	for i, e := range list {
		m := asMap(t, e, fmt.Sprintf("%s[%d]", key, i))
		if m["id"] == id {
			return m
		}
	}
	t.Fatalf("%s has no entry with id %q, got %v", key, id, doc[key])
	return nil
}

func strList(t *testing.T, v any, what string) []string {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("%s must be a list, got %T", what, v)
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("%s must hold strings, got %T", what, item)
		}
		out = append(out, s)
	}
	return out
}

func sameSet(t *testing.T, v any, what string, want ...string) {
	t.Helper()
	got := strList(t, v, what)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s must be exactly %v, got %v", what, want, got)
	}
}

func TestGoreleaserContract(t *testing.T) {
	doc := loadYAML(t, repoPath(".goreleaser.yaml"))

	if doc["version"] != 2 {
		t.Errorf("version must be 2, got %v", doc["version"])
	}
	if doc["project_name"] != "agent-config" {
		t.Errorf("project_name must be agent-config (archive names depend on it), got %v", doc["project_name"])
	}

	builds, _ := doc["builds"].([]any)
	if len(builds) != 2 {
		t.Fatalf("builds must have exactly 2 entries (agi, agi-hook-shim), got %v", doc["builds"])
	}
	build := entryByID(t, doc, "builds", "agi")
	if build["main"] != "./cmd/agi" {
		t.Errorf("build main must be ./cmd/agi, got %v", build["main"])
	}
	if build["binary"] != "agi" {
		t.Errorf("build binary must be agi, got %v", build["binary"])
	}
	sameSet(t, build["goos"], "build goos", "linux", "darwin", "windows")
	sameSet(t, build["goarch"], "build goarch", "amd64", "arm64")
	if !slices.Contains(strList(t, build["env"], "build env"), "CGO_ENABLED=0") {
		t.Errorf("build env must contain CGO_ENABLED=0 for static binaries, got %v", build["env"])
	}
	wantFlag := "-X " + modulePath(t) + "/internal/version.Version={{ .Version }}"
	hasFlag := false
	for _, f := range strList(t, build["ldflags"], "build ldflags") {
		hasFlag = hasFlag || strings.Contains(f, wantFlag)
	}
	if !hasFlag {
		t.Errorf("build ldflags must stamp the version with %q, got %v", wantFlag, build["ldflags"])
	}

	shim := entryByID(t, doc, "builds", "agi-hook-shim")
	if shim["main"] != "./cmd/agi-hook-shim" {
		t.Errorf("shim build main must be ./cmd/agi-hook-shim, got %v", shim["main"])
	}
	if shim["binary"] != "agi-hook-shim" {
		t.Errorf("shim build binary must be agi-hook-shim, got %v", shim["binary"])
	}
	// goos is windows only, so the linux and darwin tar.gz archives never
	// contain the launcher.
	sameSet(t, shim["goos"], "shim build goos", "windows")
	sameSet(t, shim["goarch"], "shim build goarch", "amd64", "arm64")
	if !slices.Contains(strList(t, shim["env"], "shim build env"), "CGO_ENABLED=0") {
		t.Errorf("shim build env must contain CGO_ENABLED=0, got %v", shim["env"])
	}

	archive := onlyEntry(t, doc, "archives")
	if archive["name_template"] != "{{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}" {
		t.Errorf("archive name_template breaks the documented archive names, got %v", archive["name_template"])
	}
	if !reflect.DeepEqual(strList(t, archive["formats"], "archive formats"), []string{"tar.gz"}) {
		t.Errorf("archive formats must be [tar.gz], got %v", archive["formats"])
	}
	zipForWindows := false
	overrides, _ := archive["format_overrides"].([]any)
	for _, o := range overrides {
		m := asMap(t, o, "format_overrides entry")
		if m["goos"] == "windows" && reflect.DeepEqual(strList(t, m["formats"], "format_overrides formats"), []string{"zip"}) {
			zipForWindows = true
		}
	}
	if !zipForWindows {
		t.Errorf("archives must use zip for windows via format_overrides, got %v", archive["format_overrides"])
	}
	sameSet(t, archive["ids"], "archive ids (the Windows zip must ship the launcher)", "agi", "agi-hook-shim")
	// The zips hold two binaries and the tarballs one; GoReleaser refuses that without this.
	if archive["allow_different_binary_count"] != true {
		t.Errorf("archive allow_different_binary_count must be true (only the Windows zips ship agi-hook-shim), got %v", archive["allow_different_binary_count"])
	}
	if wrap, ok := archive["wrap_in_directory"]; ok && wrap != false {
		t.Errorf("wrap_in_directory must be absent or false, got %v", wrap)
	}

	checksum := asMap(t, doc["checksum"], "checksum")
	if checksum["name_template"] != "checksums.txt" {
		t.Errorf("checksum name_template must be checksums.txt, got %v", checksum["name_template"])
	}

	release := asMap(t, doc["release"], "release")
	if release["prerelease"] != "auto" {
		t.Errorf(`release.prerelease must be "auto" so semver pre-release tags publish pre-releases, got %v`, release["prerelease"])
	}
	if _, ok := release["github"]; ok {
		t.Errorf("release must not set github: the release repo is the workflow repo, read from the git remote")
	}

	for _, key := range []string{"homebrew_casks", "brews", "aurs", "aur_sources", "scoops", "nix", "winget", "krews", "chocolateys", "snapcrafts"} {
		v, ok := doc[key]
		if !ok {
			continue
		}
		list, ok := v.([]any)
		if !ok {
			t.Errorf("%s must be a list, got %T", key, v)
			continue
		}
		for i, e := range list {
			if m, ok := e.(map[string]any); !ok || m["skip_upload"] != "auto" {
				t.Errorf(`%s[%d] must set skip_upload: auto so pre-releases never reach package managers, got %v`, key, i, e)
			}
		}
	}
}

// homelabLabels are the runner labels of the self-hosted homelab LXC runner
// (docs/ci.md). Jobs with automatic triggers run there or on a hosted runner.
var homelabLabels = []string{"self-hosted", "Linux", "X64", "homelab-lxc"}

// hostedLabels are the GitHub-hosted runner labels, free now that the repo is
// public. Jobs with automatic triggers may run on them or on homelabLabels.
var hostedLabels = []string{"ubuntu-latest", "macos-latest"}

// matrixOS is the runs-on expression that takes its label from strategy.matrix.os.
const matrixOS = "${{ matrix.os }}"

// releaseLabel is the only label of the dedicated release runner (docs/ci.md).
// It is registered with --no-default-labels, so release.yml jobs must use
// exactly this one label, and no other workflow may name it.
const releaseLabel = "homelab-release"

// workflowTriggers returns the top-level on mapping of a workflow.
func workflowTriggers(t *testing.T, file string) map[string]any {
	t.Helper()
	doc := loadYAML(t, repoPath(".github", "workflows", file))
	var on any
	for _, k := range []any{"on", true} {
		if v, ok := doc[toKey(k)]; ok {
			on = v
		}
	}
	triggers, ok := on.(map[string]any)
	if !ok {
		t.Fatalf("%s on must be a mapping, got %T (%v)", file, on, on)
	}
	return triggers
}

// workflowJobs returns the jobs mapping of a workflow, failing when it is empty.
func workflowJobs(t *testing.T, file string) map[string]any {
	t.Helper()
	doc := loadYAML(t, repoPath(".github", "workflows", file))
	jobs, ok := doc["jobs"].(map[string]any)
	if !ok || len(jobs) == 0 {
		t.Fatalf("%s has no jobs", file)
	}
	return jobs
}

// runsOnLabels returns a job's runs-on labels: a string is one label, a
// sequence its items, and a mapping (runs-on group/labels) its labels.
func runsOnLabels(job map[string]any) []string {
	var labels []string
	var add func(v any)
	add = func(v any) {
		switch x := v.(type) {
		case nil:
		case []any:
			for _, l := range x {
				add(l)
			}
		case map[string]any:
			add(x["labels"])
		default:
			labels = append(labels, fmt.Sprint(x))
		}
	}
	add(job["runs-on"])
	return labels
}

// onHomelab reports whether a job runs on exactly the homelab runner labels.
func onHomelab(job map[string]any) bool {
	if _, ok := job["runs-on"].([]any); !ok {
		return false
	}
	return slices.Equal(runsOnLabels(job), homelabLabels)
}

// assertHomelab fails unless the job runs on exactly the homelab runner labels.
func assertHomelab(t *testing.T, file, name string, job map[string]any) {
	t.Helper()
	if !onHomelab(job) {
		t.Errorf("%s job %s runs-on must be exactly %v, got %v", file, name, homelabLabels, job["runs-on"])
	}
}

// onHosted reports whether a job runs on exactly one GitHub-hosted label:
// the literal label (a string or a one-item list), or runs-on set to
// ${{ matrix.os }} with every value of a non-empty strategy.matrix.os list in
// hostedLabels. Any other form is false.
func onHosted(job map[string]any) bool {
	runsOn := job["runs-on"]
	if list, ok := runsOn.([]any); ok {
		if len(list) != 1 {
			return false
		}
		runsOn = list[0]
	}
	label, ok := runsOn.(string)
	if !ok {
		return false
	}
	if label != matrixOS {
		return slices.Contains(hostedLabels, label)
	}
	strategy, _ := job["strategy"].(map[string]any)
	matrix, _ := strategy["matrix"].(map[string]any)
	values, _ := matrix["os"].([]any)
	if len(values) == 0 {
		return false
	}
	if _, ok := matrix["include"]; ok {
		// include can add an os value outside the vetted list.
		return false
	}
	for _, v := range values {
		if s, ok := v.(string); !ok || !slices.Contains(hostedLabels, s) {
			return false
		}
	}
	return true
}

// onLabel reports whether a job runs on exactly one literal runner label: a
// string or a one-item list equal to label. A matrix expression is false.
func onLabel(job map[string]any, label string) bool {
	runsOn := job["runs-on"]
	if list, ok := runsOn.([]any); ok {
		if len(list) != 1 {
			return false
		}
		runsOn = list[0]
	}
	got, ok := runsOn.(string)
	return ok && got == label
}

// onAllowedRunner reports whether a job runs on the homelab runner or a
// GitHub-hosted one.
func onAllowedRunner(job map[string]any) bool {
	return onHomelab(job) || onHosted(job)
}

// toKey maps the defensive bool key (YAML 1.1 reads a bare "on" as true) to
// the string form decoded into map[string]any.
func toKey(k any) string {
	if b, ok := k.(bool); ok && b {
		return "true"
	}
	return k.(string)
}

func TestWorkflowsAllowed(t *testing.T) {
	entries, err := os.ReadDir(repoPath(".github", "workflows"))
	if err != nil {
		t.Fatalf("read workflows dir: %v", err)
	}
	hasRelease := false
	for _, e := range entries {
		switch name := e.Name(); name {
		case "release.yml":
			hasRelease = true
		case "snapshot.yml", "install.yml", "packages.yml", "handoff.yml", "cutover.yml", "parity.yml", "ci.yml":
		case "golden-pin.yml":
			t.Errorf("%s was removed and must stay removed", name)
		default:
			t.Errorf("workflows dir may hold only ci.yml, release.yml, snapshot.yml, install.yml, packages.yml, handoff.yml, cutover.yml and parity.yml, found %s", name)
		}
	}
	if !hasRelease {
		t.Errorf("workflows dir must contain release.yml")
	}
}

// TestCIWorkflowSelfHosted pins ci.yml to the homelab runner: it runs on
// every pull request and push to main, so every job but windows must run on
// the self-hosted Linux runner and the main test run does not depend on hosted
// capacity. The windows job is pinned by TestCIWorkflowWindowsJob.
func TestCIWorkflowSelfHosted(t *testing.T) {
	triggers := workflowTriggers(t, "ci.yml")
	for _, want := range []string{"pull_request", "push", "workflow_dispatch"} {
		if _, ok := triggers[want]; !ok {
			t.Errorf("ci.yml must trigger on %s, got %v", want, triggers)
		}
	}
	jobs := workflowJobs(t, "ci.yml")
	names := make([]string, 0, len(jobs))
	for name, j := range jobs {
		names = append(names, name)
		if name == "windows" {
			continue
		}
		job, _ := j.(map[string]any)
		assertHomelab(t, "ci.yml", name, job)
	}
	slices.Sort(names)
	if want := []string{"test", "windows"}; !slices.Equal(names, want) {
		t.Errorf("ci.yml must have exactly the jobs %v, got %v", want, names)
	}
}

// assertMatrixBothOS fails unless job runs on the matrix os and its
// strategy.matrix.os is exactly ubuntu-latest and macos-latest.
func assertMatrixBothOS(t *testing.T, file, name string, job map[string]any) {
	t.Helper()
	if job["runs-on"] != matrixOS {
		t.Errorf("%s job %s runs-on must be %s, got %v", file, name, matrixOS, job["runs-on"])
	}
	strategy, _ := job["strategy"].(map[string]any)
	matrix, _ := strategy["matrix"].(map[string]any)
	var gotOS []string
	values, _ := matrix["os"].([]any)
	for _, v := range values {
		s, _ := v.(string)
		gotOS = append(gotOS, s)
	}
	slices.Sort(gotOS)
	if want := []string{"macos-latest", "ubuntu-latest"}; !slices.Equal(gotOS, want) {
		t.Errorf("%s job %s strategy.matrix.os must be exactly %v, got %v", file, name, want, gotOS)
	}
}

// TestPRWorkflowRunners pins the runners of snapshot.yml, install.yml,
// packages.yml, handoff.yml, cutover.yml and parity.yml: all six run on pull
// requests and by hand, snapshot.yml and the Linux snapshot run on the homelab
// runner, the macOS snapshot and the Homebrew job run on macos-latest (the
// snapshot on pull requests too), the AUR job runs the container test on
// ubuntu-latest over a snapshot build, the published pre-release check stays
// dispatch-only over ubuntu-latest and macos-latest, the hand-off takeover job
// runs the ./tests/install/handoff/ test with -handoff on both hosted labels,
// the cutover rehearsal job runs scripts/cutover/merge-rehearsal.sh on both
// hosted labels, the parity go-test job runs go test ./... on both hosted
// labels, the packages.yml scoop job runs the ./tests/packages/scoop/ test with
// -scoop-install over a snapshot build on exactly windows-latest, the handoff.yml
// takeover-windows job runs tests/install-windows/handoff.ps1 on exactly
// windows-latest, and every other job runs on the homelab runner or a
// GitHub-hosted one. windows-latest is allowed only for that scoop job, the
// install.yml snapshot-windows job, the handoff.yml takeover-windows job and the
// ci.yml windows job (TestCIWorkflowWindowsJob).
func TestPRWorkflowRunners(t *testing.T) {
	for _, file := range []string{"snapshot.yml", "install.yml", "packages.yml", "handoff.yml", "cutover.yml", "parity.yml"} {
		triggers := workflowTriggers(t, file)
		got := make([]string, 0, len(triggers))
		for k := range triggers {
			got = append(got, k)
		}
		slices.Sort(got)
		if want := []string{"pull_request", "workflow_dispatch"}; !slices.Equal(got, want) {
			t.Errorf("%s triggers must be exactly %v, got %v", file, want, got)
		}
	}

	for name, j := range workflowJobs(t, "snapshot.yml") {
		job, _ := j.(map[string]any)
		assertHomelab(t, "snapshot.yml", name, job)
	}

	install := workflowJobs(t, "install.yml")
	linux, ok := install["snapshot-linux"].(map[string]any)
	if !ok {
		t.Fatalf("install.yml must have a snapshot-linux job")
	}
	assertHomelab(t, "install.yml", "snapshot-linux", linux)

	// The macOS coverage must not be deleted silently.
	packagesJobs := workflowJobs(t, "packages.yml")
	homebrew, ok := packagesJobs["homebrew"].(map[string]any)
	if !ok {
		t.Errorf("packages.yml must have a homebrew job")
	} else if !onLabel(homebrew, "macos-latest") {
		t.Errorf("packages.yml job homebrew runs-on must be exactly macos-latest, got %v", homebrew["runs-on"])
	}

	aur, ok := packagesJobs["aur"].(map[string]any)
	if !ok {
		t.Errorf("packages.yml must have an aur job")
	} else {
		if !onLabel(aur, "ubuntu-latest") {
			t.Errorf("packages.yml job aur runs-on must be exactly ubuntu-latest, got %v", aur["runs-on"])
		}
		var test, snapshot bool
		steps, _ := aur["steps"].([]any)
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			uses, _ := step["uses"].(string)
			if strings.Contains(run, "./tests/packages/aur/") && strings.Contains(run, "-aur-container") {
				test = true
			}
			if strings.HasPrefix(uses, "goreleaser/goreleaser-action@") {
				with, _ := step["with"].(map[string]any)
				if args, _ := with["args"].(string); strings.Contains(args, "--snapshot") {
					snapshot = true
				}
			}
		}
		if !test {
			t.Errorf("packages.yml job aur must run ./tests/packages/aur/ with -aur-container")
		}
		if !snapshot {
			t.Errorf("packages.yml job aur must build with a goreleaser-action step whose args contain --snapshot")
		}
	}

	scoop, ok := packagesJobs["scoop"].(map[string]any)
	if !ok {
		t.Errorf("packages.yml must have a scoop job")
	} else {
		if !onLabel(scoop, "windows-latest") {
			t.Errorf("packages.yml job scoop runs-on must be exactly windows-latest, got %v", scoop["runs-on"])
		}
		var test, snapshot bool
		steps, _ := scoop["steps"].([]any)
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			uses, _ := step["uses"].(string)
			if strings.Contains(run, "./tests/packages/scoop/") && strings.Contains(run, "-scoop-install") {
				test = true
			}
			if strings.HasPrefix(uses, "goreleaser/goreleaser-action@") {
				with, _ := step["with"].(map[string]any)
				if args, _ := with["args"].(string); strings.Contains(args, "--snapshot") {
					snapshot = true
				}
			}
		}
		if !test {
			t.Errorf("packages.yml job scoop must run ./tests/packages/scoop/ with -scoop-install")
		}
		if !snapshot {
			t.Errorf("packages.yml job scoop must build with a goreleaser-action step whose args contain --snapshot")
		}
	}

	macos, ok := install["snapshot-macos"].(map[string]any)
	if !ok {
		t.Errorf("install.yml must have a snapshot-macos job")
	} else {
		if !onLabel(macos, "macos-latest") {
			t.Errorf("install.yml job snapshot-macos runs-on must be exactly macos-latest, got %v", macos["runs-on"])
		}
		// Both snapshot jobs share one condition, which runs them on pull
		// requests and on a dispatch with source=snapshot.
		const snapshotIf = "github.event_name == 'pull_request' || inputs.source == 'snapshot'"
		for name, job := range map[string]map[string]any{"snapshot-linux": linux, "snapshot-macos": macos} {
			if cond, _ := job["if"].(string); strings.TrimSpace(cond) != snapshotIf {
				t.Errorf("install.yml job %s if must be %q so it runs on pull requests, got %q", name, snapshotIf, cond)
			}
		}
	}

	// snapshot-windows is the one install.yml job allowed on windows-latest: it
	// tests install.ps1 with unit.ps1 and e2e.ps1 under both PowerShell editions.
	winSnap, ok := install["snapshot-windows"].(map[string]any)
	if !ok {
		t.Errorf("install.yml must have a snapshot-windows job")
	} else {
		if !onLabel(winSnap, windowsLabel) {
			t.Errorf("install.yml job snapshot-windows runs-on must be exactly %s, got %v", windowsLabel, winSnap["runs-on"])
		}
		const snapshotIf = "github.event_name == 'pull_request' || inputs.source == 'snapshot'"
		if cond, _ := winSnap["if"].(string); strings.TrimSpace(cond) != snapshotIf {
			t.Errorf("install.yml job snapshot-windows if must be %q so it runs on pull requests, got %q", snapshotIf, cond)
		}
		defaults, _ := winSnap["defaults"].(map[string]any)
		defRun, _ := defaults["run"].(map[string]any)
		defShell, _ := defRun["shell"].(string)
		if defShell != "pwsh" {
			t.Errorf("install.yml job snapshot-windows defaults.run.shell must be pwsh, got %q", defShell)
		}
		steps, _ := winSnap["steps"].([]any)
		for _, script := range []string{"tests/install-windows/unit.ps1", "tests/install-windows/e2e.ps1"} {
			var underPwsh, underPowershell bool
			for _, s := range steps {
				step, _ := s.(map[string]any)
				run, _ := step["run"].(string)
				if !strings.Contains(run, script) {
					continue
				}
				switch stepShell, _ := step["shell"].(string); stepShell {
				case "powershell":
					if strings.Contains(run, "powershell -NoProfile") {
						underPowershell = true
					}
				case "", "pwsh":
					underPwsh = true
				}
			}
			if !underPwsh {
				t.Errorf("install.yml job snapshot-windows must run %s under pwsh", script)
			}
			if !underPowershell {
				t.Errorf("install.yml job snapshot-windows must run %s under powershell (shell: powershell)", script)
			}
		}
	}

	pre, ok := install["published-pre"].(map[string]any)
	if !ok {
		t.Errorf("install.yml must have a published-pre job")
	} else {
		cond, _ := pre["if"].(string)
		if !strings.Contains(cond, "workflow_dispatch") || strings.Contains(cond, "pull_request") {
			t.Errorf("install.yml job published-pre if must contain workflow_dispatch and not pull_request, got %q", cond)
		}
		if pre["runs-on"] != matrixOS {
			t.Errorf("install.yml job published-pre runs-on must be %s, got %v", matrixOS, pre["runs-on"])
		}
		strategy, _ := pre["strategy"].(map[string]any)
		matrix, _ := strategy["matrix"].(map[string]any)
		var gotOS []string
		values, _ := matrix["os"].([]any)
		for _, v := range values {
			s, _ := v.(string)
			gotOS = append(gotOS, s)
		}
		slices.Sort(gotOS)
		if want := []string{"macos-latest", "ubuntu-latest"}; !slices.Equal(gotOS, want) {
			t.Errorf("install.yml job published-pre strategy.matrix.os must be exactly %v, got %v", want, gotOS)
		}
	}

	handoffJobs := workflowJobs(t, "handoff.yml")
	takeover, ok := handoffJobs["takeover"].(map[string]any)
	if !ok {
		t.Errorf("handoff.yml must have a takeover job")
	} else {
		if takeover["runs-on"] != matrixOS {
			t.Errorf("handoff.yml job takeover runs-on must be %s, got %v", matrixOS, takeover["runs-on"])
		}
		strategy, _ := takeover["strategy"].(map[string]any)
		matrix, _ := strategy["matrix"].(map[string]any)
		var gotOS []string
		values, _ := matrix["os"].([]any)
		for _, v := range values {
			s, _ := v.(string)
			gotOS = append(gotOS, s)
		}
		slices.Sort(gotOS)
		if want := []string{"macos-latest", "ubuntu-latest"}; !slices.Equal(gotOS, want) {
			t.Errorf("handoff.yml job takeover strategy.matrix.os must be exactly %v, got %v", want, gotOS)
		}
		var test bool
		steps, _ := takeover["steps"].([]any)
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			if strings.Contains(run, "./tests/install/handoff/") && strings.Contains(run, "-handoff") {
				test = true
			}
		}
		if !test {
			t.Errorf("handoff.yml job takeover must run ./tests/install/handoff/ with -handoff")
		}
	}

	// takeover-windows is the one handoff.yml job allowed on windows-latest: it
	// runs tests/install-windows/handoff.ps1, the install.ps1 hand-off.
	takeoverWin, ok := handoffJobs["takeover-windows"].(map[string]any)
	if !ok {
		t.Errorf("handoff.yml must have a takeover-windows job")
	} else {
		if !onLabel(takeoverWin, windowsLabel) {
			t.Errorf("handoff.yml job takeover-windows runs-on must be exactly %s, got %v", windowsLabel, takeoverWin["runs-on"])
		}
		var test bool
		steps, _ := takeoverWin["steps"].([]any)
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			if strings.Contains(run, "tests/install-windows/handoff.ps1") {
				test = true
			}
		}
		if !test {
			t.Errorf("handoff.yml job takeover-windows must run tests/install-windows/handoff.ps1")
		}
	}

	cutoverJobs := workflowJobs(t, "cutover.yml")
	rehearsal, ok := cutoverJobs["rehearsal"].(map[string]any)
	if !ok {
		t.Errorf("cutover.yml must have a rehearsal job")
	} else {
		assertMatrixBothOS(t, "cutover.yml", "rehearsal", rehearsal)
		var rehearse bool
		steps, _ := rehearsal["steps"].([]any)
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			if strings.Contains(run, "scripts/cutover/merge-rehearsal.sh") {
				rehearse = true
			}
		}
		if !rehearse {
			t.Errorf("cutover.yml job rehearsal must run scripts/cutover/merge-rehearsal.sh")
		}
	}

	parityJobs := workflowJobs(t, "parity.yml")
	goTest, ok := parityJobs["go-test"].(map[string]any)
	if !ok {
		t.Errorf("parity.yml must have a go-test job")
	} else {
		assertMatrixBothOS(t, "parity.yml", "go-test", goTest)
		var test bool
		steps, _ := goTest["steps"].([]any)
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			if strings.Contains(run, "go test") && strings.Contains(run, "./...") {
				test = true
			}
		}
		if !test {
			t.Errorf("parity.yml job go-test must run go test ./...")
		}
	}

	for file, jobs := range map[string]map[string]any{
		"snapshot.yml": workflowJobs(t, "snapshot.yml"),
		"install.yml":  install,
		"packages.yml": packagesJobs,
		"handoff.yml":  handoffJobs,
		"cutover.yml":  cutoverJobs,
		"parity.yml":   parityJobs,
	} {
		for name, j := range jobs {
			// The packages.yml scoop job is pinned to windows-latest above.
			if file == "packages.yml" && name == "scoop" {
				continue
			}
			job, _ := j.(map[string]any)
			if (file == "install.yml" && name == "snapshot-windows") || (file == "handoff.yml" && name == "takeover-windows") {
				// Pinned above: windows-latest, for these two jobs only.
				continue
			}
			if !onAllowedRunner(job) {
				t.Errorf("%s job %s runs-on must be the homelab labels %v or one of the hosted labels %v, got %v", file, name, homelabLabels, hostedLabels, job["runs-on"])
			}
		}
	}
}

// windowsLabel is the GitHub-hosted Windows label. Only the ci.yml windows job,
// install.yml job snapshot-windows, handoff.yml job takeover-windows and
// packages.yml job scoop may use it (docs/ci.md); every other job stays on
// homelab, Ubuntu or macOS.
const windowsLabel = "windows-latest"

// workflowUses returns the uses value of every step of every job of a workflow,
// keyed by action name (the part before @).
func workflowUses(t *testing.T, file string) map[string]string {
	t.Helper()
	uses := map[string]string{}
	for name, j := range workflowJobs(t, file) {
		job, _ := j.(map[string]any)
		steps, _ := job["steps"].([]any)
		for i, s := range steps {
			step, _ := s.(map[string]any)
			u, ok := step["uses"].(string)
			if !ok {
				continue
			}
			action, _, _ := strings.Cut(u, "@")
			if !regexp.MustCompile(`@[0-9a-f]{40}( |$)`).MatchString(u) {
				t.Errorf("%s job %s steps[%d] uses %q must be pinned to a 40-hex commit SHA", file, name, i, u)
			}
			uses[action] = u
		}
	}
	return uses
}

// TestCIWorkflowWindowsJob pins the ci.yml windows job: it runs on
// windows-latest on pull requests only, pins the same action SHAs as
// parity.yml, and runs vet, the Windows package list, the self-update swap, the
// store commands, the doctor Windows checks and the make install check. Only
// install.yml job snapshot-windows, handoff.yml job takeover-windows and
// packages.yml job scoop share that label.
func TestCIWorkflowWindowsJob(t *testing.T) {
	jobs := workflowJobs(t, "ci.yml")
	win, ok := jobs["windows"].(map[string]any)
	if !ok {
		t.Fatalf("ci.yml must have a windows job")
	}
	if !onLabel(win, windowsLabel) {
		t.Errorf("ci.yml job windows runs-on must be exactly %s, got %v", windowsLabel, win["runs-on"])
	}
	const windowsIf = "github.event_name == 'pull_request'"
	if cond, _ := win["if"].(string); strings.TrimSpace(cond) != windowsIf {
		t.Errorf("ci.yml job windows if must be exactly %q, got %q", windowsIf, cond)
	}

	ciUses := workflowUses(t, "ci.yml")
	parityUses := workflowUses(t, "parity.yml")
	for _, action := range []string{"actions/checkout", "actions/setup-go"} {
		if ciUses[action] == "" || ciUses[action] != parityUses[action] {
			t.Errorf("ci.yml must use %s at the same pinned SHA as parity.yml, got %q want %q", action, ciUses[action], parityUses[action])
		}
	}

	var runs []string
	steps, _ := win["steps"].([]any)
	for _, s := range steps {
		step, _ := s.(map[string]any)
		if run, ok := step["run"].(string); ok {
			runs = append(runs, run)
		}
	}
	hasRun := func(parts ...string) bool {
		for _, run := range runs {
			all := true
			for _, p := range parts {
				all = all && strings.Contains(run, p)
			}
			if all {
				return true
			}
		}
		return false
	}
	if !hasRun("go vet ./...") {
		t.Errorf("ci.yml job windows must run go vet ./...")
	}
	pkgs := []string{"./..."}
	if !hasRun(append([]string{"go test"}, pkgs...)...) {
		t.Errorf("ci.yml job windows must run go test on %v", pkgs)
	}
	if !hasRun("TestWindowsSwapRunningExe", "-count=20", "./internal/selfupdate/") {
		t.Errorf("ci.yml job windows must run TestWindowsSwapRunningExe with -count=20")
	}
	if !hasRun("TestStoreCommands", "./internal/items/planning/") {
		t.Errorf("ci.yml job windows must run TestStoreCommands")
	}
	if !hasRun("TestDoctorWindows", "./internal/app/") {
		t.Errorf("ci.yml job windows must run the TestDoctorWindows checks")
	}
	if !hasRun("TestInstallWindowsExe", "./tests/make/") {
		t.Errorf("ci.yml job windows must run TestInstallWindowsExe")
	}

	entries, err := os.ReadDir(repoPath(".github", "workflows"))
	if err != nil {
		t.Fatalf("read workflows dir: %v", err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".yml" {
			continue
		}
		for name, j := range workflowJobs(t, e.Name()) {
			if (e.Name() == "ci.yml" && name == "windows") || (e.Name() == "install.yml" && name == "snapshot-windows") || (e.Name() == "packages.yml" && name == "scoop") ||
				(e.Name() == "handoff.yml" && name == "takeover-windows") {
				continue // the allowed jobs: this test and TestPRWorkflowRunners pin them
			}
			job, _ := j.(map[string]any)
			labels := runsOnLabels(job)
			strategy, _ := job["strategy"].(map[string]any)
			matrix, _ := strategy["matrix"].(map[string]any)
			if values, ok := matrix["os"].([]any); ok {
				for _, v := range values {
					labels = append(labels, fmt.Sprint(v))
				}
			}
			if slices.Contains(labels, windowsLabel) {
				t.Errorf("%s job %s must not run on %s; only the ci.yml windows job, install.yml job snapshot-windows, handoff.yml job takeover-windows and packages.yml job scoop may", e.Name(), name, windowsLabel)
			}
		}
	}
}

// TestOnLabel checks onLabel on hand-built jobs.
func TestOnLabel(t *testing.T) {
	tests := []struct {
		name string
		job  map[string]any
		want bool
	}{
		{"string", map[string]any{"runs-on": "macos-latest"}, true},
		{"one-item list", map[string]any{"runs-on": []any{"macos-latest"}}, true},
		{"other label", map[string]any{"runs-on": "ubuntu-latest"}, false},
		{"two-item list", map[string]any{"runs-on": []any{"macos-latest", "ubuntu-latest"}}, false},
		{"matrix expression", map[string]any{"runs-on": matrixOS}, false},
		{"missing runs-on", map[string]any{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := onLabel(tt.job, "macos-latest"); got != tt.want {
				t.Errorf("onLabel(%v, macos-latest) = %v, want %v", tt.job, got, tt.want)
			}
		})
	}
}

// TestOnHosted checks onHosted and onAllowedRunner on hand-built jobs.
func TestOnHosted(t *testing.T) {
	matrix := func(values ...any) map[string]any {
		return map[string]any{
			"runs-on":  matrixOS,
			"strategy": map[string]any{"matrix": map[string]any{"os": values}},
		}
	}
	tests := []struct {
		name        string
		job         map[string]any
		wantHosted  bool
		wantAllowed bool
	}{
		{"ubuntu-latest", map[string]any{"runs-on": "ubuntu-latest"}, true, true},
		{"macos-latest", map[string]any{"runs-on": "macos-latest"}, true, true},
		{"one-item list", map[string]any{"runs-on": []any{"macos-latest"}}, true, true},
		{"matrix of hosted labels", matrix("ubuntu-latest", "macos-latest"), true, true},
		{"matrix with windows", matrix("ubuntu-latest", "windows-latest"), false, false},
		{"matrix without values", matrix(), false, false},
		{"matrix with include", map[string]any{
			"runs-on": matrixOS,
			"strategy": map[string]any{"matrix": map[string]any{
				"os":      []any{"ubuntu-latest"},
				"include": []any{map[string]any{"os": "self-hosted-x"}},
			}},
		}, false, false},
		{"matrix expression without strategy", map[string]any{"runs-on": matrixOS}, false, false},
		{"other expression", map[string]any{"runs-on": "${{ inputs.runner }}"}, false, false},
		{"homelab labels", map[string]any{"runs-on": []any{"self-hosted", "Linux", "X64", "homelab-lxc"}}, false, true},
		{"release runner", map[string]any{"runs-on": []any{"homelab-release"}}, false, false},
		{"hosted mixed with release runner", map[string]any{"runs-on": []any{"ubuntu-latest", "homelab-release"}}, false, false},
		{"unknown label", map[string]any{"runs-on": "ubuntu-22.04"}, false, false},
		{"missing runs-on", map[string]any{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := onHosted(tt.job); got != tt.wantHosted {
				t.Errorf("onHosted(%v) = %v, want %v", tt.job, got, tt.wantHosted)
			}
			if got := onAllowedRunner(tt.job); got != tt.wantAllowed {
				t.Errorf("onAllowedRunner(%v) = %v, want %v", tt.job, got, tt.wantAllowed)
			}
		})
	}
}

// TestInstallWorkflowBothChannels keeps install.yml exercising both the
// pre-release and the stable channel on Linux and macOS, with the stable
// release rebuilt from its own goreleaser config, and keeps the two snapshot
// jobs in step with each other.
func TestInstallWorkflowBothChannels(t *testing.T) {
	jobs := workflowJobs(t, "install.yml")
	var shapes [][]string
	for _, name := range []string{"snapshot-linux", "snapshot-macos"} {
		job, ok := jobs[name].(map[string]any)
		if !ok {
			t.Errorf("install.yml must have a %s job", name)
			continue
		}
		steps, _ := job["steps"].([]any)
		var pre, stable, server, rebuild bool
		var shape []string
		for _, s := range steps {
			step, _ := s.(map[string]any)
			run, _ := step["run"].(string)
			uses, _ := step["uses"].(string)
			shape = append(shape, fmt.Sprint(step["name"], step["uses"]))
			if strings.Contains(run, "sh install.sh --pre") {
				pre = true
			}
			for _, line := range strings.Split(run, "\n") {
				if _, rest, found := strings.Cut(line, "sh install.sh"); found && !strings.HasPrefix(rest, " --pre") {
					stable = true
				}
			}
			if strings.Contains(run, "releaseserver") && strings.Contains(run, " -stable") {
				server = true
			}
			if strings.HasPrefix(uses, "goreleaser/goreleaser-action@") {
				with, _ := step["with"].(map[string]any)
				if args, _ := with["args"].(string); strings.Contains(args, "--config") {
					rebuild = true
				}
			}
		}
		if !pre {
			t.Errorf("install.yml %s must run a step with `sh install.sh --pre`", name)
		}
		if !stable {
			t.Errorf("install.yml %s must run a stable `sh install.sh` step without --pre", name)
		}
		if !server {
			t.Errorf("install.yml %s must run releaseserver with -stable", name)
		}
		if !rebuild {
			t.Errorf("install.yml %s must have a goreleaser step with --config for the stable rebuild", name)
		}
		shapes = append(shapes, shape)
	}
	if len(shapes) == 2 && !slices.Equal(shapes[0], shapes[1]) {
		t.Errorf("install.yml snapshot-linux and snapshot-macos must have the same steps, got %v and %v", shapes[0], shapes[1])
	}
}

// TestReleaseWorkflowSelfHosted pins release.yml to the dedicated release
// runner, which holds nothing shared with pull request jobs, and keeps it
// manual only.
func TestReleaseWorkflowSelfHosted(t *testing.T) {
	triggers := workflowTriggers(t, "release.yml")
	if _, ok := triggers["workflow_dispatch"]; len(triggers) != 1 || !ok {
		t.Errorf("release.yml must be manual only (exactly workflow_dispatch), got triggers %v", triggers)
	}
	for name, j := range workflowJobs(t, "release.yml") {
		job, _ := j.(map[string]any)
		labels, isList := job["runs-on"].([]any)
		if !isList || len(labels) != 1 || fmt.Sprint(labels[0]) != releaseLabel {
			t.Errorf("release.yml job %s runs-on must be exactly [%s], got %v", name, releaseLabel, job["runs-on"])
		}
	}
}

// TestReleaseRunnerReserved fails when any workflow but release.yml names the
// release runner label in a job's runs-on, so no pull request job can run on
// the runner that holds the release signing identity. Hosted pull request jobs
// and every other workflow are covered too.
func TestReleaseRunnerReserved(t *testing.T) {
	entries, err := os.ReadDir(repoPath(".github", "workflows"))
	if err != nil {
		t.Fatalf("read workflows dir: %v", err)
	}
	for _, e := range entries {
		file := e.Name()
		if file == "release.yml" || e.IsDir() {
			continue
		}
		raw, err := os.ReadFile(repoPath(".github", "workflows", file))
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		if strings.Contains(string(raw), releaseLabel) {
			t.Errorf("%s must not mention the release runner label %s; only release.yml runs there", file, releaseLabel)
		}
		for name, j := range workflowJobs(t, file) {
			job, _ := j.(map[string]any)
			if slices.Contains(runsOnLabels(job), releaseLabel) {
				t.Errorf("%s job %s must not run on the release runner (%s), got runs-on %v", file, name, releaseLabel, job["runs-on"])
			}
		}
	}
}

func TestGoreleaserSigning(t *testing.T) {
	doc := loadYAML(t, repoPath(".goreleaser.yaml"))

	sign := onlyEntry(t, doc, "signs")
	if sign["cmd"] != "cosign" {
		t.Errorf("signs cmd must be cosign, got %v", sign["cmd"])
	}
	if sign["artifacts"] != "checksum" {
		t.Errorf("signs artifacts must be checksum, got %v", sign["artifacts"])
	}
	if sign["signature"] != "${artifact}.sigstore.json" {
		t.Errorf("signs signature must be ${artifact}.sigstore.json (checksums.txt.sigstore.json), got %v", sign["signature"])
	}
	args := strList(t, sign["args"], "signs args")
	if !slices.Contains(args, "sign-blob") {
		t.Errorf("signs args must contain sign-blob, got %v", args)
	}
	if !slices.Contains(args, "--bundle=${signature}") {
		t.Errorf("signs args must contain --bundle=${signature}, got %v", args)
	}
	for _, a := range args {
		if strings.HasPrefix(a, "--key") {
			t.Errorf("signing must be keyless, but args has %q", a)
		}
	}
	for _, key := range []string{"binary_signs", "docker_signs"} {
		if _, ok := doc[key]; ok {
			t.Errorf("%s is not used and must be absent", key)
		}
	}
}

func TestGoreleaserHomebrewCask(t *testing.T) {
	doc := loadYAML(t, repoPath(".goreleaser.yaml"))

	cask := onlyEntry(t, doc, "homebrew_casks")
	if cask["name"] != "agent-config" {
		t.Errorf("homebrew_casks name must be agent-config, got %v", cask["name"])
	}
	if cask["skip_upload"] != "auto" {
		t.Errorf("homebrew_casks skip_upload must be auto so pre-releases never reach the tap, got %v", cask["skip_upload"])
	}

	// The cask must package the archive the archives entry produces.
	archive := onlyEntry(t, doc, "archives")
	archiveID, _ := archive["id"].(string)
	sameSet(t, cask["ids"], "homebrew_casks ids", archiveID)
	sameSet(t, cask["binaries"], "homebrew_casks binaries", "agi")

	repo := asMap(t, cask["repository"], "homebrew_casks repository")
	if repo["owner"] != "elvisgastelum" || repo["name"] != "homebrew-tap" {
		t.Errorf("homebrew_casks repository must be elvisgastelum/homebrew-tap, got %v/%v", repo["owner"], repo["name"])
	}
	// The token is read from the environment at release time, never written into the file.
	// GoReleaser only accepts a bare {{ .Env.NAME }} for a token (ApplySingleEnvOnly).
	token, _ := repo["token"].(string)
	if token != "{{ .Env.HOMEBREW_TAP_TOKEN }}" {
		t.Errorf("homebrew_casks repository token must be exactly {{ .Env.HOMEBREW_TAP_TOKEN }}, got %v", repo["token"])
	}
	if strings.Contains(token, "ghp_") || strings.Contains(token, "github_pat_") {
		t.Errorf("homebrew_casks repository token must not hold a literal secret")
	}

	hooks := asMap(t, cask["hooks"], "homebrew_casks hooks")
	post := asMap(t, hooks["post"], "homebrew_casks hooks.post")
	steps, _ := post["install_steps"].(string)
	if !strings.Contains(steps, "com.apple.quarantine") || !strings.Contains(steps, "xattr") {
		t.Errorf("homebrew_casks hooks.post.install_steps must clear the quarantine attribute with xattr, got %q", steps)
	}
}

func TestGoreleaserAUR(t *testing.T) {
	doc := loadYAML(t, repoPath(".goreleaser.yaml"))

	aur := onlyEntry(t, doc, "aurs")
	if aur["name"] != "agent-config-bin" {
		t.Errorf("aurs name must be agent-config-bin, got %v", aur["name"])
	}
	if aur["skip_upload"] != "auto" {
		t.Errorf("aurs skip_upload must be auto so pre-releases never reach the AUR, got %v", aur["skip_upload"])
	}

	// The package must be built from the archive the archives entry produces,
	// the same one the Homebrew cask packages.
	archive := onlyEntry(t, doc, "archives")
	archiveID, _ := archive["id"].(string)
	sameSet(t, aur["ids"], "aurs ids", archiveID)
	cask := onlyEntry(t, doc, "homebrew_casks")
	if cask["skip_upload"] != "auto" {
		t.Errorf("homebrew_casks skip_upload must stay auto, got %v", cask["skip_upload"])
	}
	sameSet(t, cask["ids"], "homebrew_casks ids", archiveID)

	sameSet(t, aur["provides"], "aurs provides", "agent-config")
	sameSet(t, aur["conflicts"], "aurs conflicts", "agent-config")

	// The key is read from the environment at release time, never written into the file.
	key, _ := aur["private_key"].(string)
	if key != "{{ .Env.AUR_KEY }}" {
		t.Errorf("aurs private_key must be exactly {{ .Env.AUR_KEY }}, got %v", aur["private_key"])
	}
	if strings.Contains(key, "PRIVATE KEY") || strings.Contains(key, "OPENSSH") {
		t.Errorf("aurs private_key must not hold literal key material")
	}
	if aur["git_url"] != "ssh://aur@aur.archlinux.org/agent-config-bin.git" {
		t.Errorf("aurs git_url must be ssh://aur@aur.archlinux.org/agent-config-bin.git, got %v", aur["git_url"])
	}

	script, _ := aur["package"].(string)
	if !strings.Contains(script, "usr/bin/agi") {
		t.Errorf("aurs package must install usr/bin/agi, got %q", script)
	}
	for _, link := range []string{"agent-config", "model-ladder"} {
		if !strings.Contains(script, "ln -s agi \"${pkgdir}/usr/bin/"+link+"\"") {
			t.Errorf("aurs package must symlink %s to agi with ln -s agi, got %q", link, script)
		}
	}
	if !strings.Contains(script, "LICENSE") {
		t.Errorf("aurs package must install a LICENSE, got %q", script)
	}
}

func TestGoreleaserScoop(t *testing.T) {
	doc := loadYAML(t, repoPath(".goreleaser.yaml"))

	scoop := onlyEntry(t, doc, "scoops")
	// The name must match scoopApp in internal/selfupdate/channel.go, which
	// builds the `scoop update agent-config` command.
	if scoop["name"] != "agent-config" {
		t.Errorf("scoops name must be agent-config, got %v", scoop["name"])
	}
	if scoop["skip_upload"] != "auto" {
		t.Errorf("scoops skip_upload must be auto so pre-releases never reach the bucket, got %v", scoop["skip_upload"])
	}

	// The manifest must come from the archive the archives entry produces.
	archive := onlyEntry(t, doc, "archives")
	archiveID, _ := archive["id"].(string)
	sameSet(t, scoop["ids"], "scoops ids", archiveID)

	repo := asMap(t, scoop["repository"], "scoops repository")
	if repo["owner"] != "elvisgastelum" || repo["name"] != "scoop-bucket" {
		t.Errorf("scoops repository must be elvisgastelum/scoop-bucket, got %v/%v", repo["owner"], repo["name"])
	}
	// The token is read from the environment at release time, never written into the file.
	token, _ := repo["token"].(string)
	if token != "{{ .Env.SCOOP_BUCKET_TOKEN }}" {
		t.Errorf("scoops repository token must be exactly {{ .Env.SCOOP_BUCKET_TOKEN }}, got %v", repo["token"])
	}
	if strings.Contains(token, "ghp_") || strings.Contains(token, "github_pat_") {
		t.Errorf("scoops repository token must not hold a literal secret")
	}

	// The manifest url is the GitHub release download of the archive.
	for _, key := range []string{"url_template", "use"} {
		if _, ok := scoop[key]; ok {
			t.Errorf("scoops must not set %s: the manifest url is the GitHub release download of the archive", key)
		}
	}

	// GoReleaser scoops picks the windows archives only, so they must be zips
	// and must carry the hook launcher.
	var windowsZip bool
	overrides, _ := archive["format_overrides"].([]any)
	for _, o := range overrides {
		m, _ := o.(map[string]any)
		if m["goos"] == "windows" && slices.Equal(strList(t, m["formats"], "archives format_overrides formats"), []string{"zip"}) {
			windowsZip = true
		}
	}
	if !windowsZip {
		t.Errorf("archives must have a format_overrides entry for goos windows with formats [zip], got %v", archive["format_overrides"])
	}
	if !slices.Contains(strList(t, archive["ids"], "archives ids"), "agi-hook-shim") {
		t.Errorf("archives ids must include agi-hook-shim so the windows zip carries the launcher, got %v", archive["ids"])
	}

	lines := strList(t, scoop["post_install"], "scoops post_install")
	script := strings.Join(lines, "\n")
	for _, want := range []string{"agi-hook-shim.exe", "agi.target", "XDG_DATA_HOME", "USERPROFILE", "$dir", `agent-config\bin`, "WriteAllText"} {
		if !strings.Contains(script, want) {
			t.Errorf("scoops post_install must contain %q, got %q", want, script)
		}
	}
}

func TestReleaseWorkflowSigning(t *testing.T) {
	doc := loadYAML(t, repoPath(".github", "workflows", "release.yml"))

	perms := asMap(t, doc["permissions"], "permissions")
	for _, p := range []string{"contents", "id-token", "attestations"} {
		if perms[p] != "write" {
			t.Errorf("permissions.%s must be write, got %v", p, perms[p])
		}
	}

	jobs := asMap(t, doc["jobs"], "jobs")
	job := asMap(t, jobs["goreleaser"], "jobs.goreleaser")
	steps, ok := job["steps"].([]any)
	if !ok {
		t.Fatalf("jobs.goreleaser.steps must be a list, got %T", job["steps"])
	}

	pinned := regexp.MustCompile(`@[0-9a-f]{40}$`)
	var cosign, attest, requireMain bool
	for i, s := range steps {
		step := asMap(t, s, "step")
		if uses, ok := step["uses"].(string); ok {
			if !pinned.MatchString(uses) {
				t.Errorf("steps[%d] uses %q must be pinned to a 40-hex commit SHA", i, uses)
			}
			if strings.HasPrefix(uses, "sigstore/cosign-installer@") {
				cosign = true
			}
			if strings.HasPrefix(uses, "goreleaser/goreleaser-action@") {
				env := asMap(t, step["env"], "goreleaser env")
				// Every publisher credential is a secrets reference, never a literal, and
				// is passed to the step: GoReleaser fails a stable release on a missing one.
				for _, name := range []string{"HOMEBREW_TAP_TOKEN", "AUR_KEY", "SCOOP_BUCKET_TOKEN"} {
					if want := "${{ secrets." + name + " }}"; env[name] != want {
						t.Errorf("goreleaser env %s must be %s, got %v", name, want, env[name])
					}
				}
			}
			if strings.HasPrefix(uses, "actions/attest@") {
				attest = true
				with := asMap(t, step["with"], "attest with")
				if with["subject-checksums"] != "dist/checksums.txt" {
					t.Errorf("attest subject-checksums must be dist/checksums.txt, got %v", with["subject-checksums"])
				}
			}
		}
		if run, ok := step["run"].(string); ok && strings.Contains(run, "refs/heads/main") {
			requireMain = true
		}
	}
	if !cosign {
		t.Errorf("release.yml must install cosign with sigstore/cosign-installer")
	}
	if !attest {
		t.Errorf("release.yml must attest with actions/attest")
	}
	if !requireMain {
		t.Errorf("release.yml must have a step that refuses to run from any ref but refs/heads/main")
	}
}

func TestVerifyDocConstants(t *testing.T) {
	// RIG-52 (internal/verify) and RIG-56 (install.sh) rely on these names and
	// identities; changing any of them is a breaking change.
	const (
		checksumsBundle = "checksums.txt.sigstore.json"
		attestBundle    = "attestation.sigstore.json"
		oidcIssuer      = "https://token.actions.githubusercontent.com"
		identityBinary  = "https://github.com/elvisgastelum/agent-config-binary/.github/workflows/release.yml@refs/heads/main"
		identityStable  = "https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main"
	)

	data, err := os.ReadFile(repoPath("docs", "verify.md"))
	if err != nil {
		t.Fatalf("read docs/verify.md: %v", err)
	}
	doc := string(data)
	for _, want := range []string{checksumsBundle, attestBundle, oidcIssuer, identityBinary, identityStable} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/verify.md must contain %q", want)
		}
	}
}

// finishUpgradeLine is the first line every package manager prints after an install.
const finishUpgradeLine = "If this machine has a TypeScript agent-config install, finish the upgrade once with:"

func TestPackageFinishUpgradeMessages(t *testing.T) {
	doc := loadYAML(t, repoPath(".goreleaser.yaml"))

	cask := onlyEntry(t, doc, "homebrew_casks")
	caveats, _ := cask["caveats"].(string)
	if !strings.Contains(caveats, finishUpgradeLine) {
		t.Errorf("homebrew_casks caveats must contain %q, got %q", finishUpgradeLine, caveats)
	}
	var caskCmd bool
	for _, line := range strings.Split(caveats, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#{HOMEBREW_PREFIX}/") && strings.HasSuffix(line, "bin/agi finish-upgrade") {
			caskCmd = true
		}
	}
	if !caskCmd {
		t.Errorf("homebrew_casks caveats must have an absolute #{HOMEBREW_PREFIX}/bin/agi finish-upgrade line, got %q", caveats)
	}

	aur := onlyEntry(t, doc, "aurs")
	if aur["install"] != "./packaging/aur/agent-config.install" {
		t.Errorf("aurs install must be ./packaging/aur/agent-config.install, got %v", aur["install"])
	}
	install, err := os.ReadFile(repoPath("packaging", "aur", "agent-config.install"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"post_install()", finishUpgradeLine, "/usr/bin/agi finish-upgrade"} {
		if !strings.Contains(string(install), want) {
			t.Errorf("packaging/aur/agent-config.install must contain %q", want)
		}
	}

	scoop := onlyEntry(t, doc, "scoops")
	var scoopFirst, scoopCmd bool
	for _, line := range strList(t, scoop["post_install"], "scoops post_install") {
		if strings.HasPrefix(line, "Write-Host") && strings.Contains(line, finishUpgradeLine) {
			scoopFirst = true
		}
		if strings.HasPrefix(line, "Write-Host") && strings.Contains(line, "Join-Path $dir 'agi.exe'") && strings.Contains(line, "finish-upgrade") {
			scoopCmd = true
		}
	}
	if !scoopFirst {
		t.Errorf("scoops post_install must Write-Host %q", finishUpgradeLine)
	}
	if !scoopCmd {
		t.Errorf("scoops post_install must Write-Host a line with Join-Path $dir 'agi.exe' and finish-upgrade")
	}

	upgrading, err := os.ReadFile(repoPath("docs", "upgrading.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{finishUpgradeLine, "/usr/bin/agi finish-upgrade", "bin/agi finish-upgrade", "agi.exe finish-upgrade"} {
		if !strings.Contains(string(upgrading), want) {
			t.Errorf("docs/upgrading.md must contain %q", want)
		}
	}
}
