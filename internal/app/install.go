package app

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/items/figma"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// UsageError is a request the caller got wrong: an unknown item, a flag that does not apply,
// a malformed value. The CLI ends with its usage exit code; the TUI shows the message.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

func usageErrorf(format string, args ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, args...)}
}

// LadderFlags are the flags that configure the model ladder, so they only apply to
// `install model-ladder` or a bare install.
var LadderFlags = []string{"component", "model", "effort", "review", "min-lines"}

// SettingFlags set an item's settings, so they only apply to install.
func SettingFlags() []string { return append([]string{"url"}, figma.Flags()...) }

// CatalogOnlyFlags are the flags that need an item.
func CatalogOnlyFlags() []string { return append([]string{"project"}, SettingFlags()...) }

// CheckCatalogFlags refuses the item flags without an item, the setting flags on uninstall and
// the ladder flags on any other item. given is the flag names passed, in the order the caller
// reports them; the first offending one is named.
func CheckCatalogFlags(given []string, itemID string, uninstall bool) error {
	if g, ok := firstIn(given, CatalogOnlyFlags()); ok {
		setting := slices.Contains(SettingFlags(), g)
		if itemID == "" || (setting && uninstall) {
			where := "install or uninstall"
			if setting {
				where = "install (or apply)"
			}
			return usageErrorf("--%s only applies to %s <item>", g, where)
		}
	}
	if g, ok := firstIn(given, LadderFlags); ok && itemID != "" && (itemID != config.LadderItem || uninstall) {
		return usageErrorf("--%s configures the model ladder; run `agent-config install %s`", g, config.LadderItem)
	}
	return nil
}

func firstIn(given, set []string) (string, bool) {
	for _, g := range given {
		if slices.Contains(set, g) {
			return g, true
		}
	}
	return "", false
}

// LadderOptions are the model ladder changes to apply, as the raw flag values so that every
// refusal reads like the TypeScript CLI's. Empty fields change nothing.
type LadderOptions struct {
	// Components replaces the installed ladder parts when not empty.
	Components []string
	// Models are "<runtime>:<tier>=<id>" assignments.
	Models []string
	// Efforts are "<runtime>:<tier>=low|medium|high" assignments.
	Efforts []string
	// Reviews are "<review-lens>=<tier>" assignments.
	Reviews []string
	// MinLines is the read guard threshold, a positive whole number; nil leaves it alone.
	MinLines *string
}

// IsZero reports whether o changes nothing.
func (o LadderOptions) IsZero() bool {
	return len(o.Components) == 0 && len(o.Models) == 0 && len(o.Efforts) == 0 &&
		len(o.Reviews) == 0 && o.MinLines == nil
}

// ApplyLadder applies the ladder options (parts, models, review rungs, read guard) to cfg,
// checking them in that order. On a refusal cfg may hold the changes made before it.
func ApplyLadder(cfg *config.Config, o LadderOptions) error {
	if len(o.Components) > 0 {
		for _, c := range o.Components {
			if !slices.Contains(config.Components, c) {
				return usageErrorf("unknown component %q", c)
			}
		}
		cfg.Components = slices.Clone(o.Components)
	}
	for _, raw := range o.Models {
		left, tier, value, err := parseAssign(raw, "--model")
		if err != nil {
			return err
		}
		if !tiers.IsRuntime(left) || !tiers.IsTier(tier) {
			return usageErrorf("--model expects <runtime>:<tier>=<id>, got %q", raw)
		}
		SetTier(cfg, tiers.Runtime(left), tiers.Tier(tier), func(m *tiers.TierModel) { m.Model = strings.TrimSpace(value) })
	}
	for _, raw := range o.Efforts {
		left, tier, value, err := parseAssign(raw, "--effort")
		if err != nil {
			return err
		}
		if !tiers.IsRuntime(left) || !tiers.IsTier(tier) || !slices.Contains(tiers.Efforts, tiers.Effort(value)) {
			return usageErrorf("--effort expects <runtime>:<tier>=low|medium|high, got %q", raw)
		}
		SetTier(cfg, tiers.Runtime(left), tiers.Tier(tier), func(m *tiers.TierModel) { m.Effort = tiers.Effort(value) })
	}
	for _, raw := range o.Reviews {
		left, _, value, err := parseAssign(raw, "--review")
		if err != nil {
			return err
		}
		if !tiers.IsReviewLens(left) || !tiers.IsTier(value) {
			return usageErrorf("--review expects <review-lens>=<tier>, got %q", raw)
		}
		if cfg.ReviewTiers == nil {
			cfg.ReviewTiers = map[tiers.ReviewLens]tiers.Tier{}
		}
		cfg.ReviewTiers[tiers.ReviewLens(left)] = tiers.Tier(value)
	}
	if o.MinLines != nil {
		n, ok := PositiveInt(*o.MinLines)
		if !ok {
			return usageErrorf("--min-lines expects a positive whole number")
		}
		cfg.MinLines = n
	}
	return nil
}

