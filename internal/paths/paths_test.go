package paths

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type want struct {
	Home       string `json:"home"`
	StatePaths struct {
		Dir      string `json:"dir"`
		Manifest string `json:"manifest"`
		Backups  string `json:"backups"`
	} `json:"statePaths"`
	BriefsDir      string `json:"briefsDir"`
	ConfigPath     string `json:"configPath"`
	ClaudeDir      string `json:"claudeDir"`
	ClaudeJSONPath string `json:"claudeJsonPath"`
	OpencodeDir    string `json:"opencodeDir"`
	CodexDir       string `json:"codexDir"`
	PiDir          string `json:"piDir"`
	LegacyDirs     struct {
		State  string `json:"state"`
		Config string `json:"config"`
	} `json:"legacyDirs"`
	RuntimeDir map[tiers.Runtime]string `json:"runtimeDir"`
}

type fixture struct {
	LegacyName string                   `json:"legacyName"`
	RuntimeBin map[tiers.Runtime]string `json:"runtimeBin"`
	Cases      []struct {
		Name string            `json:"name"`
		Env  map[string]string `json:"env"`
		Want want              `json:"want"`
	} `json:"cases"`
}

func fallback() string { return "/fallback" }

func TestFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/paths.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.LegacyName != LegacyName {
		t.Errorf("legacyName: got %q, want %q", LegacyName, f.LegacyName)
	}
	if !reflect.DeepEqual(RuntimeBin, f.RuntimeBin) {
		t.Errorf("runtimeBin: got %v, want %v", RuntimeBin, f.RuntimeBin)
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			p := New(c.Env, Posix(), fallback)
			w := c.Want
			check := func(name, got, want string) {
				t.Helper()
				if filepath.ToSlash(got) != want {
					t.Errorf("%s: got %q, want %q", name, got, want)
				}
			}
			check("Home", p.Home(), w.Home)
			sp := p.StatePaths()
			check("StatePaths.Dir", sp.Dir, w.StatePaths.Dir)
			check("StatePaths.Manifest", sp.Manifest, w.StatePaths.Manifest)
			check("StatePaths.Backups", sp.Backups, w.StatePaths.Backups)
			check("BriefsDir", p.BriefsDir(), w.BriefsDir)
			check("ConfigPath", p.ConfigPath(), w.ConfigPath)
			check("ClaudeDir", p.ClaudeDir(), w.ClaudeDir)
			check("ClaudeJSONPath", p.ClaudeJSONPath(), w.ClaudeJSONPath)
			check("OpencodeDir", p.OpencodeDir(), w.OpencodeDir)
			check("CodexDir", p.CodexDir(), w.CodexDir)
			check("PiDir", p.PiDir(), w.PiDir)
			ld := p.LegacyDirs()
			check("LegacyDirs.State", ld.State, w.LegacyDirs.State)
			check("LegacyDirs.Config", ld.Config, w.LegacyDirs.Config)
			if len(w.RuntimeDir) != len(tiers.Runtimes) {
				t.Errorf("runtimeDir: fixture has %d runtimes, Go has %d", len(w.RuntimeDir), len(tiers.Runtimes))
			}
			for _, r := range tiers.Runtimes {
				check("RuntimeDir("+string(r)+")", p.RuntimeDir(r), w.RuntimeDir[r])
			}
			check("RuntimeDir(unknown)", p.RuntimeDir("gemini"), "")
		})
	}
}

func TestHomeFallback(t *testing.T) {
	p := New(map[string]string{"HOME": ""}, Posix(), fallback)
	if got := p.Home(); got != "/fallback" {
		t.Errorf("Home = %q, want /fallback", got)
	}
	if got := filepath.ToSlash(p.ClaudeDir()); got != "/fallback/.claude" {
		t.Errorf("ClaudeDir = %q", got)
	}
	if got := New(nil, Posix(), nil).Home(); got != "" {
		t.Errorf("nil homeDir: Home = %q, want empty", got)
	}
}

func TestSetting(t *testing.T) {
	p := New(map[string]string{"AGENT_CONFIG_X": "new", "MODEL_LADDER_X": "old", "MODEL_LADDER_Y": "old"}, Posix(), nil)
	if got := p.Setting("X"); got != "new" {
		t.Errorf("Setting(X) = %q, want new", got)
	}
	if got := p.Setting("Y"); got != "" {
		t.Errorf("Setting(Y) = %q, want empty (no legacy fallback)", got)
	}
	empty := New(map[string]string{"AGENT_CONFIG_X": "", "MODEL_LADDER_X": "old"}, Posix(), nil)
	if got := empty.Setting("X"); got != "" {
		t.Errorf("empty Setting(X) = %q, want empty", got)
	}
}

func TestLegacySettings(t *testing.T) {
	p := New(map[string]string{
		"MODEL_LADDER_B": "1", "MODEL_LADDER_A": "1", "MODEL_LADDER_EMPTY": "",
		"AGENT_CONFIG_C": "1", "OTHER": "1",
	}, Posix(), nil)
	want := []string{"MODEL_LADDER_A", "MODEL_LADDER_B"}
	if got := p.LegacySettings(); !reflect.DeepEqual(got, want) {
		t.Errorf("LegacySettings = %v, want %v", got, want)
	}
	if got := New(nil, Posix(), nil).LegacySettings(); len(got) != 0 {
		t.Errorf("LegacySettings on empty env = %v", got)
	}
}

func TestNewCopiesEnv(t *testing.T) {
	env := map[string]string{"HOME": "/home/u"}
	p := New(env, Posix(), nil)
	env["HOME"] = "/other"
	env["CODEX_HOME"] = "/c"
	if got := p.Home(); got != "/home/u" {
		t.Errorf("Home = %q after mutation", got)
	}
	if got := filepath.ToSlash(p.CodexDir()); got != "/home/u/.codex" {
		t.Errorf("CodexDir = %q after mutation", got)
	}
}

