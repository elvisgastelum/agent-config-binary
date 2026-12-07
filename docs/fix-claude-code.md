# fix-claude-code

`agi fix-claude-code diagnose|fix` and `agi fix-claude-code remote <host> [diagnose|fix]` port
`src/macfix.ts` of the TypeScript CLI (TS_REF) into `internal/macfix`; `internal/cli/fixclaudecode.go`
wires the flags `--binary`, `--timeout`, `--password-stdin` and `--password-file`.

## Repair sequence

Every side effect goes through `macfix.System` (`RealSystem` runs real commands), so tests replay
the TypeScript sequence with a fake Mac: find the binary (login shell `command -v claude`,
`$HOMEBREW_PREFIX/bin`, `~/.local/bin`, `~/.claude/local`), check its signature, Team ID
`Q6L2SF6YDW` and notarization, read its quarantine flag, launch it with `--version`; in fix
mode remove the quarantine flag, then restart syspolicyd with `sudo killall syspolicyd`. Exit
codes: 0 launches, 1 still failing, 2 refused. On any system other than macOS, diagnose and fix
print `FAIL fix-claude-code repairs macOS only...` and exit 2 without running anything;
`remote <host>` works from any system with ssh.

## The admin password

It only ever travels through stdin:

- locally it comes from `--password-file` or `--password-stdin` (first line) and reaches sudo
  as `sudo -S -p '' killall syspolicyd` with the password on sudo's stdin; without either flag
  sudo runs with `-n`;
- for `remote <host> fix` without either flag it is typed at a hidden prompt (the terminal is
  in raw mode, nothing is echoed, Ctrl-C exits 130) and is written to ssh's stdin, where the
  remote CLI reads it with `--password-stdin`;
- in the full-screen fix flow it is typed into a dedicated masked reader (see below);
- it is never an argument, an environment variable, a log or error line, a file or the config.

## The fix flow in the full-screen app

`agi fix-claude-code` with no target, in a terminal, opens the full-screen app straight on the
fix flow without the main menu (TS `runFixTui`); the main menu entry "Fix Claude Code
Permissions (MacOS)" opens the same flow (`internal/tui/macfix`). Without a terminal it exits
with the 0.26 usage error `no terminal for the picker; pass diagnose, fix or remote <host> to
fix-claude-code`.

The questions follow TS `fixFlow`: which Mac (This Mac, the hosts of `~/.ssh/config`, or another
one typed by hand and checked with `IsSafeHost`), Diagnose or Fix, and for Fix where the admin
password comes from: typed now, the first line of a file, or none for passwordless sudo. Esc
goes back one question; at the first one it returns to the menu, or cancels with 130 when the
flow was opened by `fix-claude-code`. On "This Mac" off macOS the flow refuses like the CLI
(`FAIL fix-claude-code repairs macOS only...`, exit 2) instead of running anything.

The typed password lives in a byte buffer (`secret`) that is never a string field of the model:
the view shows one mask symbol per character (`•`, or `*` in accessible mode), every fmt verb
prints `[redacted]`, and the bytes sit behind a second pointer so a dump of the model, or a
panic value, prints an address only. Backspace, growth, Esc, Ctrl+C and the hand-off to the fixer wipe
the bytes; the fixer takes the password once, off the bubbletea goroutine, and sends it on stdin
as above. The fixer's lines, and for a remote Mac the ssh output (escape sequences and carriage
returns stripped, ssh in `BatchMode`), go to a log in the result view instead of the screen, and
are printed again after the app quits.

## Fixing each other

The remote command keeps the 0.26 arguments, so a TypeScript and a Go machine can fix each
other. The Go side locates the remote CLI with `macfix.Launcher`:
`${AGENT_CONFIG_BIN_DIR:-$HOME/.local/bin}/agent-config` first, then `agent-config` or `agi` on
the remote PATH widened with `/opt/homebrew/bin` and `/usr/local/bin`. The version probe accepts
the bare semver both CLIs print, including a pre-release such as `0.30.0-dev`, which orders
before its release; the remote needs at least 0.23.0.

A TypeScript 0.26 machine is stricter when it fixes a Go machine: it runs only
`${AGENT_CONFIG_BIN_DIR:-$HOME/.local/bin}/agent-config` and accepts only a bare `x.y.z`, so the
Go machine must be a release build (version set with `-ldflags`, not the default `-dev`)
reachable under that name.
