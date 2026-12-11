package tscheckout

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

func newPaths(home string, env map[string]string) paths.Paths {
	e := map[string]string{"HOME": home}
	for k, v := range env {
		e[k] = v
	}
	return paths.New(e, paths.Posix(), nil)
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func wrapperText(home, bin string) string {
	return "#!/bin/sh\nexport AGENT_CONFIG_HOME=" + shellQuote(home) + "\nexport AGENT_CONFIG_BIN_DIR=" + shellQuote(bin) +
		"\nexec node " + shellQuote(home+"/dist/cli.mjs") + " \"$@\"\n"
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// makeCheckout writes a TypeScript-looking checkout at dir.
func makeCheckout(t *testing.T, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, ".git", "HEAD"), "ref\n", 0o644)
	write(t, filepath.Join(dir, "package.json"), `{"name":"agent-config"}`, 0o644)
	write(t, filepath.Join(dir, "dist", "cli.mjs"), "x", 0o644)
}

// makeWrappers writes agent-config, model-ladder and the agi symlink into bin.
func makeWrappers(t *testing.T, home, bin string) {
	t.Helper()
	write(t, filepath.Join(bin, "agent-config"), wrapperText(home, bin), 0o755)
	write(t, filepath.Join(bin, "model-ladder"), wrapperText(home, bin), 0o755)
	if err := os.Symlink("agent-config", filepath.Join(bin, "agi")); err != nil {
		t.Fatal(err)
	}
}

func lookPath(p paths.Paths, name string) string {
	for _, d := range filepath.SplitList(p.Var("PATH")) {
		path := filepath.Join(d, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
			return path
		}
	}
	return ""
}

func itemPaths(pl *Plan, kind Kind) []string {
	var out []string
	for _, it := range pl.Items {
		if it.Kind == kind {
			out = append(out, it.Path)
		}
	}
	return out
}

