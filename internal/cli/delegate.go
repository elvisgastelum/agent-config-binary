package cli

import (
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/delegate"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func newDelegateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delegate <role> <task|->",
		Short: "run a ladder agent headlessly and print only its reply",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Like DELEGATED_ENV and LEGACY_DELEGATED_ENV of delegate.ts; internal/paths reads the env.
			if p := paths.FromOS(); p.Setting("DELEGATED") != "" || slices.Contains(p.LegacySettings(), "MODEL_LADDER_DELEGATED") {
				_, _ = cmd.ErrOrStderr().Write([]byte("error: agent-config delegate cannot run inside an agent it started (no nested delegation).\n" +
					"  fix: answer with what you have, or reply STATUS: escalate so the caller climbs a rung.\n"))
				return exitPrinted(ExitNested)
			}
			v := newFlagValues(cmd)
			if len(args) == 0 || !tiers.IsRole(args[0]) {
				roles := make([]string, len(tiers.Roles))
				for i, r := range tiers.Roles {
					roles[i] = string(r)
				}
				return usageErrorf("delegate expects one of %s", strings.Join(roles, ", "))
			}
			role := args[0]
			tier := "fast"
			if v.has("tier") {
				tier = v.str("tier")
			}
			if !tiers.IsTier(tier) {
				return usageErrorf("unknown tier %q", tier)
			}
			verify := ""
			if v.has("verify") {
				verify = strings.Trim(v.str("verify"), jsSpace)
				if role != string(tiers.RoleEdit) {
					return usageErrorf("--verify only applies to delegate edit")
				}
				if verify == "" || strings.ContainsAny(verify, "\r\n") {
					return usageErrorf("--verify expects one single-line command")
				}
			}
			return runDelegate(cmd, v, args, role, tier, verify)
		},
	}
	useGlobalFlags(cmd)
	return cmd
}

// delegateRuntime is the runtime a delegating agent most likely runs in, else the first
// configured one (delegateRuntime of cli.ts). The pre-rename MODEL_LADDER_RUNTIME is no fallback.
func delegateRuntime(a *app.App, p paths.Paths, configured []tiers.Runtime) string {
	if r := p.Setting("RUNTIME"); r != "" {
		return r
	}
	if p.Var("CLAUDECODE") != "" {
		return "claude"
	}
	if len(configured) > 0 {
		return string(configured[0])
	}
	if d := a.DetectedRuntimes(); len(d) > 0 {
		return string(d[0])
	}
	return ""
}

// delegateSeconds reads --timeout or --max-time like seconds() in cli.ts.
func delegateSeconds(v flagValues, flag string, fallback float64) (time.Duration, error) {
	n := fallback
	if v.has(flag) {
		n = jsNumber(v.str(flag))
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return 0, usageErrorf("--%s expects seconds", flag)
	}
	if d := n * float64(time.Second); d < math.MaxInt64 {
		return time.Duration(d), nil
	}
	return time.Duration(math.MaxInt64), nil
}

// toFixed1Seconds is JavaScript's (ms / 1000).toFixed(1): the exact binary double, rounded
// to the nearest tenth with ties going up.
func toFixed1Seconds(ms int64) string {
	r := new(big.Rat).SetFloat64(float64(ms) / 1000)
	r.Mul(r, big.NewRat(10, 1))
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Div(r.Num(), r.Denom()) // floor, the value is not negative
	q, m := new(big.Int).DivMod(n, big.NewInt(10), new(big.Int))
	return q.String() + "." + m.String()
}

