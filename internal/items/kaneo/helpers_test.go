package kaneo_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	_ "github.com/elvisgastelum/agent-config/internal/items/kaneo"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const (
	baseURL = "https://kaneo.example.com"
	mcpURL  = "https://kaneo.example.com/api/mcp"
)

type env struct {
	a    *app.App
	home string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	return &env{a: app.New(p), home: home}
}

func kaneoEntry(project string, rts ...tiers.Runtime) config.Entry {
	return config.Entry{
		Item: "kaneo", Project: project, Runtimes: rts,
		Settings: config.Settings{{Key: "url", Value: baseURL}},
	}
}

func cfgWith(entries ...config.Entry) config.Config {
	c := config.Default()
	c.Catalog = entries
	return c
}

// install plans and applies cfg limited to only.
func (e *env) install(t *testing.T, cfg config.Config, only []string) {
	t.Helper()
	plan, err := e.a.BuildPlan(cfg, only)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.a.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func key(project string) string { return catalog.EntryKey("kaneo", project) }
