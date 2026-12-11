package statusline

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// record rewrites every testdata/cases/*.out from the TypeScript CLI's statusline.sh (needs
// bash and jq): go test ./internal/statusline -run TestRecordedStatusLines -record
var record = flag.Bool("record", false, "record expected output by running statusline.sh")

// script is statusline.sh as the TypeScript CLI 0.26 wrote it, from the recorded goldens.
const script = "../../testdata/golden/base/_blobs/1dd20920b8e0c14fc160ec359bf65b76c19cfcda029b69975dc4065459485f92"

// gitEnv isolates git from the user's and system configuration.
var gitEnv = map[string]string{
	"GIT_CONFIG_GLOBAL":   os.DevNull,
	"GIT_CONFIG_NOSYSTEM": "1",
	"GIT_AUTHOR_NAME":     "Fixture",
	"GIT_AUTHOR_EMAIL":    "fixture@example.com",
	"GIT_AUTHOR_DATE":     "2026-01-02T03:04:05Z",
	"GIT_COMMITTER_NAME":  "Fixture",
	"GIT_COMMITTER_EMAIL": "fixture@example.com",
	"GIT_COMMITTER_DATE":  "2026-01-02T03:04:05Z",
	"LC_ALL":              "C.UTF-8",
}

// fixtureDirs builds the directories case inputs name by placeholder under root and returns
// the placeholder replacements. Directory basenames are fixed so recorded output holds.
func fixtureDirs(t *testing.T, root string) *strings.Replacer {
	t.Helper()
	gitRun := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	committed := func(name, branch string) string {
		dir := filepath.Join(root, name)
		write(filepath.Join(dir, "README.md"), "fixture\n")
		write(filepath.Join(dir, "sub", "file.txt"), "nested\n")
		gitRun(dir, "init", "-q", "-b", branch)
		gitRun(dir, "add", ".")
		gitRun(dir, "commit", "-q", "-m", "fixture")
		return dir
	}
	clean := committed("clean", "main")
	dirty := committed("dirty", "feature/statusline")
	write(filepath.Join(dirty, "untracked.txt"), "dirty\n")
	detached := committed("detached", "main")
	gitRun(detached, "checkout", "-q", "--detach")
	unborn := filepath.Join(root, "unborn")
	if err := os.MkdirAll(unborn, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(unborn, "init", "-q", "-b", "trunk")
	plain := filepath.Join(root, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	return strings.NewReplacer(
		"@CLEAN@", clean,
		"@DIRTY@", dirty,
		"@DETACHED@", detached,
		"@UNBORN@", unborn,
		"@GITDIR@", filepath.Join(clean, ".git"),
		"@SUB@", filepath.Join(clean, "sub"),
		"@PLAIN@", plain,
		"@MISSING@", filepath.Join(root, "missing"),
	)
}

// TestRecordedStatusLines renders every recorded input and compares it byte for byte with
// what statusline.sh printed for it.
func TestRecordedStatusLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("statusline basename splits only on '/' and the fixture JSON embeds backslash Windows paths unescaped, so Render prints the full path instead of the dir name (product gap: no `\\` split on Windows) (RIG-112)")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	for k, v := range gitEnv {
		t.Setenv(k, v)
	}
	// An inherited repository (tests run from a git hook) must not leak in.
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	root := t.TempDir()
	// A temp dir inside a work tree must not make the non-repository cases repositories.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	repl := fixtureDirs(t, root)
	pwd := filepath.Join(root, "pwd-dir")
	if err := os.MkdirAll(pwd, 0o755); err != nil {
		t.Fatal(err)
	}

	inputs, err := filepath.Glob(filepath.Join("testdata", "cases", "*.json"))
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	sort.Strings(inputs)
	for _, path := range inputs {
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			input := []byte(repl.Replace(string(raw)))
			outPath := strings.TrimSuffix(path, ".json") + ".out"
			if *record {
				if err := os.WriteFile(outPath, runScript(t, input, pwd), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatal(err)
			}
			if got := Render(input, pwd); got != string(want) {
				t.Errorf("Render mismatch\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

// runScript runs statusline.sh on input from directory pwd (exec sets PWD to Dir) and
// returns its stdout.
func runScript(t *testing.T, input []byte, pwd string) []byte {
	t.Helper()
	cmd := exec.Command("bash", mustAbs(t, script))
	cmd.Dir = pwd
	cmd.Stdin = bytes.NewReader(input)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Logf("statusline.sh: %v", err)
	}
	return stdout.Bytes()
}

func mustAbs(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestRunWritesTheLine(t *testing.T) {
	var out bytes.Buffer
	if err := Run(strings.NewReader(`{"workspace":{"current_dir":"/nowhere/proj"},"model":{"display_name":"Opus"}}`), &out); err != nil {
		t.Fatal(err)
	}
	want := yellow + "⚡" + green + "➜ " + cyan + "proj" + reset + " " + dim + "|" + reset + " Opus"
	if out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

// TestFormatRound covers printf '%.0f' for each long double; the values that agree across
// them were checked against bash on Linux arm64, the quad 1e300 is its recorded output.
func TestFormatRound(t *testing.T) {
	all := []longDouble{x87Extended, ieeeQuad, ieeeDouble}
	for in, want := range map[string]string{
		"2.5": "2", "3.5": "4", "-0.3": "-0", "-0": "-0", "abc": "0", "12abc": "12", " 7": "7",
		"0x1A": "26", "inf": "inf", "-nan": "-nan", "'A": "65", "'é": "233", "1e5000": "inf",
		"1e-5000": "0", "+4.5": "4", ".5": "0", "5.": "5", "": "0", "'": "0",
		"infinity": "inf", "1e": "1", "0x": "0", "0x1p": "1", "1E+2": "100", "0x1.8p3": "12",
		"-": "0", "-x": "0", "--1": "0", "-in": "0", "-0x": "-0",
	} {
		for _, ld := range all {
			if got := formatRound(in, ld); got != want {
				t.Errorf("formatRound(%q, %v) = %q, want %q", in, ld, got, want)
			}
		}
	}
	for _, tc := range []struct {
		in   string
		ld   longDouble
		want string
	}{
		{"2.5000000000000001", ieeeDouble, "2"},
		{"2.5000000000000001", x87Extended, "3"},
		{"2.5000000000000001", ieeeQuad, "3"},
		{"2.50000000000000000000001", x87Extended, "2"},
		{"2.50000000000000000000001", ieeeQuad, "3"},
		{"1E+1000", ieeeDouble, "inf"},
		{"1e300", ieeeQuad, "1000000000000000000000000000000000041552152361405111863956068954728002352563744306747510067688723680498360520752875407789448823833513346818127487825442852407735980414450310044305337127071764445323263473026410159627178045427605721940015418302077278887782971657143239834636920678627670495998467767271424"},
		{"123456789012345678901234567890.5", ieeeQuad, "123456789012345678901234567890"},
	} {
		if got := formatRound(tc.in, tc.ld); got != tc.want {
			t.Errorf("formatRound(%q, %v) = %q, want %q", tc.in, tc.ld, got, tc.want)
		}
	}
	if got := longDoubleFor("linux", "amd64"); got != x87Extended {
		t.Errorf("linux/amd64: %v", got)
	}
	if got := longDoubleFor("darwin", "arm64"); got != ieeeDouble {
		t.Errorf("darwin/arm64: %v", got)
	}
	if got := longDoubleFor("linux", "arm64"); got != ieeeQuad {
		t.Errorf("linux/arm64: %v", got)
	}
}

// TestJQNumbers checks numbers print as jq 1.8 prints them (checked against jq 1.8.2).
func TestJQNumbers(t *testing.T) {
	for in, want := range map[string]string{
		"42.0": "42.0", "1E2": "1E+2", "0.1e1": "1", "-0": "-0", "1.50E2": "150", "12e-1": "1.2",
		"0.000": "0.000", "-0.0": "-0.0", "0e10": "0E+10", "0.000001": "0.000001",
		"0.0000001": "1E-7", "1.5e300": "1.5E+300", "1e-400": "1E-400", "100E-2": "1.00",
		"0.00001234e2": "0.001234", "123456789012345678901234567890.123": "123456789012345678901234567890.123",
	} {
		if got := canonicalNumber(in); got != want {
			t.Errorf("canonicalNumber(%q) = %q, want %q", in, got, want)
		}
	}
}