func TestEnviron(t *testing.T) {
	p := New(map[string]string{"PATH": "/bin", "GIT_DIR": "/g", "EMPTY": ""}, Posix(), nil)
	if got, want := p.Environ(), []string{"EMPTY=", "GIT_DIR=/g", "PATH=/bin"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Environ = %q, want %q", got, want)
	}
}

func TestDataDir(t *testing.T) {
	p := New(map[string]string{"HOME": "/h"}, Posix(), nil)
	if got := filepath.ToSlash(p.DataDir()); got != "/h/.local/share/agent-config" {
		t.Errorf("default DataDir = %q", got)
	}
	p = New(map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/x"}, Posix(), nil)
	if got := filepath.ToSlash(p.DataDir()); got != "/x/agent-config" {
		t.Errorf("XDG DataDir = %q", got)
	}
}

func TestWindowsPlatform(t *testing.T) {
	const home = `C:\Users\Jane Doe`
	base := map[string]string{"USERPROFILE": home, "HOME": "/home/other"}
	with := func(kv ...string) map[string]string {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			env[kv[i]] = kv[i+1]
		}
		return env
	}
	cases := []struct {
		name string
		env  map[string]string
		got  func(Paths) string
		want string
	}{
		{"Home", base, Paths.Home, home},
		{"ClaudeDir", base, Paths.ClaudeDir, home + `\.claude`},
		{"ClaudeJSONPath", base, Paths.ClaudeJSONPath, home + `\.claude.json`},
		{"OpencodeDir", base, Paths.OpencodeDir, home + `\.config\opencode`},
		{"CodexDir", base, Paths.CodexDir, home + `\.codex`},
		{"PiDir", base, Paths.PiDir, home + `\.pi\agent`},
		{"StatePaths.Dir", base, func(p Paths) string { return p.StatePaths().Dir }, home + `\.local\state\agent-config`},
		{"StatePaths.Manifest", base, func(p Paths) string { return p.StatePaths().Manifest }, home + `\.local\state\agent-config\manifest.json`},
		{"StatePaths.Backups", base, func(p Paths) string { return p.StatePaths().Backups }, home + `\.local\state\agent-config\backups`},
		{"ConfigPath", base, Paths.ConfigPath, home + `\.config\agent-config\config.json`},
		{"DataDir", base, Paths.DataDir, home + `\.local\share\agent-config`},
		{"CLAUDE_CONFIG_DIR dir", with("CLAUDE_CONFIG_DIR", `D:\claude`), Paths.ClaudeDir, `D:\claude`},
		{"CLAUDE_CONFIG_DIR json", with("CLAUDE_CONFIG_DIR", `D:\claude`), Paths.ClaudeJSONPath, `D:\claude\.claude.json`},
		{"CODEX_HOME", with("CODEX_HOME", `D:\codex`), Paths.CodexDir, `D:\codex`},
		{"PI_CODING_AGENT_DIR", with("PI_CODING_AGENT_DIR", `D:\pi`), Paths.PiDir, `D:\pi`},
		{"XDG_STATE_HOME", with("XDG_STATE_HOME", `D:\state`), func(p Paths) string { return p.StatePaths().Manifest }, `D:\state\agent-config\manifest.json`},
		{"XDG_CONFIG_HOME", with("XDG_CONFIG_HOME", `D:\cfg`), Paths.ConfigPath, `D:\cfg\agent-config\config.json`},
		{"XDG_CONFIG_HOME opencode", with("XDG_CONFIG_HOME", `D:\cfg`), Paths.OpencodeDir, `D:\cfg\opencode`},
		{"XDG_DATA_HOME", with("XDG_DATA_HOME", `D:\data`), Paths.DataDir, `D:\data\agent-config`},
		{"empty USERPROFILE falls back", with("USERPROFILE", ""), Paths.Home, `C:\Fallback`},
		{"empty USERPROFILE ClaudeDir", with("USERPROFILE", ""), Paths.ClaudeDir, `C:\Fallback\.claude`},
		{"HOME alone is ignored", map[string]string{"HOME": "/home/other"}, Paths.Home, `C:\Fallback`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := New(c.env, Windows(), func() string { return `C:\Fallback` })
			if got := c.got(p); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	if got := Windows(); got.Name != "windows" || got.HomeVar != "USERPROFILE" {
		t.Errorf("Windows() = %+v", got)
	}
}

func TestCurrentPlatform(t *testing.T) {
	want := "posix"
	if runtime.GOOS == "windows" {
		want = "windows"
	}
	if got := Current().Name; got != want {
		t.Errorf("Current().Name = %q, want %q", got, want)
	}
}

func TestWindowsJoin(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"", ""}, ""},
		{[]string{`C:\Users\x`, ".claude"}, `C:\Users\x\.claude`},
		{[]string{`C:\Users\x\`, ".claude"}, `C:\Users\x\.claude`},
		{[]string{"C:/Users/x", "a", "b"}, `C:\Users\x\a\b`},
		{[]string{`C:\`}, `C:\`},
		{[]string{`C:\`, "a"}, `C:\a`},
		{[]string{`\\server\share`, "dir", "f"}, `\\server\share\dir\f`},
		{[]string{`C:\a`, "", "b"}, `C:\a\b`},
		{[]string{`C:\a\\b`, `\c`}, `C:\a\b\c`},
		{[]string{"a"}, "a"},
	}
	for _, c := range cases {
		if got := windowsJoin(c.in...); got != c.want {
			t.Errorf("windowsJoin(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
