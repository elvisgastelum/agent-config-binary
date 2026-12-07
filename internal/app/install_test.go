package app_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	_ "github.com/elvisgastelum/agent-config/internal/items/all"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// wantUsage asserts err is a *app.UsageError whose message starts with prefix.
func wantUsage(t *testing.T, err error, prefix string) {
	t.Helper()
	var ue *app.UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %v (%T), want *UsageError", err, err)
	}
	if !strings.HasPrefix(ue.Msg, prefix) {
		t.Errorf("message = %q, want prefix %q", ue.Msg, prefix)
	}
}

func TestCheckCatalogFlags(t *testing.T) {
	cases := []struct {
		name      string
		given     []string
		item      string
		uninstall bool
		want      string
	}{
		{"project without item", []string{"project"}, "", false, "--project only applies to install or uninstall <item>"},
		{"url on uninstall", []string{"url"}, "kaneo", true, "--url only applies to install (or apply) <item>"},
		{"url without item", []string{"url"}, "", false, "--url only applies to install (or apply) <item>"},
		{"model on kaneo", []string{"model"}, "kaneo", false, "--model configures the model ladder; run `agent-config install model-ladder`"},
		{"model on ladder install", []string{"model"}, "model-ladder", false, ""},
		{"model on ladder uninstall", []string{"model"}, "model-ladder", true, "--model configures the model ladder; run `agent-config install model-ladder`"},
		{"first offending in given order", []string{"effort", "model"}, "kaneo", false, "--effort configures the model ladder; run `agent-config install model-ladder`"},
		{"ladder flags without item", []string{"model"}, "", false, ""},
		{"project with item", []string{"project"}, "kaneo", true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := app.CheckCatalogFlags(c.given, c.item, c.uninstall)
			if c.want == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			wantUsage(t, err, c.want)
			if err.Error() != c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		})
	}
}

