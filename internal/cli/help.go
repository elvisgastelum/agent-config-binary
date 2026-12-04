package cli

import "github.com/elvisgastelum/agent-config/internal/version"

// helpBody is the usage text the TS CLI prints for every --help, after its version line.
const helpBody = `Configure Claude Code, OpenCode, Codex and Pi from a catalog of abilities, such as
the model ladder (route reads and edits to the cheapest capable model: fast → balanced
→ deep), Kaneo work tracking, title-only commits, the /continue and /brief actions for
Kaneo or .plans store tickets, T3 Code integration, and a Claude Code status line.
Also installed as ` + "`" + `agi` + "`" + ` (short alias) and ` + "`" + `model-ladder` + "`" + ` (its name before 0.3.0).

Usage:
  agent-config                     open the TUI (in a terminal)
  agent-config install             re-apply the saved catalog items (` + "`" + `agi i` + "`" + ` for short)
  agent-config install <item>      add a catalog item, e.g. ` + "`" + `agi install model-ladder` + "`" + ` or
                                   ` + "`" + `agi install kaneo` + "`" + ` (--project <dir> for one repository
                                   instead of your user config; not model-ladder)
  agent-config catalog             list catalog items and where they are installed
  agent-config status              list what agent-config installed and whether it changed
  agent-config uninstall [flags]   remove it and restore what it replaced
  agent-config uninstall <item>    remove only that catalog item (--project <dir> for its project copy)
  agent-config doctor              check runtimes and prerequisites
  agent-config config              print the saved configuration and its path
  agent-config self-update         update agent-config itself (--dry-run only checks);
                                   ` + "`" + `agent-config update` + "`" + ` and ` + "`" + `agi u` + "`" + ` are the same command
  agent-config fix-claude-code      in a terminal: pick the Mac (this one or an ssh host), then
                                   diagnose or fix, with the admin password typed hidden
  agent-config fix-claude-code diagnose|fix
                                   macOS: unblock a Claude Code binary that macOS refuses to launch
                                   (diagnose changes nothing; fix removes its quarantine flag and, if
                                   the launch still hangs, restarts syspolicyd with sudo)
  agent-config fix-claude-code remote <host> [diagnose|fix]
                                   the same on another Mac over ssh (an ssh alias or user@host; that
                                   Mac needs agent-config installed)
  agent-config delegate <role> [--tier t] [--runtime r] "<task>"
                                   run a ladder agent headlessly and print only its reply; role is
                                   read | explore | research | design | ux | edit | review;
                                   for agents that cannot spawn subagents ("-" reads the task from
                                   stdin; put a task that starts with - after --)

Flags:
  --runtime <id>                 claude | opencode | codex | pi (repeatable; default: saved, else detected)

Model ladder flags (` + "`" + `install model-ladder` + "`" + `; on a bare ` + "`" + `install` + "`" + ` they install the ladder too):
  --component <id>               agents | skill | instructions | read-guard | review-models (repeatable; default: saved, else all)
  --model <runtime>:<tier>=<id>  model for a rung, e.g. claude:fast=claude-haiku-5-5 (repeatable)
  --effort <runtime>:<tier>=<l>  low | medium | high, e.g. codex:deep=high (repeatable)
  --review <lens>=<tier>         rung for a Gentle AI review agent, e.g. review-risk=deep (repeatable)
  --min-lines <n>                read guard threshold (default 350)

Other flags:
  --yes                          apply or uninstall without asking
  --dry-run                      show the plan, write nothing
  --project <dir>                catalog item: install into this repository instead of user scope
  --url <base-url>               kaneo: Kaneo base URL, e.g. https://kaneo.example.com (default:
                                 saved, else an existing kaneo MCP entry, else asked)
  --figma-design-led <mode>      figma-source-of-truth: required | suggested | off per track
  --figma-frontend <mode>        (defaults: design-led required, frontend and backend suggested,
  --figma-backend <mode>         other off; default: saved, else these)
  --figma-other <mode>
  --figma-human-review <tracks>  design-led | design-led,frontend | none (default design-led)
  --force                        uninstall files even if they changed since install
  --json                         print one JSON document to stdout
  -v, --version / -h, --help

Fix flags (` + "`" + `fix-claude-code` + "`" + `):
  --binary <path>                target this claude binary instead of finding it
  --timeout <seconds>            bound each launch test (default 20)
  --password-stdin               read the admin password from the first line of stdin
  --password-file <path>         read the admin password from the first line of a file
  Without either flag, ` + "`" + `remote <host> fix` + "`" + ` prompts for the password without echo; a local ` + "`" + `fix` + "`" + `
  runs sudo non-interactively (the TUI's "Fix Claude Code permissions" asks hidden for both). The
  password goes through stdin only, never as an argument, and is never saved.

Delegate flags:
  --tier <fast|balanced|deep>    first rung (default: fast)
  --no-climb                     do not climb to the next rung on partial/escalate/failure
  --cwd <dir>                    working directory for the agent (default: current)
  --timeout <seconds>            limit for one rung (default 600)
  --max-time <seconds>           limit for all rungs together (default 1200)
  --verify "<command>"           edit only: the one shell command the agent may run to check
                                 its change (without it, Claude and Pi edit agents get no shell)

Exit codes: 0 ok, 1 a step failed, 2 usage error or refusal,
3 uninstall kept files you edited (re-run with --force) / delegate ended partial or escalate,
4 delegate refused: already running inside a agent-config delegated agent, 130 cancelled.`

// helpText is the root usage text, headed by the program version.
func helpText() string { return "agent-config " + version.Version + "\n" + helpBody }