func TestDefaultLayout(t *testing.T) {
	home := t.TempDir()
	co := filepath.Join(home, ".local", "share", "agent-config")
	bin := filepath.Join(home, ".local", "bin")
	makeCheckout(t, co)
	makeWrappers(t, co, bin)
	shim := filepath.Join(co, "bin", "agi")
	write(t, shim, "#!/bin/sh\n", 0o755)
	p := newPaths(home, map[string]string{"PATH": bin})
	ts := detect.FindTSInstall(p)
	if ts.Checkout != co {
		t.Fatalf("Checkout = %q", ts.Checkout)
	}
	pl, err := NewPlan(p, ts)
	if err != nil {
		t.Fatal(err)
	}
	wantW := []string{filepath.Join(bin, "agi"), filepath.Join(bin, "agent-config"), filepath.Join(bin, "model-ladder")}
	if got := itemPaths(pl, Wrapper); !reflect.DeepEqual(got, wantW) {
		t.Errorf("wrappers = %v, want %v", got, wantW)
	}
	if pl.Items[0].Path != filepath.Join(bin, "agi") {
		t.Errorf("first item = %v", pl.Items[0])
	}
	wantE := []string{filepath.Join(co, ".git"), filepath.Join(co, "dist"), filepath.Join(co, "package.json")}
	gotE := itemPaths(pl, CheckoutEntry)
	sort.Strings(gotE)
	if !reflect.DeepEqual(gotE, wantE) {
		t.Errorf("entries = %v, want %v", gotE, wantE)
	}
	if len(itemPaths(pl, Checkout)) != 0 {
		t.Error("whole checkout planned")
	}
	if want := []string{filepath.Join(co, "bin")}; !reflect.DeepEqual(pl.Kept, want) {
		t.Errorf("Kept = %v, want %v", pl.Kept, want)
	}
	res := pl.Execute()
	if !res.OK() || len(res.Removed) != len(pl.Items) {
		t.Errorf("result = %+v", res)
	}
	if !exists(shim) {
		t.Error("go shim removed")
	}
	if detect.FindTSInstall(p).Found() {
		t.Errorf("still found: %+v", detect.FindTSInstall(p))
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	home := t.TempDir()
	co := filepath.Join(home, ".local", "share", "agent-config")
	bin := filepath.Join(home, ".local", "bin")
	makeCheckout(t, co)
	makeWrappers(t, co, bin)
	p := newPaths(home, map[string]string{"PATH": bin})
	pl, err := NewPlan(p, detect.FindTSInstall(p))
	if err != nil {
		t.Fatal(err)
	}
	lines := pl.Lines(detect.Tildify(p))
	if len(lines) == 0 || !strings.HasPrefix(lines[0], filepath.FromSlash("remove ~/.local/bin/agi")) {
		t.Errorf("lines = %v", lines)
	}
	for _, f := range []string{
		filepath.Join(bin, "agi"), filepath.Join(bin, "agent-config"), filepath.Join(bin, "model-ladder"),
		filepath.Join(co, ".git", "HEAD"), filepath.Join(co, "package.json"), filepath.Join(co, "dist", "cli.mjs"),
	} {
		if !exists(f) {
			t.Errorf("%s missing after dry run", f)
		}
	}
}

func TestPackageManagerShadow(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	co := filepath.Join(home, ".local", "share", "agent-config")
	bin := filepath.Join(home, ".local", "bin")
	brew := filepath.Join(root, "brew", "bin")
	makeCheckout(t, co)
	makeWrappers(t, co, bin)
	write(t, filepath.Join(brew, "agi"), "#!/bin/sh\necho go\n", 0o755)
	p := newPaths(home, map[string]string{"PATH": bin + string(os.PathListSeparator) + brew})
	if got := lookPath(p, "agi"); got != filepath.Join(bin, "agi") {
		t.Fatalf("before: agi = %q", got)
	}
	pl, err := NewPlan(p, detect.FindTSInstall(p))
	if err != nil {
		t.Fatal(err)
	}
	if res := pl.Execute(); !res.OK() {
		t.Fatalf("result = %+v", res)
	}
	if got := lookPath(p, "agi"); got != filepath.Join(brew, "agi") {
		t.Errorf("after: agi = %q", got)
	}
	if data, _ := os.ReadFile(filepath.Join(brew, "agi")); string(data) != "#!/bin/sh\necho go\n" {
		t.Error("brew agi changed")
	}
	if detect.FindTSInstall(p).Found() {
		t.Error("still found")
	}
}

func TestCustomHomeAndBin(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	co := filepath.Join(root, "custom", "ac-home")
	bin := filepath.Join(root, "custom", "bin")
	makeCheckout(t, co)
	makeWrappers(t, co, bin)
	p := newPaths(home, map[string]string{"PATH": bin, "XDG_DATA_HOME": filepath.Join(root, "xdg")})
	ts := detect.FindTSInstall(p)
	pl, err := NewPlan(p, ts)
	if err != nil {
		t.Fatal(err)
	}
	if got := itemPaths(pl, Checkout); !reflect.DeepEqual(got, []string{co}) {
		t.Errorf("checkout items = %v", got)
	}
	if len(pl.Kept) != 0 {
		t.Errorf("Kept = %v", pl.Kept)
	}
	if res := pl.Execute(); !res.OK() {
		t.Fatalf("result = %+v", res)
	}
	if exists(co) {
		t.Error("checkout remains")
	}
	if detect.FindTSInstall(p).Found() {
		t.Error("still found")
	}
}

func TestNonTSWrapperUntouched(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	write(t, filepath.Join(bin, "agent-config"), "#!/bin/sh\necho hi\n", 0o755)
	write(t, filepath.Join(bin, "other"), "#!/bin/sh\necho other\n", 0o755)
	if err := os.Symlink("other", filepath.Join(bin, "agi")); err != nil {
		t.Fatal(err)
	}
	ws := []string{filepath.Join(bin, "agent-config"), filepath.Join(bin, "agi")}
	pl, err := NewPlan(newPaths(home, nil), detect.TSInstall{Wrappers: ws})
	if err != nil {
		t.Fatal(err)
	}
	if !pl.Empty() {
		t.Errorf("items = %v", pl.Items)
	}
	pl.Execute()
	for _, w := range append(ws, filepath.Join(bin, "other")) {
		if !exists(w) {
			t.Errorf("%s removed", w)
		}
	}
}

func TestRefusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, co string)
	}{
		{"no package.json", func(t *testing.T, co string) { os.Remove(filepath.Join(co, "package.json")) }},
		{"other name", func(t *testing.T, co string) {
			write(t, filepath.Join(co, "package.json"), `{"name":"other"}`, 0o644)
		}},
		{"bad json", func(t *testing.T, co string) {
			write(t, filepath.Join(co, "package.json"), `{`, 0o644)
		}},
		{"no .git", func(t *testing.T, co string) { os.RemoveAll(filepath.Join(co, ".git")) }},
		{"cli.mjs symlink", func(t *testing.T, co string) {
			cli := filepath.Join(co, "dist", "cli.mjs")
			real := filepath.Join(filepath.Dir(co), "real.mjs")
			write(t, real, "x", 0o644)
			os.Remove(cli)
			if err := os.Symlink(real, cli); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			co := filepath.Join(root, "ac")
			bin := filepath.Join(root, "bin")
			makeCheckout(t, co)
			makeWrappers(t, co, bin)
			tt.setup(t, co)
			pl, err := NewPlan(newPaths(t.TempDir(), nil), detect.TSInstall{Checkout: co, Wrappers: []string{filepath.Join(bin, "agent-config")}})
			var re *RefusedError
			if !errors.As(err, &re) || pl != nil {
				t.Fatalf("err = %v, plan = %v", err, pl)
			}
			if !strings.HasPrefix(err.Error(), "refusing to remove "+co+": ") {
				t.Errorf("err = %v", err)
			}
			if !exists(co) || !exists(filepath.Join(bin, "agent-config")) {
				t.Error("something removed")
			}
		})
	}
}

