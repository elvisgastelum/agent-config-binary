// Command fakeruntime stands in for the claude, codex, opencode and pi CLIs in the delegate
// tests (the FAKE script of tests/delegate.test.ts). It logs its argv, stdin and delegation
// marker to $FAKE_LOG and answers per model from FAKE_PLAN ("model=status,..."): done,
// partial, escalate, crash, sleep or trap (wait for SIGTERM, log it to $FAKE_TERM_LOG).
// Codex writes its reply to the -o file like the real one; Claude wraps it in
// --output-format json.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

func main() {
	// A trap plan catches SIGTERM from the start, so a signal sent before the trap branch
	// is reached is still recorded there.
	var term chan os.Signal
	if strings.Contains(os.Getenv("FAKE_PLAN"), "=trap") {
		term = make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
	}
	args := os.Args[1:]
	stdin := ""
	if slices.Contains(args, "-") {
		b, _ := io.ReadAll(os.Stdin)
		stdin = string(b)
	}
	flag := ""
	for _, f := range []string{"--model", "-m"} {
		if slices.Contains(args, f) {
			flag = f
			break
		}
	}
	model := "default"
	if flag != "" {
		// Like args[args.indexOf(flag) + 1]: a missing value is "undefined" in JavaScript.
		model = "undefined"
		if i := slices.Index(args, flag); i+1 < len(args) {
			model = args[i+1]
		}
	}
	// Windows needs an .exe name to run the program; behaviour keys on the bare runtime name.
	bin := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	line, _ := json.Marshal(map[string]any{"bin": bin, "args": args, "stdin": stdin, "delegated": os.Getenv("AGENT_CONFIG_DELEGATED")})
	if f, err := os.OpenFile(os.Getenv("FAKE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
	}
	plan := map[string]string{}
	for _, p := range strings.Split(os.Getenv("FAKE_PLAN"), ",") {
		if k, v, ok := strings.Cut(p, "="); ok {
			plan[k] = v
		}
	}
	status := "done"
	if s := plan[model]; s != "" {
		status = s
	}
	if status == "crash" {
		fmt.Fprint(os.Stderr, "boom\n")
		os.Exit(7)
	}
	if status == "trap" && term != nil {
		// Record SIGTERM in $FAKE_TERM_LOG and exit, like a child ended by spawnSync's timeout.
		<-term
		if f, err := os.OpenFile(os.Getenv("FAKE_TERM_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.WriteString("SIGTERM\n")
			_ = f.Close()
		}
		os.Exit(0)
	}
	if status == "sleep" {
		time.Sleep(5 * time.Second)
	}
	reply := "STATUS: " + status + "\nANSWER:\n- answered by " + model
	switch {
	case strings.HasSuffix(bin, "claude"):
		out, _ := json.Marshal(map[string]any{"type": "result", "result": reply, "is_error": false})
		_, _ = os.Stdout.Write(out)
	case slices.Contains(args, "-o"):
		if i := slices.Index(args, "-o"); i+1 < len(args) {
			_ = os.WriteFile(args[i+1], []byte(reply), 0o644)
		}
	default:
		fmt.Print(reply)
	}
}
