package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func roundTrip(t *testing.T, src string, opts Options) []byte {
	t.Helper()
	cfg, err := LoadWith(src, opts)
	if err != nil {
		t.Fatalf("LoadWith(%s): %v", src, err)
	}
	dst := filepath.Join(t.TempDir(), "config.json")
	if err := Save(dst, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestFixtures(t *testing.T) {
	wants, err := filepath.Glob("testdata/*.want.json")
	if err != nil || len(wants) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, want := range wants {
		name := strings.TrimSuffix(filepath.Base(want), ".want.json")
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && (name == "fixture-rename" || name == "kick-off") {
				t.Skip("the fixture catalog entries carry POSIX project paths like /work/app; config.go drops a project that filepath.IsAbs rejects, and on Windows /work/app has no drive, so the entry loses its project and the Linux golden cannot be compared (product gap: a rooted drive-less path is dropped) (RIG-113)")
			}
			opts := DefaultOptions()
			if name == "fixture-rename" {
				opts.Renames = map[string]string{"old-kaneo": "kaneo", "old-status": "statusline"}
			}
			wantBytes, err := os.ReadFile(want)
			if err != nil {
				t.Fatal(err)
			}
			got := roundTrip(t, filepath.Join("testdata", name+".json"), opts)
			if string(got) != string(wantBytes) {
				t.Errorf("output differs from %s:\n%s", want, got)
			}
		})
	}
}

func TestCurrentRoundTrips(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture catalog entries carry POSIX project paths like /work/app; config.go drops a project that filepath.IsAbs rejects, and on Windows /work/app has no drive, so the entry loses its project and the Linux golden cannot be compared (product gap: a rooted drive-less path is dropped) (RIG-113)")
	}
	src := filepath.Join("testdata", "current.json")
	orig, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := roundTrip(t, src, DefaultOptions()); string(got) != string(orig) {
		t.Errorf("current.json did not round-trip:\n%s", got)
	}
}

func TestKickOffRenamed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture catalog entries carry POSIX project paths like /work/app; config.go drops a project that filepath.IsAbs rejects, and on Windows /work/app has no drive, so the entry loses its project and the Linux golden cannot be compared (product gap: a rooted drive-less path is dropped) (RIG-113)")
	}
	cfg, err := Load(filepath.Join("testdata", "kick-off.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Catalog) != 2 || cfg.Catalog[0].Item != "brief" {
		t.Fatalf("catalog = %+v", cfg.Catalog)
	}
	e := cfg.Catalog[0]
	if e.Project != "/work/app" || len(e.Runtimes) != 2 {
		t.Errorf("entry = %+v", e)
	}
	if v, ok := e.Settings.Get("a"); !ok || v != "1" {
		t.Errorf("setting a = %q, %v", v, ok)
	}
	if got := RenamedItems["kick-off"]; got != "brief" {
		t.Errorf("RenamedItems[kick-off] = %q", got)
	}
}

func TestLegacyRuntimesSaveTwice(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg, err := Load(filepath.Join("testdata", "legacy-runtimes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(path)
	cfg2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg2); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(path)
	if string(first) != string(second) {
		t.Errorf("second save differs:\n%s\n%s", first, second)
	}
	if strings.Contains(string(second), "\n  \"runtimes\"") {
		t.Error("top-level runtimes written back")
	}
}

func TestParseEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
		minLine int
	}{
		{"null", "null", true, 0},
		{"number", "5", false, DefaultMinLines},
		{"array", "[1]", false, DefaultMinLines},
		{"string", `"x"`, false, DefaultMinLines},
		{"empty", "", false, DefaultMinLines},
		{"trailing", `{} x`, false, DefaultMinLines},
		{"huge minLines", `{"minLines":1e300}`, false, DefaultMinLines},
		{"half minLines", `{"minLines":0.5}`, false, 0},
		{"dup key", `{"minLines":5,"minLines":9}`, false, 9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tt.in), DefaultOptions())
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if !tt.wantErr && cfg.MinLines != tt.minLine {
				t.Errorf("MinLines = %d, want %d", cfg.MinLines, tt.minLine)
			}
		})
	}
}

func TestMissingFileIsDefault(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.Marshal()) != string(Default().Marshal()) {
		t.Error("missing file did not yield defaults")
	}
}

func TestSaveCreatesDirAndOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "config.json")
	if err := Save(path, Default()); err != nil {
		t.Fatal(err)
	}
	c := Default()
	c.MinLines = 7
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(c.Marshal()) {
		t.Error("file not overwritten")
	}
}

func TestWriteString(t *testing.T) {
	in := "\"\\\b\f\n\r\t\x01\x1f<>&\u2028\u2029\x7f\u00e9"
	want := "\"\\\"\\\\\\b\\f\\n\\r\\t\\u0001\\u001f<>&\u2028\u2029\x7f\u00e9\""
	var b strings.Builder
	writeString(&b, in)
	if b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}

func TestSettingsOrdering(t *testing.T) {
	v, err := decodeDocument([]byte(`{"b":"2","10":"ten","a":"1","2":"two","01":"z","n":5,"4294967295":"big"}`))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, s := range settingsOf(v) {
		keys = append(keys, s.Key)
	}
	want := []string{"2", "10", "b", "a", "01", "4294967295"}
	if !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}
	arr, _ := decodeDocument([]byte(`["x",1,"y"]`))
	got := settingsOf(arr)
	if len(got) != 2 || got[1].Key != "2" {
		t.Errorf("array settings = %v", got)
	}
	str, _ := decodeDocument([]byte(`"ab"`))
	if got := settingsOf(str); len(got) != 2 || got[1] != (Setting{"1", "b"}) {
		t.Errorf("string settings = %v", got)
	}
}

func TestSettingsSkipProto(t *testing.T) {
	cfg, err := Parse([]byte(`{"version":1,"catalog":[{"item":"kaneo","settings":{"__proto__":"x","a":"1"}}]}`), DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Catalog) != 1 {
		t.Fatalf("catalog = %+v", cfg.Catalog)
	}
	if got := cfg.Catalog[0].Settings; !slices.Equal(got, Settings{{"a", "1"}}) {
		t.Errorf("settings = %v, want [{a 1}]", got)
	}
}

func TestSettingsSet(t *testing.T) {
	var s Settings
	s.Set("a", "1")
	s.Set("b", "2")
	s.Set("a", "3")
	if v, _ := s.Get("a"); v != "3" || len(s) != 2 {
		t.Errorf("settings = %v", s)
	}
}