func TestRootSymlinkRefused(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	makeCheckout(t, real)
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	_, err := NewPlan(newPaths(t.TempDir(), nil), detect.TSInstall{Checkout: link})
	var re *RefusedError
	if !errors.As(err, &re) || !strings.Contains(re.Reason, "symlink") {
		t.Fatalf("err = %v", err)
	}
	if !exists(filepath.Join(real, "package.json")) {
		t.Error("target touched")
	}
}

func TestSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	co := filepath.Join(root, "ac")
	outside := filepath.Join(root, "outside")
	write(t, filepath.Join(outside, "file"), "keep", 0o644)
	makeCheckout(t, co)
	if err := os.Symlink(outside, filepath.Join(co, "link-out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "file"), filepath.Join(co, "dist", "link")); err != nil {
		t.Fatal(err)
	}
	pl, err := NewPlan(newPaths(t.TempDir(), nil), detect.TSInstall{Checkout: co})
	if err != nil {
		t.Fatal(err)
	}
	if res := pl.Execute(); !res.OK() {
		t.Fatalf("result = %+v", res)
	}
	if exists(co) {
		t.Error("checkout remains")
	}
	if !exists(filepath.Join(outside, "file")) {
		t.Error("outside file removed")
	}
}

func TestHomeAndAncestorRefused(t *testing.T) {
	root := t.TempDir()
	makeCheckout(t, root)
	home := filepath.Join(root, "sub")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]paths.Paths{
		"ancestor": newPaths(home, nil),
		"equal":    newPaths(root, nil),
	} {
		_, err := NewPlan(p, detect.TSInstall{Checkout: root})
		var re *RefusedError
		if !errors.As(err, &re) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if !exists(filepath.Join(root, "package.json")) {
		t.Error("removed")
	}
}

func TestCleanHome(t *testing.T) {
	p := newPaths(t.TempDir(), nil)
	pl, err := NewPlan(p, detect.FindTSInstall(p))
	if err != nil {
		t.Fatal(err)
	}
	if !pl.Empty() || pl.Lines(nil) != nil {
		t.Errorf("plan = %+v", pl)
	}
	res := pl.Execute()
	if !res.OK() || len(res.Removed)+len(res.Skipped) != 0 || len(res.Commands()) != 0 {
		t.Errorf("result = %+v", res)
	}
}

func skipPerms(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("permissions are not enforced")
	}
}

func TestPermissionFailures(t *testing.T) {
	skipPerms(t)
	t.Run("wrapper", func(t *testing.T) {
		root := t.TempDir()
		bin := filepath.Join(root, "bin")
		write(t, filepath.Join(bin, "agent-config"), wrapperText("/h", bin), 0o755)
		w := filepath.Join(bin, "agent-config")
		pl, err := NewPlan(newPaths(t.TempDir(), nil), detect.TSInstall{Wrappers: []string{w}})
		if err != nil {
			t.Fatal(err)
		}
		os.Chmod(bin, 0o555)
		t.Cleanup(func() { os.Chmod(bin, 0o755) })
		res := pl.Execute()
		want := "sudo rm -f -- '" + w + "'"
		if res.OK() || res.Failed[0].Path != w || !reflect.DeepEqual(res.Commands(), []string{want}) {
			t.Errorf("result = %+v", res)
		}
	})
	t.Run("checkout", func(t *testing.T) {
		root := t.TempDir()
		parent := filepath.Join(root, "parent")
		co := filepath.Join(parent, "ac")
		makeCheckout(t, co)
		pl, err := NewPlan(newPaths(t.TempDir(), nil), detect.TSInstall{Checkout: co})
		if err != nil {
			t.Fatal(err)
		}
		os.Chmod(parent, 0o555)
		t.Cleanup(func() { os.Chmod(parent, 0o755) })
		res := pl.Execute()
		want := "sudo rm -rf -- '" + co + "'"
		if res.OK() || res.Failed[0].Path != co || !errors.Is(res.Failed[0].Err, fs.ErrPermission) || !reflect.DeepEqual(res.Commands(), []string{want}) {
			t.Errorf("result = %+v", res)
		}
	})
}

