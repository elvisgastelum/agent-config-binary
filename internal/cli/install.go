package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/figma"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// errPrinted marks an error whose message was already written to stderr; Execute only maps
// it to an exit code.
var errPrinted = errors.New("already printed")

// exitPrinted ends the command with code after the command wrote its own stderr text.
func exitPrinted(code int) error { return &ExitError{Code: code, Err: errPrinted} }

// parseArgsHint is what the TS CLI adds to every argument parsing error.
const parseArgsHint = `A task that starts with - goes after --, e.g. agent-config delegate read -- "- item".`

// Flag groups of cli.ts: flags that belong to one command are refused elsewhere.
var (
	delegateOnlyFlags = []string{"tier", "cwd", "no-climb", "timeout", "max-time", "verify"}
	fixOnlyFlags      = []string{"binary", "password-stdin", "password-file"}
	ladderOnlyFlags   = []string{"component", "model", "effort", "review", "min-lines"}
)

// settingFlags set an item's settings, so they only apply to install.
func settingFlags() []string { return append([]string{"url"}, figma.Flags()...) }

// catalogOnlyFlags are the flags that need an item.
func catalogOnlyFlags() []string { return append([]string{"project"}, settingFlags()...) }

// addCatalogFlags registers the flags of install and uninstall. The delegate and fix flags are
// registered hidden so that they are refused with the TS text instead of "unknown flag".
func addCatalogFlags(cmd *cobra.Command) {
	fs := cmd.Flags()
	fs.SortFlags = false
	fs.StringArray("runtime", nil, "")
	for _, f := range ladderOnlyFlags {
		if f == "min-lines" {
			fs.String(f, "", "")
		} else {
			fs.StringArray(f, nil, "")
		}
	}
	fs.String("project", "", "")
	for _, f := range settingFlags() {
		fs.String(f, "", "")
	}
	strictBool(fs, "yes", "y")
	strictBool(fs, "dry-run", "")
	strictBool(fs, "force", "")
	strictBool(fs, "json", "")
	strictBool(fs, "version", "v")
	for _, f := range []string{"tier", "cwd", "timeout", "max-time", "verify", "binary", "password-file"} {
		fs.String(f, "", "")
	}
	for _, f := range []string{"no-climb", "password-stdin"} {
		strictBool(fs, f, "")
	}
	for _, f := range append(slices.Clone(delegateOnlyFlags), fixOnlyFlags...) {
		_ = fs.MarkHidden(f)
	}
	_ = fs.MarkHidden("version")
	cmd.SetFlagErrorFunc(parseArgsError)
}

// noArgSentinel is the implicit value of a bare boolean flag; any other value came from `=`.
const noArgSentinel = "\x00"

// errNoArgument is what a boolean flag given a value fails with; parseArgsError words it.
var errNoArgument = errors.New("does not take an argument")

// strictBoolValue is a boolean flag value that refuses `=value`, like Node's parseArgs.
type strictBoolValue struct{ on *bool }

func (b strictBoolValue) String() string {
	if b.on != nil && *b.on {
		return "true"
	}
	return "false"
}

func (b strictBoolValue) Set(s string) error {
	if s != noArgSentinel {
		return errNoArgument
	}
	*b.on = true
	return nil
}

func (b strictBoolValue) Type() string { return "bool" }

// strictBool registers a boolean flag that does not take `=value`.
func strictBool(fs *pflag.FlagSet, name, short string) {
	f := fs.VarPF(strictBoolValue{on: new(bool)}, name, short, "")
	f.NoOptDefVal = noArgSentinel
}

var noArgumentRe = regexp.MustCompile(`^invalid argument ".*" for "(.*)" flag: does not take an argument$`)