func TestApplyLadder(t *testing.T) {
	t.Run("components replace", func(t *testing.T) {
		cfg := config.Default()
		if err := app.ApplyLadder(&cfg, app.LadderOptions{Components: []string{config.Components[0]}}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(cfg.Components, []string{config.Components[0]}) {
			t.Errorf("components = %v", cfg.Components)
		}
	})
	t.Run("unknown component", func(t *testing.T) {
		cfg := config.Default()
		err := app.ApplyLadder(&cfg, app.LadderOptions{Components: []string{"nope"}})
		wantUsage(t, err, `unknown component "nope"`)
	})
	t.Run("model trimmed", func(t *testing.T) {
		cfg := config.Default()
		if err := app.ApplyLadder(&cfg, app.LadderOptions{Models: []string{"claude:fast=x "}}); err != nil {
			t.Fatal(err)
		}
		if got := cfg.Tiers[tiers.Claude][tiers.Fast].Model; got != "x" {
			t.Errorf("model = %q", got)
		}
	})
	t.Run("effort", func(t *testing.T) {
		cfg := config.Default()
		if err := app.ApplyLadder(&cfg, app.LadderOptions{Efforts: []string{"claude:deep=high"}}); err != nil {
			t.Fatal(err)
		}
		if got := cfg.Tiers[tiers.Claude][tiers.Deep].Effort; got != tiers.Effort("high") {
			t.Errorf("effort = %q", got)
		}
	})
	t.Run("bad strings", func(t *testing.T) {
		for _, c := range []struct {
			o    app.LadderOptions
			want string
		}{
			{app.LadderOptions{Models: []string{"nonsense"}}, `--model expects <name>[:<tier>]=<value>, got "nonsense"`},
			{app.LadderOptions{Models: []string{"bogus:fast=x"}}, `--model expects <runtime>:<tier>=<id>, got "bogus:fast=x"`},
			{app.LadderOptions{Models: []string{"claude:huge=x"}}, `--model expects <runtime>:<tier>=<id>, got "claude:huge=x"`},
			{app.LadderOptions{Efforts: []string{"claude:fast=max"}}, `--effort expects <runtime>:<tier>=low|medium|high, got "claude:fast=max"`},
			{app.LadderOptions{Efforts: []string{"nonsense"}}, `--effort expects <name>[:<tier>]=<value>, got "nonsense"`},
			{app.LadderOptions{Reviews: []string{"nolens=fast"}}, `--review expects <review-lens>=<tier>, got "nolens=fast"`},
			{app.LadderOptions{Reviews: []string{"???"}}, `--review expects <name>[:<tier>]=<value>, got "???"`},
			{app.LadderOptions{MinLines: str("1.5")}, `--min-lines expects a positive whole number`},
		} {
			cfg := config.Default()
			err := app.ApplyLadder(&cfg, c.o)
			wantUsage(t, err, c.want)
			if err.Error() != c.want {
				t.Errorf("err = %q, want %q", err, c.want)
			}
		}
	})
	t.Run("review sets tier", func(t *testing.T) {
		cfg := config.Default()
		cfg.ReviewTiers = nil
		lens := string(tiers.ReviewLenses[0])
		if err := app.ApplyLadder(&cfg, app.LadderOptions{Reviews: []string{lens + "=deep"}}); err != nil {
			t.Fatal(err)
		}
		if got := cfg.ReviewTiers[tiers.ReviewLens(lens)]; got != tiers.Deep {
			t.Errorf("review tier = %q", got)
		}
	})
	t.Run("min lines", func(t *testing.T) {
		cfg := config.Default()
		if err := app.ApplyLadder(&cfg, app.LadderOptions{MinLines: str("0x10")}); err != nil {
			t.Fatal(err)
		}
		if cfg.MinLines != 16 {
			t.Errorf("minLines = %d", cfg.MinLines)
		}
	})
	t.Run("zero changes nothing", func(t *testing.T) {
		var o app.LadderOptions
		if !o.IsZero() {
			t.Error("zero options not IsZero")
		}
		cfg, before := config.Default(), config.Default()
		if err := app.ApplyLadder(&cfg, o); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(cfg, before) {
			t.Error("zero options changed cfg")
		}
		if (app.LadderOptions{MinLines: str("1")}).IsZero() {
			t.Error("MinLines set but IsZero")
		}
	})
}

func TestSetTierCreatesMaps(t *testing.T) {
	var cfg config.Config
	app.SetTier(&cfg, tiers.Claude, tiers.Fast, func(m *tiers.TierModel) { m.Model = "m" })
	if got := cfg.Tiers[tiers.Claude][tiers.Fast].Model; got != "m" {
		t.Errorf("model = %q", got)
	}
}

func TestResetLadder(t *testing.T) {
	cfg := config.Default()
	cfg.Components = []string{config.Components[0]}
	app.SetTier(&cfg, tiers.Claude, tiers.Fast, func(m *tiers.TierModel) { m.Model = "changed" })
	cfg.ReviewTiers = map[tiers.ReviewLens]tiers.Tier{"zzz": tiers.Deep}
	cfg.MinLines = 999
	cfg.Catalog = []config.Entry{entry(config.LadderItem, "", tiers.Claude), entry("fake-skill", "", tiers.Claude)}
	catBefore := append([]config.Entry(nil), cfg.Catalog...)

	app.ResetLadder(&cfg)

	d := config.Default()
	if !reflect.DeepEqual(cfg.Components, d.Components) || !reflect.DeepEqual(cfg.Tiers, d.Tiers) ||
		!reflect.DeepEqual(cfg.ReviewTiers, d.ReviewTiers) || cfg.MinLines != d.MinLines {
		t.Errorf("ladder fields not reset: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.Catalog, catBefore) {
		t.Errorf("catalog changed: %+v", cfg.Catalog)
	}
}

func TestPositiveInt(t *testing.T) {
	for raw, want := range map[string]int{"0x10": 16, "0b11": 3, "0o7": 7, " 42\n": 42, "1e3": 1000, "5.0": 5} {
		if got, ok := app.PositiveInt(raw); !ok || got != want {
			t.Errorf("positiveInt(%q) = %d, %v; want %d", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "0", "-3", "1.5", "0x", "0xg", "abc", "-0x10", "Infinity"} {
		if got, ok := app.PositiveInt(raw); ok {
			t.Errorf("positiveInt(%q) = %d, want rejection", raw, got)
		}
	}
}

func TestCatalogTarget(t *testing.T) {
	e := newEnv(t)
	_, _, err := e.a.CatalogTarget("nope", nil, false)
	wantUsage(t, err, `unknown catalog item "nope"`)

	item, scope, err := e.a.CatalogTarget("fake-skill", nil, false)
	if err != nil || scope != "" || item.ID != "fake-skill" {
		t.Errorf("user scope = %q, %v", scope, err)
	}

	_, scope, err = e.a.CatalogTarget("fake-skill", &e.proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.Abs(e.proj); scope != want {
		t.Errorf("scope = %q, want %q", scope, want)
	}

	missing := filepath.Join(e.proj, "gone")
	_, _, err = e.a.CatalogTarget("fake-skill", &missing, false)
	wantUsage(t, err, "--project "+missing+" is not a directory")

	// A missing directory is still refused for uninstall when nothing knows it.
	_, _, err = e.a.CatalogTarget("fake-skill", &missing, true)
	wantUsage(t, err, "--project "+missing+" is not a directory")

	// A missing directory is accepted for uninstall when the saved config already knows it.
	known, _ := filepath.Abs(missing)
	cfg := config.Default()
	cfg.Catalog = []config.Entry{entry("kaneo", known, tiers.Claude)}
	if err := e.a.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	_, scope, err = e.a.CatalogTarget("kaneo", &missing, true)
	if err != nil {
		t.Fatal(err)
	}
	if scope != known {
		t.Errorf("scope = %q, want %q", scope, known)
	}
}

func TestSaveEntry(t *testing.T) {
	t.Run("model ladder upserts and sets min lines", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		en, err := e.a.SaveEntry(&cfg, config.LadderItem, app.InstallOptions{
			Runtimes: []string{"claude"},
			Ladder:   app.LadderOptions{MinLines: str("42")},
		})
		if err != nil {
			t.Fatal(err)
		}
		if en.Item != config.LadderItem || !reflect.DeepEqual(en.Runtimes, []tiers.Runtime{tiers.Claude}) {
			t.Errorf("entry = %+v", en)
		}
		if cfg.MinLines != 42 {
			t.Errorf("minLines = %d", cfg.MinLines)
		}
		var found bool
		for _, c := range cfg.Catalog {
			found = found || c.Item == config.LadderItem
		}
		if !found {
			t.Errorf("catalog = %+v", cfg.Catalog)
		}
	})
	t.Run("setting flag of another item", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		_, err := e.a.SaveEntry(&cfg, config.LadderItem, app.InstallOptions{
			Runtimes: []string{"claude"},
			Settings: map[string]string{"url": "https://k.example.com"},
		})
		wantUsage(t, err, "--url does not apply to model-ladder")
	})
	t.Run("unknown runtime", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		_, err := e.a.SaveEntry(&cfg, config.LadderItem, app.InstallOptions{Runtimes: []string{"x"}})
		wantUsage(t, err, `unknown runtime "x"`)
	})
	t.Run("required setting without prompt", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		_, err := e.a.SaveEntry(&cfg, "kaneo", app.InstallOptions{Runtimes: []string{"claude"}})
		wantUsage(t, err, "kaneo needs --url")
	})
	t.Run("required setting prompted", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		en, err := e.a.SaveEntry(&cfg, "kaneo", app.InstallOptions{
			Runtimes: []string{"claude"},
			Prompt:   func(catalog.Setting) (string, error) { return "https://k.example.com", nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := en.Settings.Get("url"); !ok || v == "" {
			t.Errorf("settings = %+v", en.Settings)
		}
	})
	t.Run("prompt error is returned", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		sentinel := errors.New("prompt aborted")
		_, err := e.a.SaveEntry(&cfg, "kaneo", app.InstallOptions{
			Runtimes: []string{"claude"},
			Prompt:   func(catalog.Setting) (string, error) { return "", sentinel },
		})
		if !errors.Is(err, sentinel) {
			t.Errorf("err = %v, want %v", err, sentinel)
		}
	})
	t.Run("warning reaches warn", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		var lines []string
		_, err := e.a.SaveEntry(&cfg, "kaneo", app.InstallOptions{
			Runtimes: []string{"claude"},
			Settings: map[string]string{"url": "http://k.example.com"},
			Warn:     func(s string) { lines = append(lines, s) },
		})
		if err != nil {
			t.Fatal(err)
		}
		var found bool
		for _, l := range lines {
			found = found || (strings.HasPrefix(l, "agent-config: warning: ") && strings.HasSuffix(l, "\n"))
		}
		if !found {
			t.Errorf("warn lines = %q", lines)
		}
	})
}

func TestPlanInstall(t *testing.T) {
	t.Run("nothing to install", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		cfg.Catalog = nil
		_, err := e.a.PlanInstall(&cfg, "", app.InstallOptions{})
		wantUsage(t, err, "nothing to install yet")
	})
	t.Run("bare with runtimes", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		cfg.Catalog = nil
		plan, err := e.a.PlanInstall(&cfg, "", app.InstallOptions{Runtimes: []string{"claude"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Ops) == 0 {
			t.Error("plan has no ops")
		}
		if len(cfg.Catalog) != 1 || cfg.Catalog[0].Item != config.LadderItem {
			t.Errorf("catalog = %+v", cfg.Catalog)
		}
	})
	t.Run("item", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		cfg.Catalog = nil
		plan, err := e.a.PlanInstall(&cfg, "fake-skill", app.InstallOptions{Runtimes: []string{"claude"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Ops) == 0 {
			t.Error("plan has no ops")
		}
	})
	t.Run("required setting refuses without prompt", func(t *testing.T) {
		e := newEnv(t)
		cfg := config.Default()
		_, err := e.a.PlanInstall(&cfg, "kaneo", app.InstallOptions{Runtimes: []string{"claude"}})
		wantUsage(t, err, "kaneo needs --url")
	})
	t.Run("bare ladder options save the ladder", func(t *testing.T) {
		e := newEnv(t)
		e.found["claude"] = true
		cfg := config.Default()
		cfg.Catalog = nil
		_, err := e.a.PlanInstall(&cfg, "", app.InstallOptions{
			Ladder: app.LadderOptions{MinLines: str("5")},
		})
		if err != nil {
			t.Fatal(err)
		}
		var found bool
		for _, c := range cfg.Catalog {
			found = found || c.Item == config.LadderItem
		}
		if !found {
			t.Errorf("catalog = %+v", cfg.Catalog)
		}
		if cfg.MinLines != 5 {
			t.Errorf("minLines = %d", cfg.MinLines)
		}
	})
}