// SetTier edits one runtime's tier in cfg, creating the maps it needs.
func SetTier(cfg *config.Config, rt tiers.Runtime, tier tiers.Tier, set func(*tiers.TierModel)) {
	if cfg.Tiers == nil {
		cfg.Tiers = map[tiers.Runtime]tiers.TierMap{}
	}
	if cfg.Tiers[rt] == nil {
		cfg.Tiers[rt] = tiers.TierMap{}
	}
	m := cfg.Tiers[rt][tier]
	set(&m)
	cfg.Tiers[rt][tier] = m
}

// ResetLadder puts the ladder settings of cfg back to their defaults and keeps the catalog.
//
// The ladder settings are the top-level config fields only the model-ladder item reads:
// components, tiers (models and efforts per runtime), reviewTiers and minLines. They become
// what config.Default holds. cfg.Catalog is kept as is, including a model-ladder entry with its
// runtimes, and so is the manifest: ResetLadder neither uninstalls nor forgets anything.
// Applying the configuration afterwards rewrites the installed ladder files from the defaults.
func ResetLadder(cfg *config.Config) {
	d := config.Default()
	cfg.Components = d.Components
	cfg.Tiers = d.Tiers
	cfg.ReviewTiers = d.ReviewTiers
	cfg.MinLines = d.MinLines
}

var assignRe = regexp.MustCompile(`^([a-z-]+)(?::([a-z]+))?=(.*)$`)

// parseAssign splits <name>[:<tier>]=<value>.
func parseAssign(raw, flag string) (left, tier, value string, err error) {
	m := assignRe.FindStringSubmatch(raw)
	if m == nil {
		return "", "", "", usageErrorf("%s expects <name>[:<tier>]=<value>, got %q", flag, raw)
	}
	return m[1], m[2], m[3], nil
}

var numberRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// radixRe is a JavaScript 0x, 0o or 0b integer literal, which Number() reads without a sign.
var radixRe = regexp.MustCompile(`^0([xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)

// jsSpace is what JavaScript's String.prototype.trim strips.
const jsSpace = " \t\n\v\f\r\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// PositiveInt reads a positive whole number like JavaScript's Number() and Number.isInteger.
func PositiveInt(raw string) (int, bool) {
	s := strings.Trim(raw, jsSpace)
	var f float64
	if radixRe.MatchString(s) {
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]|0x20]
		u, err := strconv.ParseUint(s[2:], base, 64)
		if err != nil {
			return 0, false
		}
		f = float64(u)
	} else {
		if !numberRe.MatchString(s) {
			return 0, false
		}
		var err error
		f, err = strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
	}
	if f != math.Trunc(f) || f <= 0 || f > 1<<53 {
		return 0, false
	}
	return int(f), true
}

// CatalogTarget is the item and scope a command names; project is the --project value, nil for
// user scope. Uninstall also accepts a project directory that is gone, when agent-config still
// knows an entry or installed files for it.
func (a *App) CatalogTarget(id string, project *string, forUninstall bool) (catalog.Item, string, error) {
	item, ok := catalog.Lookup(id)
	if !ok {
		var ids []string
		for _, i := range catalog.Items() {
			ids = append(ids, i.ID)
		}
		return item, "", usageErrorf("unknown catalog item %q; available: %s", id, strings.Join(ids, ", "))
	}
	if project == nil {
		return item, "", nil
	}
	if item.UserOnly {
		return item, "", usageErrorf("%s installs at user scope only; drop --project", item.ID)
	}
	dir, err := filepath.Abs(*project)
	if err != nil {
		return item, "", err
	}
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return item, dir, nil
	}
	known, err := a.knowsEntry(catalog.EntryKey(item.ID, dir))
	if err != nil {
		return item, "", err
	}
	if forUninstall && known {
		return item, dir, nil
	}
	return item, "", usageErrorf("--project %s is not a directory", dir)
}

// knowsEntry reports whether the saved configuration or the manifest has the entry.
func (a *App) knowsEntry(key string) (bool, error) {
	cfg, err := a.LoadConfig()
	if err != nil {
		return false, err
	}
	for _, e := range cfg.Catalog {
		if catalog.EntryKey(e.Item, e.Project) == key {
			return true, nil
		}
	}
	m, err := manifest.Load(a.Paths().StatePaths().Manifest)
	if err != nil {
		return false, err
	}
	for _, rec := range m.Records {
		if rec.Item != nil && *rec.Item == key {
			return true, nil
		}
	}
	return false, nil
}

// InstallOptions is what an install asks for besides the item: the CLI flags as plain values.
type InstallOptions struct {
	// Project is the project directory; nil installs at user scope.
	Project *string
	// Runtimes are the runtimes to install for; empty uses the saved or detected ones.
	Runtimes []string
	// Settings are the setting values given, by setting flag name (see SettingFlags).
	Settings map[string]string
	// Ladder is applied when the item is the model ladder.
	Ladder LadderOptions
	// Prompt asks for a setting that has no value; nil refuses instead of asking.
	Prompt func(catalog.Setting) (string, error)
	// Warn shows a warning line, ending in a newline, as soon as it comes up; nil drops it.
	Warn func(string)
}

func (o InstallOptions) warn(s string) {
	if o.Warn != nil {
		o.Warn(s)
	}
}

// SaveEntry resolves the entry `install <id>` names, applies the ladder options to cfg when it
// is the model ladder, and saves the entry in cfg (not on disk).
func (a *App) SaveEntry(cfg *config.Config, id string, o InstallOptions) (config.Entry, error) {
	item, project, err := a.CatalogTarget(id, o.Project, false)
	if err != nil {
		return config.Entry{}, err
	}
	for _, f := range SettingFlags() {
		if _, ok := o.Settings[f]; !ok {
			continue
		}
		if !slices.ContainsFunc(item.Settings, func(s catalog.Setting) bool { return s.Flag == f }) {
			return config.Entry{}, usageErrorf("--%s does not apply to %s", f, item.ID)
		}
	}
	entry, err := a.entryFor(item, project, *cfg, o)
	if err != nil {
		return config.Entry{}, err
	}
	if item.ID == config.LadderItem {
		if err := ApplyLadder(cfg, o.Ladder); err != nil {
			return config.Entry{}, err
		}
	}
	catalog.UpsertEntry(cfg, entry)
	return entry, nil
}

// entryFor is the catalog entry to install: options first, then what was saved, detected, or
// asked.
func (a *App) entryFor(item catalog.Item, project string, cfg config.Config, o InstallOptions) (config.Entry, error) {
	defaults := catalog.DefaultsFor(item, project, a.Context(cfg), a.DetectedRuntimes)
	for _, rt := range o.Runtimes {
		if !tiers.IsRuntime(rt) {
			return config.Entry{}, usageErrorf("unknown runtime %q", rt)
		}
		if item.Runtimes != nil && !item.Supports(tiers.Runtime(rt)) {
			names := make([]string, len(item.Runtimes))
			for i, x := range item.Runtimes {
				names[i] = string(x)
			}
			return config.Entry{}, usageErrorf("%s supports only %s", item.ID, strings.Join(names, ", "))
		}
	}
	runtimes := defaults.Runtimes
	if len(o.Runtimes) > 0 {
		runtimes = make([]tiers.Runtime, len(o.Runtimes))
		for i, x := range o.Runtimes {
			runtimes[i] = tiers.Runtime(x)
		}
	}
	if len(runtimes) == 0 {
		return config.Entry{}, usageErrorf("no runtime detected; pass --runtime")
	}
	var settings config.Settings
	for _, s := range item.Settings {
		known, haveKnown := defaults.Settings[s.Key]
		given, isGiven := o.Settings[s.Flag]
		var value string
		switch {
		case isGiven:
			normalized, ok := s.Normalize(given)
			if !ok || normalized == "" {
				return config.Entry{}, usageErrorf("--%s expects %s", s.Flag, catalog.SettingExample(s))
			}
			value = normalized
		case haveKnown && known.Value != "":
			value = known.Value
			// A value found in the user's own config is about to be written into the repository.
			if known.Source == "discovered" && project != "" {
				o.warn(fmt.Sprintf("agent-config: using %s %s from your user config; it is written into %s. Pass --%s to choose another.\n",
					strings.ToLower(s.Message), value, project, s.Flag))
			}
		case s.Default != "":
			value = s.Default
		default:
			if o.Prompt == nil {
				return config.Entry{}, usageErrorf("%s needs --%s <%s>", item.ID, s.Flag, s.Placeholder)
			}
			answer, err := o.Prompt(s)
			if err != nil {
				return config.Entry{}, err
			}
			value = answer
		}
		if s.Warning != nil {
			if w := s.Warning(value); w != "" {
				o.warn(fmt.Sprintf("agent-config: warning: %s\n", w))
			}
		}
		settings.Set(s.Key, value)
	}
	return config.Entry{Item: item.ID, Project: project, Runtimes: runtimes, Settings: settings}, nil
}

// PlanInstall updates cfg for an install and plans it. With an item it saves that item's entry
// in cfg and plans only it. Bare, it configures the model ladder first when o asks for ladder or
// runtime changes, then plans every saved entry; it refuses an empty catalog. cfg is not saved:
// Apply saves it with the plan.
func (a *App) PlanInstall(cfg *config.Config, itemID string, o InstallOptions) (Plan, error) {
	if itemID != "" {
		entry, err := a.SaveEntry(cfg, itemID, o)
		if err != nil {
			return Plan{}, err
		}
		return a.BuildPlan(*cfg, []string{catalog.EntryKey(entry.Item, entry.Project)})
	}
	// A bare install with ladder options still configures the ladder, and then re-applies
	// everything saved, like any bare install.
	if !o.Ladder.IsZero() || len(o.Runtimes) > 0 {
		if _, err := a.SaveEntry(cfg, config.LadderItem, o); err != nil {
			return Plan{}, err
		}
	}
	if len(cfg.Catalog) == 0 {
		return Plan{}, usageErrorf("nothing to install yet; add a catalog item, e.g. `agent-config install %s` (see `agent-config catalog`)", config.LadderItem)
	}
	return a.BuildPlan(*cfg, nil)
}