// parseArgsError words a flag parsing failure like Node's util.parseArgs, as the TS CLI prints it.
func parseArgsError(_ *cobra.Command, err error) error {
	msg := err.Error()
	unknown := func(opt string) string {
		return fmt.Sprintf(`Unknown option '%s'. To specify a positional argument starting with a '-', place it at the end of the command after '--', as in '-- "%s"`, opt, opt)
	}
	switch m := noArgumentRe.FindStringSubmatch(msg); {
	case m != nil:
		msg = fmt.Sprintf("Option '%s' does not take an argument", m[1])
	case strings.HasPrefix(msg, "unknown flag: "):
		msg = unknown(strings.TrimPrefix(msg, "unknown flag: "))
	case strings.HasPrefix(msg, "unknown shorthand flag: "):
		if _, opt, ok := strings.Cut(msg, " in "); ok {
			msg = unknown(opt)
		}
	case strings.HasPrefix(msg, "flag needs an argument: "):
		msg = fmt.Sprintf("Option '%s <value>' argument missing", strings.TrimPrefix(msg, "flag needs an argument: "))
	}
	return usageErrorf("%s\n%s", msg, parseArgsHint)
}

// flagValues reads the parsed flags of a command.
type flagValues struct {
	fs *pflag.FlagSet
	// given is the flags set on the command line, in the order they first appeared.
	given []string
}

func newFlagValues(cmd *cobra.Command) flagValues {
	v := flagValues{fs: cmd.Flags()}
	v.fs.Visit(func(f *pflag.Flag) { v.given = append(v.given, f.Name) })
	return v
}

// has reports whether the flag was passed.
func (v flagValues) has(name string) bool { return slices.Contains(v.given, name) }

func (v flagValues) str(name string) string {
	s, _ := v.fs.GetString(name)
	return s
}

func (v flagValues) list(name string) []string {
	l, _ := v.fs.GetStringArray(name)
	return l
}

func (v flagValues) flag(name string) bool {
	b, _ := v.fs.GetBool(name)
	return b
}

// firstGiven is the first flag passed that is in set.
func (v flagValues) firstGiven(set ...string) (string, bool) {
	for _, g := range v.given {
		if slices.Contains(set, g) {
			return g, true
		}
	}
	return "", false
}

// runner is what install and uninstall run on: the app, the streams and the terminal facts.
type runner struct {
	app       *app.App
	in        *bufio.Reader
	out, err  io.Writer
	stdinTTY  bool
	stdoutTTY bool
	color     bool
}

func newRunner(cmd *cobra.Command) *runner {
	in := cmd.InOrStdin()
	out := cmd.OutOrStdout()
	r := &runner{
		in:        bufio.NewReader(in),
		out:       out,
		err:       cmd.ErrOrStderr(),
		stdinTTY:  isTerminal(in),
		stdoutTTY: isTerminal(out),
	}
	// Output stays plain: picocolors' env checks (NO_COLOR, FORCE_COLOR, TERM, CI) need
	// internal/paths to expose them first, and the recorded goldens are colorless.
	r.color = false
	return r
}

// isTerminal reports whether w is an interactive terminal. /dev/null is a character device but
// not a terminal, so it is told apart by identity.
func isTerminal(w any) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}

func (r *runner) paint(open, closeCode, s string) string {
	if !r.color {
		return s
	}
	return "\x1b[" + open + "m" + s + "\x1b[" + closeCode + "m"
}

func (r *runner) bold(s string) string   { return r.paint("1", "22", s) }
func (r *runner) dim(s string) string    { return r.paint("2", "22", s) }
func (r *runner) green(s string) string  { return r.paint("32", "39", s) }
func (r *runner) yellow(s string) string { return r.paint("33", "39", s) }
func (r *runner) red(s string) string    { return r.paint("31", "39", s) }

func (r *runner) errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(r.err, format, args...)
}

// readLine reads one line of stdin; ok is false at end of input.
func (r *runner) readLine() (string, bool) {
	line, err := r.in.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	return strings.TrimRight(line, "\r\n"), true
}