func TestChangedBeforeExecute(t *testing.T) {
	bin := t.TempDir()
	w := filepath.Join(bin, "agent-config")
	write(t, w, wrapperText("/h", bin), 0o755)
	pl, err := NewPlan(newPaths(t.TempDir(), nil), detect.TSInstall{Wrappers: []string{w}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, w, "#!/bin/sh\necho mine\n", 0o755)
	res := pl.Execute()
	if !reflect.DeepEqual(res.Skipped, []string{w}) || len(res.Removed) != 0 || !res.OK() {
		t.Errorf("result = %+v", res)
	}
	if !exists(w) {
		t.Error("file removed")
	}
}

func TestCommandQuoting(t *testing.T) {
	path := "/a/it's here/x"
	if got, want := removeCommand(Wrapper, path, nil), `rm -f -- '/a/it'\''s here/x'`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := removeCommand(Checkout, path, fs.ErrPermission), `sudo rm -rf -- '/a/it'\''s here/x'`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestCheckoutChangedBeforeExecute(t *testing.T) {
	for _, shared := range []bool{true, false} {
		home := t.TempDir()
		co := filepath.Join(home, ".local", "share", "agent-config")
		env := map[string]string{}
		if !shared {
			env["XDG_DATA_HOME"] = filepath.Join(home, "data")
		}
		makeCheckout(t, co)
		if shared {
			write(t, filepath.Join(co, "bin", "agi"), "#!/bin/sh\n", 0o755)
		}
		p := newPaths(home, env)
		w := filepath.Join(home, ".local", "bin", "agent-config")
		write(t, w, wrapperText(co, filepath.Dir(w)), 0o755)
		pl, err := NewPlan(p, detect.TSInstall{Checkout: co, Wrappers: []string{w}})
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(co, "package.json"), `{"name":"mine"}`, 0o644)
		res := pl.Execute()
		if len(res.Removed) != 0 || len(res.Skipped) != len(pl.Items) || res.OK() || len(res.Commands()) != 0 {
			t.Errorf("shared=%v: result = %+v", shared, res)
		}
		if !exists(w) || !exists(filepath.Join(co, ".git", "HEAD")) || !exists(filepath.Join(co, "dist", "cli.mjs")) {
			t.Errorf("shared=%v: checkout touched", shared)
		}
	}
}

// The wrapper names the checkout through a symlinked ~/.local while the data dir uses the real
// path: the Go shim must still be kept.
func TestShimKeptThroughSymlinkedParent(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, "real-local")
	co := filepath.Join(real, "share", "agent-config")
	makeCheckout(t, co)
	shim := filepath.Join(co, "bin", "agi")
	write(t, shim, "#!/bin/sh\n", 0o755)
	if err := os.Symlink(real, filepath.Join(home, ".local")); err != nil {
		t.Fatal(err)
	}
	aliased := filepath.Join(home, ".local", "share", "agent-config")
	for name, pair := range map[string][2]string{
		"checkout aliased": {aliased, filepath.Join(real, "share")},
		"data dir aliased": {co, filepath.Join(home, ".local", "share")},
	} {
		p := newPaths(home, map[string]string{"XDG_DATA_HOME": pair[1]})
		pl, err := NewPlan(p, detect.TSInstall{Checkout: pair[0]})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(itemPaths(pl, Checkout)) != 0 || len(pl.Kept) != 1 {
			t.Fatalf("%s: plan = %+v", name, pl)
		}
		for _, it := range pl.Items {
			if !strings.HasPrefix(it.Path, pair[0]+string(filepath.Separator)) {
				t.Errorf("%s: item %s not spelled under %s", name, it.Path, pair[0])
			}
		}
	}
	p := newPaths(home, map[string]string{"XDG_DATA_HOME": filepath.Join(home, ".local", "share")})
	pl, err := NewPlan(p, detect.TSInstall{Checkout: co})
	if err != nil {
		t.Fatal(err)
	}
	if res := pl.Execute(); !res.OK() {
		t.Fatalf("result = %+v", res)
	}
	if !exists(shim) || exists(filepath.Join(co, "dist")) {
		t.Error("shim removed or checkout left")
	}
}

