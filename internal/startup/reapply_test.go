package startup

import (
	"bytes"
	"crypto/sha256"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"

	_ "github.com/elvisgastelum/agent-config/internal/items/all"
)

type fileState struct {
	mode  fs.FileMode
	mtime time.Time
	sum   [32]byte
}

// tree records mode, mtime and content of every file under root.
func tree(t *testing.T, root string) map[string]fileState {
	t.Helper()
	out := map[string]fileState{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if runtime.GOOS == "windows" {
			// On Windows the FileInfo cached in the directory entry can carry stale times, so take a fresh
			// one from Lstat; mtime is kept so that a rewrite is still seen.
			info, err = os.Lstat(path)
		}
		if err != nil {
			return err
		}
		st := fileState{mode: info.Mode(), mtime: info.ModTime()}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			st.sum = sha256.Sum256(data)
		}
		out[path] = st
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// install saves the model ladder for claude at user scope as version v.
func install(t *testing.T, home, v string) *app.App {
	t.Helper()
	a := app.New(paths.New(map[string]string{"HOME": home}, paths.Posix(), nil))
	a.Engine.Version = v
	a.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	apply(t, a, func(cfg *config.Config) (app.Plan, error) {
		return a.PlanInstall(cfg, "", app.InstallOptions{Runtimes: []string{"claude"}})
	})
	return a
}

func apply(t *testing.T, a *app.App, plan func(*config.Config) (app.Plan, error)) {
	t.Helper()
	cfg, err := a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	pl, err := plan(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Apply(cfg, pl)
	if err != nil || len(res.Errors) > 0 {
		t.Fatalf("apply: %v %v", err, res.Errors)
	}
}

// at is the same install seen by a binary of version v.
func at(a *app.App, v string) *app.App {
	b := app.New(a.Paths())
	b.Engine.Version = v
	b.LookPath = a.LookPath
	return b
}

func readMarker(t *testing.T, a *app.App) Marker {
	t.Helper()
	m, ok, err := ReadMarker(a.Paths())
	if err != nil || !ok {
		t.Fatalf("marker: ok=%v err=%v", ok, err)
	}
	return m
}

func reapply(t *testing.T, a *app.App) string {
	t.Helper()
	var w bytes.Buffer
	if err := Reapply(a, &w); err != nil {
		t.Fatal(err)
	}
	return w.String()
}

func TestMarkerRoundTrip(t *testing.T) {
	p := newPaths(t.TempDir())
	if err := WriteMarker(p, "0.31.0"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(MarkerPath(p))
	if err != nil || string(data) != `{"format":1,"version":"0.31.0"}`+"\n" {
		t.Fatalf("content = %q, %v", data, err)
	}
	m, ok, err := ReadMarker(p)
	if err != nil || !ok || m != (Marker{Format: 1, Version: "0.31.0"}) {
		t.Errorf("read = %+v %v %v", m, ok, err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(MarkerPath(p)), "*.tmp"))
	if len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestMarkerMissingOrCorrupt(t *testing.T) {
	p := newPaths(t.TempDir())
	if _, ok, err := ReadMarker(p); ok || err != nil {
		t.Errorf("missing: ok=%v err=%v", ok, err)
	}
	if err := os.MkdirAll(filepath.Dir(MarkerPath(p)), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"not json", "", `{"format":1}`, `{"format":1,"version":""}`} {
		if err := os.WriteFile(MarkerPath(p), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := ReadMarker(p); ok || err != nil {
			t.Errorf("%q: ok=%v err=%v", content, ok, err)
		}
	}
}

func TestReapplyAfterUpgrade(t *testing.T) {
	home := t.TempDir()
	old := install(t, home, "0.30.0")
	agent := filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")
	want, err := os.ReadFile(agent)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(agent); err != nil {
		t.Fatal(err)
	}
	a := at(old, "0.31.0")
	out := reapply(t, a)
	if !strings.Contains(out, "agent-config: re-applied the configuration for 0.31.0 after an upgrade: user scope\n") {
		t.Errorf("stderr = %q", out)
	}
	if got, err := os.ReadFile(agent); err != nil || !bytes.Equal(got, want) {
		t.Errorf("agent not restored: %v", err)
	}
	if m := readMarker(t, a); m.Version != "0.31.0" {
		t.Errorf("marker = %+v", m)
	}
	before := tree(t, home)
	if out := reapply(t, a); out != "" {
		t.Errorf("second run printed %q", out)
	}
	if after := tree(t, home); !reflect.DeepEqual(before, after) {
		t.Error("second run changed the tree")
	}
}

func TestReapplyUnchangedPrintsNothingButStamps(t *testing.T) {
	home := t.TempDir()
	a := at(install(t, home, "0.30.0"), "0.31.0")
	if out := reapply(t, a); out != "" {
		t.Errorf("printed %q", out)
	}
	if m := readMarker(t, a); m.Version != "0.31.0" {
		t.Errorf("marker = %+v", m)
	}
}

func TestReapplySameVersionChangesNothing(t *testing.T) {
	home := t.TempDir()
	a := install(t, home, "0.31.0")
	if err := WriteMarker(a.Paths(), "0.31.0"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, home)
	if out := reapply(t, a); out != "" {
		t.Errorf("printed %q", out)
	}
	if !reflect.DeepEqual(before, tree(t, home)) {
		t.Error("tree changed")
	}
}

func TestReapplyOlderBinaryLeavesMarker(t *testing.T) {
	home := t.TempDir()
	a := install(t, home, "0.30.0")
	if err := WriteMarker(a.Paths(), "0.32.0"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, home)
	for _, v := range []string{"0.31.0", "0.32.0"} {
		if out := reapply(t, at(a, v)); out != "" {
			t.Errorf("%s printed %q", v, out)
		}
		if !reflect.DeepEqual(before, tree(t, home)) {
			t.Errorf("%s changed the tree", v)
		}
	}
	if m := readMarker(t, a); m.Version != "0.32.0" {
		t.Errorf("marker = %+v", m)
	}
}

func TestReapplySkipsTSEraRecord(t *testing.T) {
	home := t.TempDir()
	old := install(t, home, "0.30.0")
	file := old.Paths().StatePaths().Manifest
	m, err := manifest.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	v := "0.26.0"
	m.Records = append(m.Records, &manifest.Record{Kind: manifest.KindFile, Runtime: "claude", Component: "c", Path: "/p", Label: "l", Version: &v})
	if err := manifest.Save(file, m); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, home)
	if out := reapply(t, at(old, "0.31.0")); out != "" {
		t.Errorf("printed %q", out)
	}
	if !reflect.DeepEqual(before, tree(t, home)) {
		t.Error("tree changed")
	}
	if _, err := os.Stat(MarkerPath(old.Paths())); !os.IsNotExist(err) {
		t.Errorf("marker written: %v", err)
	}
}

func TestReapplyEmptyCatalog(t *testing.T) {
	home := t.TempDir()
	old := install(t, home, "0.30.0")
	cfg, err := old.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Catalog = nil
	if err := old.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	before := tree(t, home)
	if out := reapply(t, at(old, "0.31.0")); out != "" {
		t.Errorf("printed %q", out)
	}
	if !reflect.DeepEqual(before, tree(t, home)) {
		t.Error("tree changed")
	}
}

func TestReapplyGoneProject(t *testing.T) {
	home := t.TempDir()
	old := install(t, home, "0.30.0")
	project := t.TempDir()
	apply(t, old, func(cfg *config.Config) (app.Plan, error) {
		return old.PlanInstall(cfg, "commit", app.InstallOptions{Project: &project, Runtimes: []string{"claude"}})
	})
	if err := os.RemoveAll(project); err != nil {
		t.Fatal(err)
	}
	// A deleted user-scope file makes the first re-apply a real one.
	if err := os.Remove(filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")); err != nil {
		t.Fatal(err)
	}
	a := at(old, "0.31.0")
	// A review agent file without frontmatter plans its model op as a skip.
	if err := os.WriteFile(filepath.Join(home, ".claude", "agents", "ladder-reviewer-balanced.md"), []byte("no frontmatter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	skips := 0
	for _, o := range plan.Ops {
		if o.Action == ops.ActionSkip {
			skips++
		}
	}
	if skips == 0 {
		t.Fatal("plan has no skip")
	}
	out := reapply(t, a)
	if strings.Count(out, "re-applied") != 1 {
		t.Errorf("first run stderr = %q", out)
	}
	if m := readMarker(t, a); m.Version != "0.31.0" {
		t.Fatalf("marker = %+v", m)
	}
	before := tree(t, home)
	if out := reapply(t, a); out != "" {
		t.Errorf("second run printed %q", out)
	}
	if !reflect.DeepEqual(before, tree(t, home)) {
		t.Error("second run changed the tree")
	}
}

func TestReapplyNewerMarkerFormatLeftAlone(t *testing.T) {
	home := t.TempDir()
	old := install(t, home, "0.30.0")
	file := MarkerPath(old.Paths())
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"format":2,"version":"0.30.0"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, home)
	if out := reapply(t, at(old, "0.31.0")); out != "" {
		t.Errorf("printed %q", out)
	}
	if !reflect.DeepEqual(before, tree(t, home)) {
		t.Error("tree changed")
	}
}

func TestReapplyUnparsableBinaryVersion(t *testing.T) {
	home := t.TempDir()
	old := install(t, home, "0.30.0")
	if err := os.Remove(filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, home)
	if out := reapply(t, at(old, "dev")); out != "" {
		t.Errorf("printed %q", out)
	}
	if !reflect.DeepEqual(before, tree(t, home)) {
		t.Error("tree changed")
	}
}