// confirm asks a yes or no question, no being the default.
func (r *runner) confirm(message string) bool {
	_, _ = fmt.Fprintf(r.out, "%s (y/N) ", message)
	line, ok := r.readLine()
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// text asks for a value until normalize accepts it; end of input cancels.
func (r *runner) text(s catalog.Setting) (string, error) {
	for {
		_, _ = fmt.Fprintf(r.out, "%s (%s): ", s.Message, s.Placeholder)
		line, ok := r.readLine()
		if !ok {
			return "", exitPrinted(ExitCancelled)
		}
		if v, ok := s.Normalize(line); ok && v != "" {
			return v, nil
		}
		_, _ = fmt.Fprintf(r.out, "Enter %s\n", catalog.SettingExample(s))
	}
}

// refuseMisplaced refuses the delegate and fix flags on install and uninstall.
func refuseMisplaced(v flagValues) error {
	if g, ok := v.firstGiven(append(slices.Clone(delegateOnlyFlags), fixOnlyFlags...)...); ok {
		if slices.Contains(fixOnlyFlags, g) {
			return usageErrorf("--%s only applies to fix-claude-code", g)
		}
		return usageErrorf("--%s only applies to delegate", g)
	}
	return nil
}

// refuseCatalogFlags refuses the item flags without an item, the setting flags on uninstall
// and the ladder flags on any other item.
func refuseCatalogFlags(v flagValues, itemID string, uninstall bool) error {
	if g, ok := v.firstGiven(catalogOnlyFlags()...); ok {
		setting := slices.Contains(settingFlags(), g)
		if itemID == "" || (setting && uninstall) {
			where := "install or uninstall"
			if setting {
				where = "install (or apply)"
			}
			return usageErrorf("--%s only applies to %s <item>", g, where)
		}
	}
	if g, ok := v.firstGiven(ladderOnlyFlags...); ok && itemID != "" && (itemID != config.LadderItem || uninstall) {
		return usageErrorf("--%s configures the model ladder; run `agent-config install %s`", g, config.LadderItem)
	}
	return nil
}

// loadConfig loads the saved configuration.
func (r *runner) loadConfig() (config.Config, error) { return r.app.LoadConfig() }

// catalogTarget is the item and scope a command names. Uninstall also accepts a project
// directory that is gone, when agent-config still knows an entry or installed files for it.
func (r *runner) catalogTarget(id string, v flagValues, forUninstall bool) (catalog.Item, string, error) {
	item, ok := catalog.Lookup(id)
	if !ok {
		var ids []string
		for _, i := range catalog.Items() {
			ids = append(ids, i.ID)
		}
		return item, "", usageErrorf("unknown catalog item %q; available: %s", id, strings.Join(ids, ", "))
	}
	if !v.has("project") {
		return item, "", nil
	}
	if item.UserOnly {
		return item, "", usageErrorf("%s installs at user scope only; drop --project", item.ID)
	}
	project, err := filepath.Abs(v.str("project"))
	if err != nil {
		return item, "", err
	}
	if st, err := os.Stat(project); err == nil && st.IsDir() {
		return item, project, nil
	}
	key := catalog.EntryKey(item.ID, project)
	known, err := r.knowsEntry(key)
	if err != nil {
		return item, "", err
	}
	if forUninstall && known {
		return item, project, nil
	}
	return item, "", usageErrorf("--project %s is not a directory", project)
}

// knowsEntry reports whether the saved configuration or the manifest has the entry.
func (r *runner) knowsEntry(key string) (bool, error) {
	cfg, err := r.loadConfig()
	if err != nil {
		return false, err
	}
	for _, e := range cfg.Catalog {
		if catalog.EntryKey(e.Item, e.Project) == key {
			return true, nil
		}
	}
	m, err := manifest.Load(r.app.Paths().StatePaths().Manifest)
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

// positiveInt reads a positive whole number like JavaScript's Number() and Number.isInteger.
func positiveInt(raw string) (int, bool) {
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

// applyLadderFlags applies the ladder flags (parts, models, review rungs, read guard) to cfg.
func applyLadderFlags(cfg *config.Config, v flagValues) error {
	if comps := v.list("component"); len(comps) > 0 {
		for _, c := range comps {
			if !slices.Contains(config.Components, c) {
				return usageErrorf("unknown component %q", c)
			}
		}
		cfg.Components = slices.Clone(comps)
	}
	for _, raw := range v.list("model") {
		left, tier, value, err := parseAssign(raw, "--model")
		if err != nil {
			return err
		}
		if !tiers.IsRuntime(left) || !tiers.IsTier(tier) {
			return usageErrorf("--model expects <runtime>:<tier>=<id>, got %q", raw)
		}
		setTier(cfg, tiers.Runtime(left), tiers.Tier(tier), func(m *tiers.TierModel) { m.Model = strings.TrimSpace(value) })
	}
	for _, raw := range v.list("effort") {
		left, tier, value, err := parseAssign(raw, "--effort")
		if err != nil {
			return err
		}
		if !tiers.IsRuntime(left) || !tiers.IsTier(tier) || !slices.Contains(tiers.Efforts, tiers.Effort(value)) {
			return usageErrorf("--effort expects <runtime>:<tier>=low|medium|high, got %q", raw)
		}
		setTier(cfg, tiers.Runtime(left), tiers.Tier(tier), func(m *tiers.TierModel) { m.Effort = tiers.Effort(value) })
	}
	for _, raw := range v.list("review") {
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
	if v.has("min-lines") {
		n, ok := positiveInt(v.str("min-lines"))
		if !ok {
			return usageErrorf("--min-lines expects a positive whole number")
		}
		cfg.MinLines = n
	}
	return nil
}

func setTier(cfg *config.Config, rt tiers.Runtime, tier tiers.Tier, set func(*tiers.TierModel)) {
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

// saveEntryFor resolves the entry `install <id>` names, applies the ladder flags to it and saves
// it in cfg.
func (r *runner) saveEntryFor(id string, cfg *config.Config, v flagValues) (config.Entry, error) {
	item, project, err := r.catalogTarget(id, v, false)
	if err != nil {
		return config.Entry{}, err
	}
	for _, f := range settingFlags() {
		if !v.has(f) {
			continue
		}
		if !slices.ContainsFunc(item.Settings, func(s catalog.Setting) bool { return s.Flag == f }) {
			return config.Entry{}, usageErrorf("--%s does not apply to %s", f, item.ID)
		}
	}
	entry, err := r.entryFor(item, project, *cfg, v)
	if err != nil {
		return config.Entry{}, err
	}
	if item.ID == config.LadderItem {
		if err := applyLadderFlags(cfg, v); err != nil {
			return config.Entry{}, err
		}
	}
	catalog.UpsertEntry(cfg, entry)
	return entry, nil
}

// entryFor is the catalog entry to install: flags first, then what was saved, detected, or asked.
func (r *runner) entryFor(item catalog.Item, project string, cfg config.Config, v flagValues) (config.Entry, error) {
	defaults := catalog.DefaultsFor(item, project, r.app.Context(cfg), r.app.DetectedRuntimes)
	flagged := v.list("runtime")
	for _, rt := range flagged {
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
	if len(flagged) > 0 {
		runtimes = make([]tiers.Runtime, len(flagged))
		for i, x := range flagged {
			runtimes[i] = tiers.Runtime(x)
		}
	}
	if len(runtimes) == 0 {
		return config.Entry{}, usageErrorf("no runtime detected; pass --runtime")
	}
	var settings config.Settings
	for _, s := range item.Settings {
		known, haveKnown := defaults.Settings[s.Key]
		var value string
		switch {
		case v.has(s.Flag):
			normalized, ok := s.Normalize(v.str(s.Flag))
			if !ok || normalized == "" {
				return config.Entry{}, usageErrorf("--%s expects %s", s.Flag, catalog.SettingExample(s))
			}
			value = normalized
		case haveKnown && known.Value != "":
			value = known.Value
			// A value found in the user's own config is about to be written into the repository.
			if known.Source == "discovered" && project != "" {
				r.errorf("agent-config: using %s %s from your user config; it is written into %s. Pass --%s to choose another.\n",
					strings.ToLower(s.Message), value, project, s.Flag)
			}
		case s.Default != "":
			value = s.Default
		default:
			if !r.stdinTTY || !r.stdoutTTY {
				return config.Entry{}, usageErrorf("%s needs --%s <%s>", item.ID, s.Flag, s.Placeholder)
			}
			answer, err := r.text(s)
			if err != nil {
				return config.Entry{}, err
			}
			value = answer
		}
		if s.Warning != nil {
			if w := s.Warning(value); w != "" {
				r.errorf("agent-config: warning: %s\n", w)
			}
		}
		settings.Set(s.Key, value)
	}
	return config.Entry{Item: item.ID, Project: project, Runtimes: runtimes, Settings: settings}, nil
}

// formatPlan is the plan as text: a bold heading per runtime, then one line per op.
func (r *runner) formatPlan(plan []ops.Planned) string {
	colors := map[ops.Action]func(string) string{
		ops.ActionCreate:    r.green,
		ops.ActionUpdate:    r.yellow,
		ops.ActionUnchanged: r.dim,
		ops.ActionSkip:      r.dim,
		ops.ActionRemove:    r.red,
	}
	var lines []string
	var last tiers.Runtime
	for _, p := range plan {
		if p.Op.Runtime != last {
			lines = append(lines, r.bold(tiers.RuntimeLabels[p.Op.Runtime]))
			last = p.Op.Runtime
		}
		tag := fmt.Sprintf("%-9s", string(p.Action))
		if paint := colors[p.Action]; paint != nil {
			tag = paint(tag)
		}
		why := ""
		if p.Reason != "" {
			why = r.dim(" (" + p.Reason + ")")
		}
		lines = append(lines, fmt.Sprintf("  %s %s%s %s", tag, p.Op.Label, why, r.dim(r.app.Tildify(p.Op.Path))))
	}
	return strings.Join(lines, "\n")
}

func member(k string, v *jsonc.Value) jsonc.Member { return jsonc.Member{Key: k, Value: v} }

func jsonStrings(list []string) *jsonc.Value {
	items := make([]*jsonc.Value, len(list))
	for i, s := range list {
		items[i] = jsonc.NewString(s)
	}
	return jsonc.NewArray(items...)
}

// output prints one JSON document, or the text, like out() of cli.ts.
func (r *runner) output(asJSON bool, data *jsonc.Value, text string) {
	if asJSON {
		_, _ = io.WriteString(r.out, jsonc.MarshalIndent(data, "  ")+"\n")
		return
	}
	_, _ = io.WriteString(r.out, text+"\n")
}

func planJSON(plan []ops.Planned) *jsonc.Value {
	items := make([]*jsonc.Value, len(plan))
	for i, p := range plan {
		ms := []jsonc.Member{
			member("runtime", jsonc.NewString(string(p.Op.Runtime))),
			member("component", jsonc.NewString(p.Op.Component)),
		}
		if p.Op.Item != "" {
			ms = append(ms, member("item", jsonc.NewString(p.Op.Item)))
		}
		ms = append(ms,
			member("label", jsonc.NewString(p.Op.Label)),
			member("path", jsonc.NewString(p.Op.Path)),
			member("action", jsonc.NewString(string(p.Action))),
		)
		if p.Reason != "" {
			ms = append(ms, member("reason", jsonc.NewString(p.Reason)))
		}
		items[i] = jsonc.NewObject(ms...)
	}
	return jsonc.NewArray(items...)
}

// applyAndReport shows the plan, asks unless --yes, applies it and saves the configuration.
// visiblePlan drops an unchanged hook shim op that no hook entry in the plan needs: the TS plan
// has no line for it, and with a hook entry it stands in for the `<name> hook script` line.
func visiblePlan(plan []ops.Planned) []ops.Planned {
	if slices.ContainsFunc(plan, func(p ops.Planned) bool { return p.Op.Kind == manifest.KindJSONHook }) {
		return plan
	}
	return slices.DeleteFunc(slices.Clone(plan), func(p ops.Planned) bool {
		return p.Op.Item == hookcmd.ShimItem && p.Action == ops.ActionUnchanged
	})
}

func (r *runner) applyAndReport(plan app.Plan, cfg config.Config, v flagValues, asJSON bool) error {
	changes := plan.Changes()
	shown := visiblePlan(plan.Ops)
	dry := v.flag("dry-run")
	if dry || len(changes) == 0 {
		if len(changes) == 0 && !dry {
			if err := r.app.SaveConfig(cfg); err != nil {
				return err
			}
		}
		suffix := ""
		if dry {
			suffix = " (dry run)"
		}
		r.output(asJSON,
			jsonc.NewObject(member("plan", planJSON(shown)), member("applied", jsonc.NewBool(false))),
			fmt.Sprintf("%s\n\n%d change(s)%s.", r.formatPlan(shown), len(changes), suffix))
		return nil
	}
	if !v.flag("yes") {
		if !r.stdinTTY {
			r.errorf("%s\n\nerror: refusing to apply without --yes outside a terminal.\n", r.formatPlan(shown))
			return exitPrinted(ExitUsage)
		}
		_, _ = fmt.Fprintf(r.out, "%s\n\n", r.formatPlan(shown))
		if !r.confirm(fmt.Sprintf("Apply %d change(s)?", len(changes))) {
			return exitPrinted(ExitCancelled)
		}
	}
	res, err := r.app.Apply(cfg, plan)
	if err != nil {
		return err
	}
	var failed []string
	errs := make([]*jsonc.Value, len(res.Errors))
	for i, e := range res.Errors {
		failed = append(failed, fmt.Sprintf("%s %s: %s", r.red("failed"), e.Op.Label, e.Err))
		errs[i] = jsonc.NewObject(
			member("label", jsonc.NewString(e.Op.Label)),
			member("path", jsonc.NewString(e.Op.Path)),
			member("error", jsonc.NewString(e.Err)),
		)
	}
	lines := []string{r.formatPlan(shown), ""}
	for _, n := range res.Notes {
		lines = append(lines, r.yellow("note")+" "+n)
	}
	if len(failed) > 0 {
		lines = append(lines, strings.Join(failed, "\n"))
	} else {
		lines = append(lines, fmt.Sprintf("%s %d change(s). Restart running agent sessions to load them.", r.green("Applied"), len(changes)))
	}
	r.output(asJSON,
		jsonc.NewObject(
			member("plan", planJSON(shown)),
			member("applied", jsonc.NewBool(true)),
			member("notes", jsonStrings(res.Notes)),
			member("errors", jsonc.NewArray(errs...)),
		),
		strings.Join(lines, "\n"))
	if len(res.Errors) > 0 {
		return exitPrinted(ExitFailure)
	}
	return nil
}

func newInstallCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "install [item]",
		Aliases: []string{"apply", "i"},
		Short:   "re-apply the saved catalog items",
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r := newRunner(cmd)
			v := newFlagValues(cmd)
			if v.flag("version") {
				printVersion(r.out, v.flag("json"))
				return nil
			}
			// newApp moves a legacy layout first, like the TS CLI before every command.
			r.app = newApp(cmd)
			if err := refuseMisplaced(v); err != nil {
				return err
			}
			itemID := ""
			if len(args) > 0 {
				itemID = args[0]
			}
			if err := refuseCatalogFlags(v, itemID, false); err != nil {
				return err
			}
			return r.install(itemID, v)
		},
	}
	addCatalogFlags(cmd)
	return cmd
}

func (r *runner) install(itemID string, v flagValues) error {
	asJSON := v.flag("json")
	cfg, err := r.loadConfig()
	if err != nil {
		return err
	}
	// `install <item>` plans only that item.
	if itemID != "" {
		entry, err := r.saveEntryFor(itemID, &cfg, v)
		if err != nil {
			return err
		}
		plan, err := r.app.BuildPlan(cfg, []string{catalog.EntryKey(entry.Item, entry.Project)})
		if err != nil {
			return err
		}
		return r.applyAndReport(plan, cfg, v, asJSON)
	}
	// A bare install with ladder flags still configures the ladder, and then re-applies
	// everything saved, like any bare install.
	_, ladderFlag := v.firstGiven(ladderOnlyFlags...)
	if ladderFlag || v.has("runtime") {
		if _, err := r.saveEntryFor(config.LadderItem, &cfg, v); err != nil {
			return err
		}
	}
	if len(cfg.Catalog) == 0 {
		return usageErrorf("nothing to install yet; add a catalog item, e.g. `agent-config install %s` (see `agent-config catalog`)", config.LadderItem)
	}
	plan, err := r.app.BuildPlan(cfg, nil)
	if err != nil {
		return err
	}
	for _, w := range plan.Warnings {
		r.errorf("agent-config: warning: %s\n", w)
	}
	return r.applyAndReport(plan, cfg, v, asJSON)
}
