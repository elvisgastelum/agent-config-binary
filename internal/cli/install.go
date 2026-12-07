package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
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
	ladderOnlyFlags   = app.LadderFlags
	// updateOnlyFlags are Go-only: TS 0.26 answered them with "Unknown option".
	updateOnlyFlags = []string{"pre", "stable"}
)

// useGlobalFlags registers the global flags on a command, hidden where they do not belong, so
// that they are refused with the TS text instead of "unknown flag".
func useGlobalFlags(cmd *cobra.Command) {
	registerGlobalFlags(cmd)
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

// refuseCatalogFlags refuses the item flags without an item, the setting flags on uninstall
// and the ladder flags on any other item.
func refuseCatalogFlags(v flagValues, itemID string, uninstall bool) error {
	return app.CheckCatalogFlags(v.given, itemID, uninstall)
}

var numberRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// radixRe is a JavaScript 0x, 0o or 0b integer literal, which Number() reads without a sign.
var radixRe = regexp.MustCompile(`^0([xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)

// jsSpace is what JavaScript's String.prototype.trim strips.
const jsSpace = " \t\n\v\f\r\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// loadConfig loads the saved configuration.
func (r *runner) loadConfig() (config.Config, error) { return r.app.LoadConfig() }

// projectFlag is the --project value, nil when it was not passed.
func projectFlag(v flagValues) *string {
	if !v.has("project") {
		return nil
	}
	p := v.str("project")
	return &p
}

// catalogTarget is the item and scope a command names.
func (r *runner) catalogTarget(id string, v flagValues, forUninstall bool) (catalog.Item, string, error) {
	return r.app.CatalogTarget(id, projectFlag(v), forUninstall)
}

// ladderOptions is the ladder flags as app options.
func ladderOptions(v flagValues) app.LadderOptions {
	o := app.LadderOptions{
		Components: v.list("component"),
		Models:     v.list("model"),
		Efforts:    v.list("effort"),
		Reviews:    v.list("review"),
	}
	if v.has("min-lines") {
		n := v.str("min-lines")
		o.MinLines = &n
	}
	return o
}

// installOptions is the install flags as app options, prompting on stdout only in a terminal
// and warning on stderr.
func (r *runner) installOptions(v flagValues) app.InstallOptions {
	o := app.InstallOptions{
		Project:  projectFlag(v),
		Runtimes: v.list("runtime"),
		Ladder:   ladderOptions(v),
		Warn:     func(s string) { r.errorf("%s", s) },
	}
	for _, f := range app.SettingFlags() {
		if v.has(f) {
			if o.Settings == nil {
				o.Settings = map[string]string{}
			}
			o.Settings[f] = v.str(f)
		}
	}
	if r.stdinTTY && r.stdoutTTY {
		o.Prompt = r.text
	}
	return o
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
			r.app = newApp(cmd)
			itemID := ""
			if len(args) > 0 {
				itemID = args[0]
			}
			return r.install(itemID, v)
		},
	}
	useGlobalFlags(cmd)
	return cmd
}

func (r *runner) install(itemID string, v flagValues) error {
	asJSON := v.flag("json")
	cfg, err := r.loadConfig()
	if err != nil {
		return err
	}
	plan, err := r.app.PlanInstall(&cfg, itemID, r.installOptions(v))
	if err != nil {
		return err
	}
	// Only a bare install shows the skipped project entries.
	if itemID == "" {
		for _, w := range plan.Warnings {
			r.errorf("agent-config: warning: %s\n", w)
		}
	}
	return r.applyAndReport(plan, cfg, v, asJSON)
}
