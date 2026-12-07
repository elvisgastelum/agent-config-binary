package paths

import (
	"encoding/json"
	"os"
	"reflect"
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
				if got != want {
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
	if got := p.ClaudeDir(); got != "/fallback/.claude" {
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
	if got := p.CodexDir(); got != "/home/u/.codex" {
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
	if got := p.DataDir(); got != "/h/.local/share/agent-config" {
		t.Errorf("default DataDir = %q", got)
	}
	p = New(map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/x"}, Posix(), nil)
	if got := p.DataDir(); got != "/x/agent-config" {
		t.Errorf("XDG DataDir = %q", got)
	}
}
