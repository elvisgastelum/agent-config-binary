package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/version"

	_ "github.com/elvisgastelum/agent-config/internal/items/brief"
	_ "github.com/elvisgastelum/agent-config/internal/items/bypass"
	_ "github.com/elvisgastelum/agent-config/internal/items/commit"
	_ "github.com/elvisgastelum/agent-config/internal/items/continue"
	_ "github.com/elvisgastelum/agent-config/internal/items/figma"
	_ "github.com/elvisgastelum/agent-config/internal/items/kaneo"
	_ "github.com/elvisgastelum/agent-config/internal/items/macfixskill"
	_ "github.com/elvisgastelum/agent-config/internal/items/statusline"
	_ "github.com/elvisgastelum/agent-config/internal/items/t3"
)

// goldenCLIDir is absolute because every test changes the working directory.
var goldenCLIDir = func() string {
	d, err := filepath.Abs("../../testdata/golden/cli")
	if err != nil {
		panic(err)
	}
	return d
}()

// contentEnv isolates HOME, PATH (no runtime found) and the working directory.
func contentEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, name := range paths.PathEnvVars {
		// CI runners set XDG_* variables that would move the config and state folders
		// out of the sandbox HOME.
		t.Setenv(name, "")
	}
	// A MODEL_LADDER_* variable in the developer's shell would make every command refuse
	// an older layout.
	for _, name := range paths.FromOS().LegacySettings() {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the home directory on Windows (paths.Windows)
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
	return home
}

func readGolden(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenCLIDir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func expand(s, home string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "<HOME>", home), "<VERSION>", version.Version)
}

func runOK(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errOut := run(args...)
	if code != ExitOK {
		t.Fatalf("%v: code = %d, stderr %q", args, code, errOut)
	}
	if errOut != "" {
		t.Fatalf("%v: stderr = %q", args, errOut)
	}
	return out
}

// runOKWithTSNotice is runOK for a home seeded with a TypeScript manifest: stderr must be
// exactly the one-line start-up notice about the TypeScript install.
func runOKWithTSNotice(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errOut := run(args...)
	if code != ExitOK {
		t.Fatalf("%v: code = %d, stderr %q", args, code, errOut)
	}
	if !strings.HasPrefix(errOut, "agent-config: notice: a TypeScript agent-config install is not taken over yet (") || strings.Count(errOut, "\n") != 1 {
		t.Fatalf("%v: stderr = %q, want the TypeScript install notice", args, errOut)
	}
	return out
}

// textBlocks splits catalog text into blocks keyed by id, returning ids in order.
func textBlocks(t *testing.T, s string) (map[string]string, []string) {
	t.Helper()
	blocks := map[string]string{}
	var ids []string
	for _, b := range strings.Split(strings.TrimRight(s, "\n"), "\n\n") {
		fields := strings.Fields(b)
		if len(fields) == 0 {
			t.Fatalf("empty block in %q", s)
		}
		blocks[fields[0]] = b
		ids = append(ids, fields[0])
	}
	return blocks, ids
}

type jsonItems map[string]map[string]any

func parseItems(t *testing.T, s string) (jsonItems, []string) {
	t.Helper()
	var doc struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}
	items := jsonItems{}
	var ids []string
	for _, it := range doc.Items {
		id, ok := it["id"].(string)
		if !ok {
			t.Fatalf("item without string id: %v", it)
		}
		items[id] = it
		ids = append(ids, id)
	}
	return items, ids
}

func parseJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// installKaneoState writes the golden kaneo config and TS 0.26 manifest under home.
func installKaneoState(t *testing.T, home string) {
	t.Helper()
	dir := "content-installed/02-install-kaneo/"
	cfg := filepath.Join(home, ".config", "agent-config", "config.json")
	manifest := app.New(paths.FromOS()).Paths().StatePaths().Manifest
	for dst, src := range map[string]string{cfg: "config.json", manifest: "manifest.json"} {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(strings.ReplaceAll(readGolden(t, dir+src), "<HOME>", strings.ReplaceAll(home, `\`, `\\`))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCatalogTextMatchesGolden(t *testing.T) {
	home := contentEnv(t)
	out := runOK(t, "catalog")
	want, wantIDs := textBlocks(t, expand(readGolden(t, "content-empty/01-catalog/stdout"), home))
	got, gotIDs := textBlocks(t, out)
	checkCatalogBlocks(t, got, gotIDs, want, wantIDs)
}

func checkCatalogBlocks(t *testing.T, got map[string]string, gotIDs []string, want map[string]string, wantIDs []string) {
	t.Helper()
	pos := map[string]int{}
	for i, id := range wantIDs {
		pos[id] = i
	}
	last := -1
	for _, id := range gotIDs {
		w, ok := want[id]
		if !ok {
			t.Errorf("item %q is not in the golden", id)
			continue
		}
		if got[id] != w {
			t.Errorf("item %q block differs:\n got: %q\nwant: %q", id, got[id], w)
		}
		if pos[id] < last {
			t.Errorf("item %q is out of golden order", id)
		}
		last = pos[id]
	}
	for _, id := range []string{"kaneo", "commit", "continue", "brief", "bypass", "figma-source-of-truth", "mac-fix-skill", "statusline", "t3-code-integration"} {
		_, inGolden := want[id]
		_, inGot := got[id]
		if inGolden && !inGot {
			t.Errorf("registered item %q missing from output", id)
		}
	}
}

func TestCatalogJSONMatchesGolden(t *testing.T) {
	home := contentEnv(t)
	out := runOK(t, "catalog", "--json")
	got, gotIDs := parseItems(t, out)
	want, _ := parseItems(t, expand(readGolden(t, "content-empty/02-catalog-json/stdout"), home))
	if len(gotIDs) == 0 {
		t.Fatal("no items")
	}
	for _, id := range gotIDs {
		w, ok := want[id]
		if !ok {
			t.Errorf("item %q is not in the golden", id)
			continue
		}
		if !reflect.DeepEqual(got[id], w) {
			t.Errorf("item %q differs:\n got: %v\nwant: %v", id, got[id], w)
		}
		if len(got[id]) != 4 {
			t.Errorf("item %q keys = %v", id, got[id])
		}
		for _, k := range []string{"id", "title", "description"} {
			if _, ok := got[id][k].(string); !ok {
				t.Errorf("item %q %s is not a string", id, k)
			}
		}
		if _, ok := got[id]["entries"].([]any); !ok {
			t.Errorf("item %q entries is not an array", id)
		}
	}
}

func TestCatalogShowsInstallCommands(t *testing.T) {
	contentEnv(t)
	out := runOK(t, "catalog")
	for _, want := range []string{
		"install: agent-config install kaneo [--project <dir>]\n",
		"install: agent-config install statusline\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("catalog lacks %q:\n%s", want, out)
		}
	}
}

func TestCatalogWithSavedEntry(t *testing.T) {
	home := contentEnv(t)
	installKaneoState(t, home)

	out := runOKWithTSNotice(t, "catalog")
	want, _ := textBlocks(t, expand(readGolden(t, "content-installed/03-catalog/stdout"), home))
	got, _ := textBlocks(t, out)
	if got["kaneo"] != want["kaneo"] {
		t.Errorf("kaneo block:\n got: %q\nwant: %q", got["kaneo"], want["kaneo"])
	}

	jout := runOKWithTSNotice(t, "catalog", "--json")
	gotItems, _ := parseItems(t, jout)
	wantItems, _ := parseItems(t, expand(readGolden(t, "content-installed/04-catalog-json/stdout"), home))
	if !reflect.DeepEqual(gotItems["kaneo"], wantItems["kaneo"]) {
		t.Errorf("kaneo item:\n got: %v\nwant: %v", gotItems["kaneo"], wantItems["kaneo"])
	}
}

func TestStatusAgainstTypeScriptManifest(t *testing.T) {
	home := contentEnv(t)
	installKaneoState(t, home)

	out := runOKWithTSNotice(t, "status")
	if runtime.GOOS == "windows" {
		out = filepath.ToSlash(out) // the golden shows ~/.claude/..., Windows prints ~\.claude\...
	}
	golden := strings.ReplaceAll(readGolden(t, "content-installed/05-status/stdout"), "<HOME>", home)
	var wantLines []string
	for _, l := range strings.Split(golden, "\n") {
		wantLines = append(wantLines, strings.Replace(l, "ok      ", "missing ", 1))
	}
	gotLines := strings.Split(out, "\n")
	if !reflect.DeepEqual(gotLines, wantLines) {
		t.Errorf("status lines differ:\n got: %q\nwant: %q", gotLines, wantLines)
	}

	jout := runOKWithTSNotice(t, "status", "--json")
	got := parseJSON(t, jout)
	want := parseJSON(t, strings.ReplaceAll(readGolden(t, "content-installed/06-status-json/stdout"), "<HOME>", strings.ReplaceAll(home, `\`, `\\`)))
	wantEntries, _ := want["entries"].([]any)
	for _, e := range wantEntries {
		if m, ok := e.(map[string]any); ok {
			m["state"] = "missing"
		}
	}
	if !reflect.DeepEqual(got["entries"], want["entries"]) {
		t.Errorf("status entries differ:\n got: %v\nwant: %v", got["entries"], want["entries"])
	}
}

func TestStatusEmpty(t *testing.T) {
	contentEnv(t)
	if out := runOK(t, "status"); out != "Nothing installed.\n" {
		t.Errorf("status = %q", out)
	}
	if out, want := runOK(t, "status", "--json"), readGolden(t, "content-empty/04-status-json/stdout"); out != want {
		t.Errorf("status --json = %q, want %q", out, want)
	}
}

func TestDoctorMatchesGoldenWithoutNodeCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("doctor adds Windows-only git bash and sqlite check lines that the Linux golden does not have")
	}
	home := contentEnv(t)
	out := runOK(t, "doctor")
	golden := expand(readGolden(t, "content-empty/05-doctor/stdout"), home)
	_, rest, _ := strings.Cut(golden, "\n")
	if out != rest {
		t.Errorf("doctor:\n got: %q\nwant: %q", out, rest)
	}

	got := parseJSON(t, runOK(t, "doctor", "--json"))
	want := parseJSON(t, expand(readGolden(t, "content-empty/06-doctor-json/stdout"), home))
	wantChecks, _ := want["checks"].([]any)
	if len(wantChecks) == 0 {
		t.Fatal("golden has no checks")
	}
	if !reflect.DeepEqual(got["checks"], wantChecks[1:]) {
		t.Errorf("doctor checks:\n got: %v\nwant: %v", got["checks"], wantChecks[1:])
	}
}

func TestDoctorExitsZeroWithWarnings(t *testing.T) {
	contentEnv(t)
	code, out, _ := run("doctor")
	if code != ExitOK {
		t.Errorf("code = %d", code)
	}
	if !strings.Contains(out, "warn") {
		t.Errorf("expected warn lines:\n%s", out)
	}
}

func TestConfigMatchesGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("config prints the native C:\\... path (backslashes JSON-escaped in --json) where the Linux golden has <HOME>/.config/... forward slashes")
	}
	home := contentEnv(t)
	if out, want := runOK(t, "config"), expand(readGolden(t, "content-empty/07-config/stdout"), home); out != want {
		t.Errorf("config = %q, want %q", out, want)
	}
	if out, want := runOK(t, "config", "--json"), expand(readGolden(t, "content-empty/08-config-json/stdout"), home); out != want {
		t.Errorf("config --json differs:\n got: %q\nwant: %q", out, want)
	}
}

// TestStatusOverwritesKeptStateMember: like TS {...record, state}, a state member a manifest
// record kept is overwritten in place, not repeated.
func TestStatusOverwritesKeptStateMember(t *testing.T) {
	home := contentEnv(t)
	installKaneoState(t, home)
	file := app.New(paths.FromOS()).Paths().StatePaths().Manifest
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), `"kind": "file",`, `"kind": "file", "state": "stale",`, 1)
	if text == string(data) {
		t.Fatal("manifest has no file record to seed")
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	out := runOKWithTSNotice(t, "status", "--json")
	entries, ok := parseJSON(t, out)["entries"].([]any)
	if !ok || len(entries) == 0 {
		t.Fatalf("entries = %v", parseJSON(t, out)["entries"])
	}
	if n := strings.Count(out, `"state"`); n != len(entries) {
		t.Fatalf(`"state" appears %d times for %d entries`, n, len(entries))
	}
	if !strings.Contains(out, "\"kind\": \"file\",\n      \"state\": \"missing\",") {
		t.Fatalf("state not overwritten in place:\n%s", out[:min(len(out), 400)])
	}
}