// The checkout is agi's data dir and bin is a symlink to lib inside it: the bin link, lib and
// the shim behind them stay, and every other TypeScript file goes.
func TestKeepsSymlinkedHookFolder(t *testing.T) {
	home := t.TempDir()
	co := filepath.Join(home, ".local", "share", "agent-config")
	makeCheckout(t, co)
	write(t, filepath.Join(co, "lib", "agi"), "#!/bin/sh\n", 0o755)
	write(t, filepath.Join(co, "src", "index.ts"), "x", 0o644)
	if err := os.Symlink("lib", filepath.Join(co, "bin")); err != nil {
		t.Fatal(err)
	}
	p := newPaths(home, map[string]string{"XDG_DATA_HOME": filepath.Join(home, ".local", "share")})
	pl, err := NewPlan(p, detect.TSInstall{Checkout: co})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range pl.Items {
		if it.Path == filepath.Join(co, "bin") || it.Path == filepath.Join(co, "lib") || it.Path == co {
			t.Errorf("plan removes %s", it.Path)
		}
	}
	if res := pl.Execute(); !res.OK() {
		t.Fatalf("result = %+v", res)
	}
	for _, keep := range []string{filepath.Join(co, "bin"), filepath.Join(co, "lib"), filepath.Join(co, "lib", "agi")} {
		if !exists(keep) {
			t.Errorf("%s removed", keep)
		}
	}
	if fi, err := os.Lstat(filepath.Join(co, "bin")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("bin is no longer a symlink")
	}
	for _, gone := range []string{"dist", "src", ".git", "package.json"} {
		if exists(filepath.Join(co, gone)) {
			t.Errorf("%s left", gone)
		}
	}
}

func TestStateConfigAndShimGuards(t *testing.T) {
	t.Run("state and config", func(t *testing.T) {
		for _, v := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
			root := t.TempDir()
			co := filepath.Join(root, "ac")
			makeCheckout(t, co)
			p := newPaths(t.TempDir(), map[string]string{v: filepath.Join(co, "inner")})
			var re *RefusedError
			if _, err := NewPlan(p, detect.TSInstall{Checkout: co}); !errors.As(err, &re) {
				t.Errorf("%s: err = %v", v, err)
			}
		}
	})
	t.Run("inside shim dir", func(t *testing.T) {
		data := t.TempDir()
		co := filepath.Join(data, "agent-config", "bin", "ac")
		makeCheckout(t, co)
		p := newPaths(t.TempDir(), map[string]string{"XDG_DATA_HOME": data})
		var re *RefusedError
		if _, err := NewPlan(p, detect.TSInstall{Checkout: co}); !errors.As(err, &re) {
			t.Errorf("err = %v", err)
		}
		if !exists(filepath.Join(co, "package.json")) {
			t.Error("removed")
		}
	})
}

func TestWrappersOfAnotherCheckoutLeft(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	makeCheckout(t, a)
	makeCheckout(t, b)
	binA, binB := filepath.Join(root, "binA"), filepath.Join(root, "binB")
	makeWrappers(t, a, binA)
	makeWrappers(t, b, binB)
	gone := filepath.Join(root, "binC", "agent-config")
	write(t, gone, wrapperText(filepath.Join(root, "missing"), filepath.Dir(gone)), 0o755)
	ws := []string{filepath.Join(binA, "agent-config"), filepath.Join(binB, "agent-config"), gone}
	pl, err := NewPlan(newPaths(t.TempDir(), nil), detect.TSInstall{Checkout: a, Wrappers: ws})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pl.Left, []string{filepath.Join(binB, "agent-config")}) {
		t.Errorf("Left = %v", pl.Left)
	}
	if got := itemPaths(pl, Wrapper); !reflect.DeepEqual(got, []string{filepath.Join(binA, "agent-config"), gone}) {
		t.Errorf("wrappers = %v", got)
	}
}
