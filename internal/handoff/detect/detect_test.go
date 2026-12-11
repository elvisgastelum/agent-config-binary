package detect

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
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

func sq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func wrapperText(home, bin string) string {
	return "#!/bin/sh\nexport AGENT_CONFIG_HOME=" + sq(home) + "\nexport AGENT_CONFIG_BIN_DIR=" + sq(bin) +
		"\nexec node " + sq(home+"/dist/cli.mjs") + " \"$@\"\n"
}

func writeManifest(t *testing.T, p paths.Paths, records string) {
	t.Helper()
	write(t, p.StatePaths().Manifest, `{"version":1,"records":[`+records+`]}`, 0o644)
}

func rec(extra string) string {
	return `{"kind":"file","runtime":"claude","component":"c","path":"/p","label":"l"` + extra + `}`
}

func TestTSRecords(t *testing.T) {
	tests := []struct {
		name, extra string
		want        int
	}{
		{"0.26.0", `,"version":"0.26.0"`, 1},
		{"alpha", `,"version":"0.30.0-alpha.1"`, 0},
		{"dev", `,"version":"0.30.0-dev"`, 0},
		{"go", `,"version":"0.30.0"`, 0},
		{"nil", ``, 0},
		{"garbage", `,"version":"garbage"`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPaths(t.TempDir(), nil)
			writeManifest(t, p, rec(tt.extra))
			if got := FindTSInstall(p).TSRecords; got != tt.want {
				t.Errorf("TSRecords = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestNodeHooks(t *testing.T) {
	hook := func(cmd string) string {
		return `{"kind":"json-hook","runtime":"claude","component":"c","path":"/p","label":"l","event":"PreToolUse","command":` + jsonString(cmd) + `}`
	}
	status := func(cmd string) string {
		return `{"kind":"json-set","runtime":"claude","component":"c","path":"/p","label":"l","pointer":["statusLine"],"value":{"type":"command","command":` + jsonString(cmd) + `}}`
	}
	tests := []struct {
		name, rec string
		want      int
	}{
		{"node quoted", hook(`node "/h/.claude/hooks/agent-config/read-guard.mjs"`), 1},
		{"node var", hook(`node "$CLAUDE_PROJECT_DIR/.claude/hooks/agent-config/commit-guard.mjs"`), 1},
		{"abs node", hook(`/usr/bin/node x.js`), 1},
		{"statusline", status(`node /x/statusline.mjs`), 1},
		{"agi hook", hook(`agi hook read-guard`), 0},
		{"shim", hook(`"/h/.local/share/agent-config/bin/agi" hook read-guard`), 0},
		{"shim statusline", status(`"/h/.local/share/agent-config/bin/agi" statusline`), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPaths(t.TempDir(), nil)
			writeManifest(t, p, tt.rec)
			if got := FindTSInstall(p).NodeHooks; got != tt.want {
				t.Errorf("NodeHooks = %d, want %d", got, tt.want)
			}
		})
	}
}

func jsonString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func TestCheckout(t *testing.T) {
	t.Run("default folder", func(t *testing.T) {
		home := t.TempDir()
		def := filepath.Join(home, ".local", "share", "agent-config")
		write(t, filepath.Join(def, "dist", "cli.mjs"), "x", 0o644)
		bin := filepath.Join(home, ".local", "bin")
		write(t, filepath.Join(bin, "agent-config"), wrapperText(def, bin), 0o755)
		if err := os.Symlink("agent-config", filepath.Join(bin, "agi")); err != nil {
			t.Fatal(err)
		}
		got := FindTSInstall(newPaths(home, nil))
		if got.Checkout != def {
			t.Errorf("Checkout = %q", got.Checkout)
		}
		want := []string{filepath.Join(bin, "agent-config"), filepath.Join(bin, "agi")}
		if !reflect.DeepEqual(got.Wrappers, want) {
			t.Errorf("Wrappers = %v, want %v", got.Wrappers, want)
		}
	})
	t.Run("custom home and bin via PATH", func(t *testing.T) {
		root := t.TempDir()
		tsHome := filepath.Join(root, "custom home's")
		bin := filepath.Join(root, "my bin's")
		write(t, filepath.Join(tsHome, "dist", "cli.mjs"), "x", 0o644)
		write(t, filepath.Join(bin, "agent-config"), wrapperText(tsHome, bin), 0o755)
		got := FindTSInstall(newPaths(t.TempDir(), map[string]string{"PATH": bin}))
		if got.Checkout != tsHome {
			t.Errorf("Checkout = %q, want %q", got.Checkout, tsHome)
		}
		if want := []string{filepath.Join(bin, "agent-config")}; !reflect.DeepEqual(got.Wrappers, want) {
			t.Errorf("Wrappers = %v", got.Wrappers)
		}
	})
	t.Run("wrapper before a package manager agi", func(t *testing.T) {
		root := t.TempDir()
		tsHome := filepath.Join(root, "ts")
		bin := filepath.Join(root, "bin")
		other := filepath.Join(root, "other")
		write(t, filepath.Join(tsHome, "dist", "cli.mjs"), "x", 0o644)
		write(t, filepath.Join(bin, "agent-config"), wrapperText(tsHome, bin), 0o755)
		write(t, filepath.Join(bin, "agi"), wrapperText(tsHome, bin), 0o755)
		write(t, filepath.Join(other, "agi"), "\x7fELF binary", 0o755)
		got := FindTSInstall(newPaths(t.TempDir(), map[string]string{"PATH": bin + string(os.PathListSeparator) + other}))
		want := []string{filepath.Join(bin, "agent-config"), filepath.Join(bin, "agi")}
		if got.Checkout != tsHome || !reflect.DeepEqual(got.Wrappers, want) {
			t.Errorf("got %+v, want wrappers %v", got, want)
		}
	})
	t.Run("wrappers in the bin dir a wrapper names", func(t *testing.T) {
		root := t.TempDir()
		tsHome := filepath.Join(root, "ts")
		onPath := filepath.Join(root, "path")
		bin := filepath.Join(root, "bin")
		write(t, filepath.Join(tsHome, "dist", "cli.mjs"), "x", 0o644)
		write(t, filepath.Join(onPath, "agent-config"), wrapperText(tsHome, bin), 0o755)
		write(t, filepath.Join(bin, "model-ladder"), wrapperText(tsHome, bin), 0o755)
		got := FindTSInstall(newPaths(t.TempDir(), map[string]string{"PATH": onPath}))
		want := []string{filepath.Join(bin, "model-ladder"), filepath.Join(onPath, "agent-config")}
		if got.Checkout != tsHome || !reflect.DeepEqual(got.Wrappers, want) {
			t.Errorf("got %+v, want wrappers %v", got, want)
		}
	})
	t.Run("go shim is not a checkout", func(t *testing.T) {
		home := t.TempDir()
		shim := filepath.Join(home, ".local", "share", "agent-config", "bin")
		write(t, filepath.Join(shim, "agi"), hookcmd.ShimScript(filepath.Join(shim, "agi"), hookcmd.DefaultBinDirs(newPaths(home, nil))), 0o755)
		got := FindTSInstall(newPaths(home, map[string]string{"PATH": shim}))
		if got.Found() {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("non TS script is ignored", func(t *testing.T) {
		bin := t.TempDir()
		write(t, filepath.Join(bin, "agent-config"), "#!/bin/sh\necho hi\n", 0o755)
		if got := FindTSInstall(newPaths(t.TempDir(), map[string]string{"PATH": bin})); got.Found() {
			t.Errorf("got %+v", got)
		}
	})
}

func TestOlderLayout(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, home string) map[string]string
		found bool
	}{
		{"config dir", func(t *testing.T, home string) map[string]string {
			write(t, filepath.Join(home, ".config", "model-ladder", "x"), "", 0o644)
			return nil
		}, true},
		{"state dir", func(t *testing.T, home string) map[string]string {
			write(t, filepath.Join(home, ".local", "state", "model-ladder", "x"), "", 0o644)
			return nil
		}, true},
		{"install home", func(t *testing.T, home string) map[string]string {
			write(t, filepath.Join(home, ".local", "share", "model-ladder", "x"), "", 0o644)
			return nil
		}, true},
		{"env", func(t *testing.T, home string) map[string]string {
			return map[string]string{"MODEL_LADDER_HOME": "/x"}
		}, true},
		{"delegated marker", func(t *testing.T, home string) map[string]string {
			return map[string]string{"MODEL_LADDER_DELEGATED": "1"}
		}, false},
		{"kick-off catalog entry", func(t *testing.T, home string) map[string]string {
			write(t, filepath.Join(home, ".config", "agent-config", "config.json"), `{"catalog":[{"id":"kick-off"}]}`, 0o644)
			return nil
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			l := FindOlderLayout(newPaths(home, tt.setup(t, home)))
			if l.Found() != tt.found {
				t.Errorf("Found = %v: %+v", l.Found(), l)
			}
		})
	}
}

func TestMessage(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".config", "model-ladder", "x"), "", 0o644)
	write(t, filepath.Join(home, ".local", "state", "model-ladder", "x"), "", 0o644)
	write(t, filepath.Join(home, ".local", "share", "model-ladder", "x"), "", 0o644)
	p := newPaths(home, map[string]string{"MODEL_LADDER_HOME": "/x"})
	got := FindOlderLayout(p).Message(Tildify(p))
	if runtime.GOOS == "windows" {
		// Tildify keeps the native separator after the ~; the golden text uses forward slashes.
		got = strings.ReplaceAll(got, `\`, "/")
	}
	want := "error: this is an agent-config layout older than 0.26, which agi does not migrate; nothing was changed.\n" +
		"  found: ~/.config/model-ladder, ~/.local/state/model-ladder, MODEL_LADDER_HOME, ~/.local/share/model-ladder\n" +
		"  fix: unset MODEL_LADDER_HOME\n" +
		"  fix: if the TypeScript install is already 0.26, move these aside: ~/.config/model-ladder ~/.local/state/model-ladder ~/.local/share/model-ladder\n" +
		"  fix: else update the TypeScript install to v0.26.0:\n" +
		"    " + TSInstallCommand + "\n" +
		"  then install agi with the Go installer:\n" +
		"    curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSummaryAndNotice(t *testing.T) {
	home := t.TempDir()
	def := filepath.Join(home, ".local", "share", "agent-config")
	bin := filepath.Join(home, ".local", "bin")
	write(t, filepath.Join(def, "dist", "cli.mjs"), "x", 0o644)
	write(t, filepath.Join(bin, "agent-config"), wrapperText(def, bin), 0o755)
	write(t, filepath.Join(bin, "agi"), wrapperText(def, bin), 0o755)
	p := newPaths(home, nil)
	writeManifest(t, p, `{"kind":"json-hook","runtime":"claude","component":"c","path":"/p","label":"l","event":"E","command":"node a.mjs","version":"0.26.0"},`+
		`{"kind":"file","runtime":"claude","component":"c","path":"/p","label":"l","version":"0.26.0"}`)
	ts := FindTSInstall(p)
	if !ts.Found() {
		t.Fatal("not found")
	}
	sum := "2 records from the TypeScript CLI, 1 node hook command, checkout ~/.local/share/agent-config, wrappers ~/.local/bin/agent-config ~/.local/bin/agi"
	norm := func(s string) string {
		if runtime.GOOS == "windows" {
			return strings.ReplaceAll(s, `\`, "/")
		}
		return s
	}
	if got := norm(ts.Summary(Tildify(p))); got != sum {
		t.Errorf("Summary = %q", got)
	}
	want := "agent-config: notice: a TypeScript agent-config install is not taken over yet (" + sum + "); run `agi finish-upgrade` to finish the upgrade\n"
	if got := norm(ts.Notice(Tildify(p))); got != want {
		t.Errorf("Notice = %q", got)
	}
	if (TSInstall{}).Found() {
		t.Error("empty TSInstall Found")
	}
}

func TestMessageEnvOnly(t *testing.T) {
	p := newPaths(t.TempDir(), map[string]string{"MODEL_LADDER_HOME": "/x"})
	got := FindOlderLayout(p).Message(Tildify(p))
	want := "error: this is an agent-config layout older than 0.26, which agi does not migrate; nothing was changed.\n" +
		"  found: MODEL_LADDER_HOME\n" +
		"  fix: unset MODEL_LADDER_HOME\n" +
		"  fix: update the TypeScript install to v0.26.0:\n" +
		"    " + TSInstallCommand + "\n" +
		"  then install agi with the Go installer:\n" +
		"    " + GoInstallCommand + "\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestIsWrapper(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "agent-config"), wrapperText("/h", dir), 0o755)
	write(t, filepath.Join(dir, "other"), "#!/bin/sh\necho hi\n", 0o755)
	if err := os.Symlink("agent-config", filepath.Join(dir, "agi")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"agent-config": true, "agi": true, "other": false, "link": false, "missing": false} {
		if got := IsWrapper(filepath.Join(dir, name)); got != want {
			t.Errorf("IsWrapper(%s) = %v, want %v", name, got, want)
		}
	}
}

func TestWrapperPathGitBash(t *testing.T) {
	saved := goos
	t.Cleanup(func() { goos = saved })
	cases := map[string]string{
		"/c/Users/me/.local/share/agent-config": `C:\Users\me\.local\share\agent-config`,
		"/d":                                    `D:\`,
		"/d/":                                   `D:\`,
		`C:\Users\me`:                           `C:\Users\me`,
		"/tmp/x":                                "/tmp/x",
		"rel/x":                                 "rel/x",
	}
	goos = "windows"
	for in, want := range cases {
		if got := wrapperPath(in); got != want {
			t.Errorf("windows: wrapperPath(%q) = %q, want %q", in, got, want)
		}
	}
	goos = "linux"
	for in := range cases {
		if got := wrapperPath(in); got != in {
			t.Errorf("linux: wrapperPath(%q) = %q, want it unchanged", in, got)
		}
	}
}
