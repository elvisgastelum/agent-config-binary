// Package app is the layer shared by the CLI and the TUI. It ports src/commands.ts: planning,
// applying, uninstalling, status and doctor on top of the catalog, the ops engine and the
// manifest. Items register into internal/catalog and are driven only through this package.
package app

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// App drives the catalog against one set of paths.
type App struct {
	// Engine plans and applies ops.
	Engine *ops.Engine
	// LookPath finds a binary on PATH; nil means exec.LookPath.
	LookPath func(string) (string, error)
	// Cwd is the working directory the project hooks doctor check looks at; "" means os.Getwd.
	Cwd string
	// GOOS is the OS the Windows doctor checks follow; "" means runtime.GOOS.
	GOOS string
	// Getenv reads an environment variable for the Windows doctor checks; nil means the
	// captured environment of Paths, with the name matched case-insensitively as on Windows.
	Getenv func(string) string
	// Runner runs the doctor probes; nil means the real exec runner.
	Runner CommandRunner
}

// New builds an App over p.
func New(p paths.Paths) *App {
	return &App{Engine: &ops.Engine{Paths: p}}
}

// Paths is where the App reads and writes state.
func (a *App) Paths() paths.Paths { return a.Engine.Paths }

// Version is the version stamped on applied records and compared by doctor.
func (a *App) Version() string {
	if a.Engine.Version != "" {
		return a.Engine.Version
	}
	return version.Version
}

func (a *App) lookPath(bin string) (string, error) {
	if a.LookPath != nil {
		return a.LookPath(bin)
	}
	return exec.LookPath(bin)
}

func (a *App) goos() string {
	if a.GOOS != "" {
		return a.GOOS
	}
	return runtime.GOOS
}

func (a *App) getenv(k string) string {
	if a.Getenv != nil {
		return a.Getenv(k)
	}
	if v := a.Paths().Var(k); v != "" {
		return v
	}
	for _, kv := range a.Paths().Environ() {
		if name, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, k) && v != "" {
			return v
		}
	}
	return ""
}

// LoadConfig reads the saved configuration with the registered catalog items.
func (a *App) LoadConfig() (config.Config, error) {
	return config.LoadWith(a.Paths().ConfigPath(), catalog.ConfigOptions())
}

// SaveConfig writes the configuration.
func (a *App) SaveConfig(cfg config.Config) error {
	return config.Save(a.Paths().ConfigPath(), cfg)
}

// Context is what items render from for cfg.
func (a *App) Context(cfg config.Config) catalog.Context {
	return catalog.Context{Config: cfg, Paths: a.Paths()}
}

// Tildify shortens a path under the home directory to "~/...".
func (a *App) Tildify(path string) string {
	home := a.Paths().Home()
	if strings.HasPrefix(path, home+"/") || strings.HasPrefix(path, home+`\`) {
		return "~" + path[len(home):]
	}
	return path
}

// Detection says whether a runtime's CLI is on PATH and whether its directory exists.
type Detection struct {
	Runtime tiers.Runtime
	Bin     bool
	Dir     bool
}

// Detect reports every runtime's presence on this machine, in display order.
func (a *App) Detect() []Detection {
	out := make([]Detection, 0, len(tiers.Runtimes))
	for _, r := range tiers.Runtimes {
		_, binErr := a.lookPath(paths.RuntimeBin[r])
		_, dirErr := os.Stat(a.Paths().RuntimeDir(r))
		out = append(out, Detection{Runtime: r, Bin: binErr == nil, Dir: dirErr == nil})
	}
	return out
}

// DetectedRuntimes is the runtimes with a CLI on PATH or a directory.
func (a *App) DetectedRuntimes() []tiers.Runtime {
	var out []tiers.Runtime
	for _, d := range a.Detect() {
		if d.Bin || d.Dir {
			out = append(out, d.Runtime)
		}
	}
	return out
}