func runDelegate(cmd *cobra.Command, v flagValues, args []string, role, tier, verify string) error {
	a := newApp(cmd)
	cfg, err := a.LoadConfig()
	if err != nil {
		return err
	}
	p := a.Paths()
	runtime := ""
	if v.has("runtime") {
		if l := v.list("runtime"); len(l) > 0 {
			runtime = l[len(l)-1]
		}
	} else {
		runtime = delegateRuntime(a, p, catalog.LadderRuntimes(cfg))
	}
	if runtime == "" {
		return usageErrorf("no runtime found; pass --runtime")
	}
	if !tiers.IsRuntime(runtime) {
		return usageErrorf("unknown runtime %q", runtime)
	}
	cwd := a.Cwd
	if v.has("cwd") {
		cwd = v.str("cwd")
	} else if cwd == "" {
		if cwd, err = os.Getwd(); err != nil {
			return err
		}
	}
	if cwd, err = filepath.Abs(cwd); err != nil {
		return err
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return usageErrorf("--cwd %s is not a directory", cwd)
	}
	// The task comes from the arguments, or from stdin only when asked for with "-": an agent's
	// shell may hand over a stdin that never closes, so reading it implicitly could hang.
	prompt := strings.Trim(strings.Join(args[1:], " "), jsSpace)
	if prompt == "-" {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return err
		}
		prompt = strings.Trim(string(data), jsSpace)
	}
	if prompt == "" {
		return usageErrorf(`delegate needs a task: pass it as an argument, or "-" to read stdin`)
	}
	timeout, err := delegateSeconds(v, "timeout", 600)
	if err != nil {
		return err
	}
	maxTime, err := delegateSeconds(v, "max-time", 1200)
	if err != nil {
		return err
	}
	stderr := cmd.ErrOrStderr()
	runner := delegate.Runner{
		Paths: p,
		OnStart: func(t tiers.Tier, model string) {
			_, _ = fmt.Fprintf(stderr, "agent-config: %s %s (%s) running…\n", role, t, model)
		},
	}
	attempts := runner.Run(delegate.Request{
		Role:    tiers.Role(role),
		Tier:    tiers.Tier(tier),
		Runtime: tiers.Runtime(runtime),
		Prompt:  prompt,
		Cwd:     cwd,
		Climb:   !v.flag("no-climb"),
		Timeout: timeout,
		MaxTime: maxTime,
		Verify:  verify,
	}, cfg.Tiers[tiers.Runtime(runtime)])
	list := []*jsonc.Value{}
	for _, at := range attempts {
		line := fmt.Sprintf("agent-config: %s %s (%s) → %s in %ss", role, at.Tier, at.Model, at.Status, toFixed1Seconds(at.DurationMs))
		if at.Error != "" {
			line += ": " + at.Error
		}
		_, _ = io.WriteString(stderr, line+"\n")
		members := []jsonc.Member{
			{Key: "tier", Value: jsonc.NewString(string(at.Tier))},
			{Key: "model", Value: jsonc.NewString(at.Model)},
			{Key: "status", Value: jsonc.NewString(string(at.Status))},
			{Key: "durationMs", Value: jsonc.NewNumber(strconv.FormatInt(at.DurationMs, 10))},
		}
		if at.Error != "" {
			members = append(members, jsonc.Member{Key: "error", Value: jsonc.NewString(at.Error)})
		}
		list = append(list, jsonc.NewObject(members...))
	}
	members := []jsonc.Member{
		{Key: "runtime", Value: jsonc.NewString(runtime)},
		{Key: "role", Value: jsonc.NewString(role)},
	}
	reply := ""
	if len(attempts) > 0 {
		last := attempts[len(attempts)-1]
		reply = last.Reply
		members = append(members, jsonc.Member{Key: "status", Value: jsonc.NewString(string(last.Status))})
	}
	members = append(members,
		jsonc.Member{Key: "reply", Value: jsonc.NewString(reply)},
		jsonc.Member{Key: "attempts", Value: jsonc.NewArray(list...)},
	)
	if err := writeOut(cmd.OutOrStdout(), v.flag("json"), jsonc.NewObject(members...), reply); err != nil {
		return err
	}
	switch {
	case len(attempts) == 0 || attempts[len(attempts)-1].Status == delegate.StatusError:
		return exitPrinted(ExitFailure)
	case attempts[len(attempts)-1].Status == delegate.StatusDone:
		return nil
	}
	return exitPrinted(ExitPartial)
}
