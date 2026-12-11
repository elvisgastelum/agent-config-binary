# Windows

## Purpose

This page settles the RIG-60 questions about how `agi` behaves on native Windows. The TypeScript CLI has no Windows reference, so goldens cannot define Windows output (plan finding 8). Each topic below states the facts with sources, one explicit decision, and the Windows test a named story must run on `windows-latest`. The hook entry contract of RIG-37 and the Windows stories RIG-61, RIG-62, RIG-63 and RIG-66 build on it.

Repo, TS-reference and plan facts (plan findings and facts, file:line references) cite the file, not a URL; they describe agent-config 0.26.x and this repo at the commit this doc lands in.

Facts marked unverified are not settled. Each one is a test and is listed under Open checks.

## Home and config folders

**Facts**

- Claude: "On Windows, `~/.claude` means `%USERPROFILE%\.claude`". https://code.claude.com/docs/en/settings
- With `CLAUDE_CONFIG_DIR` set, "every `~/.claude` path ... lives under that directory instead. The same applies to `.claude.json`, which otherwise sits at `~/.claude.json`". https://code.claude.com/docs/en/claude-directory
- Node `os.homedir()` uses `USERPROFILE` on Windows, else the profile directory. https://nodejs.org/api/os.html#oshomedir . Bun's does the same. https://bun.com/reference/node/os/homedir
- Claude Code and Pi call `os.homedir()` (Claude Code: unverified, covered by the `USERPROFILE` versus `HOME` row under Open checks). OpenCode's `global-roots.ts` calls `os.homedir()`; whether it ships on Node or Bun, both behave the same. So none of them reads `HOME` on Windows.
- OpenCode: `global-roots.ts` uses `os.homedir()` and `XDG_CONFIG_HOME || ~/.config`, with no win32 or APPDATA branch. Config is `%USERPROFILE%\.config\opencode`, data is `~\.local\share\opencode`. https://raw.githubusercontent.com/anomalyco/opencode/dev/packages/util/src/global-roots.ts
- Issue 8235 confirms XDG paths on Windows. It was closed as stale. https://github.com/anomalyco/opencode/issues/8235
- `OPENCODE_CONFIG_DIR` is additive: it is searched like `.opencode` and the global config is always loaded. Status is from search snippets only: unverified. https://opencode.ai/docs/config/ , https://github.com/anomalyco/opencode/pull/47468
- `opencode debug paths` prints the resolved paths. https://opencode.ai/docs/cli/
- Codex: `CODEX_HOME` (empty means unset, must exist if set), else home plus `.codex`. https://raw.githubusercontent.com/openai/codex/main/codex-rs/utils/home-dir/src/lib.rs
- Codex docs say `%USERPROFILE%\.codex` on Windows. https://developers.openai.com/codex/app/windows.md
- Pi: `getAgentDir()` is `PI_CODING_AGENT_DIR` (`~` expanded), else `join(homedir(), ".pi", "agent")`, with no platform branch. https://raw.githubusercontent.com/badlogic/pi-mono/main/packages/coding-agent/src/config.ts , https://pi.dev/docs/latest/configuration
- Repo today: `internal/paths/paths.go` reads `HOME`, then falls back to `user.Current().HomeDir`. `Posix()` is the only Platform, with a note that the Windows epic adds its own.

**Decision**

Add a `windows` Platform in `internal/paths`. On Windows, `Home()` is `USERPROFILE`, then `user.Current().HomeDir`. `HOME` is ignored: Git Bash and MSYS set it and it may differ, and the Node tools ignore it.

Env overrides keep POSIX semantics (empty means unset): `CLAUDE_CONFIG_DIR`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`. `OPENCODE_CONFIG_DIR` is not read (additive, TS parity). No `%APPDATA%` anywhere: this matches OpenCode and keeps one layout.

| Item | Default on Windows |
| --- | --- |
| Claude | `%USERPROFILE%\.claude` and `%USERPROFILE%\.claude.json` |
| OpenCode | `%USERPROFILE%\.config\opencode` |
| Codex | `%USERPROFILE%\.codex` |
| Pi | `%USERPROFILE%\.pi\agent` |
| agi state | `%USERPROFILE%\.local\state\agent-config` |
| agi config | `%USERPROFILE%\.config\agent-config\config.json` |

**Windows test (RIG-61)**

- Paths table test with `USERPROFILE=C:\Users\Jane Doe` and a different `HOME`.
- On a `windows-latest` runner with each runtime installed, compare against `opencode debug paths` and each runtime's real config write location.

## Hook shell, entry form and the fixed shim

**Facts** (all https://code.claude.com/docs/en/hooks)

- Shell form runs the command "in sh -c on macOS and Linux, Git Bash on Windows, or PowerShell when Git Bash isn't installed". `CLAUDE_CODE_GIT_BASH_PATH` points at a non-default Git Bash.
- The `shell` field is "bash" or "powershell". Default is "bash", or "powershell" on Windows without Git Bash. It is "Ignored when args is set".
- Exec form: when `args` is present, "command is resolved as an executable on PATH and spawned directly with args as the argument vector, with no shell involved". `command` may be an absolute path. `${CLAUDE_PROJECT_DIR}` and `${CLAUDE_PLUGIN_ROOT}` are substituted into `command` and `args` as plain strings.
- `onFailure` is "continue" or "block" and needs Claude Code v2.1.295 or later. With "block", a failure "does what exit code 2 does", so a PreToolUse failure blocks the tool call.
- A failure is: fails to start (executable missing), exit other than 0 or 2, timeout, or invalid JSON output. By default on most events the action still proceeds (fail open).
- On Windows without Git Bash, a shell-form PreToolUse or PermissionRequest hook with `onFailure` unset "can instead block" ("blocking because Git Bash wasn't found...").
- What an explicit `"shell": "bash"` does without Git Bash: the doc does not say. Unverified.
- The Claude Code version that added `args`: unverified.
- Plan finding 24: a POSIX `command -v agi` check is a parse error in PowerShell (exit 1) (plan finding 24; not re-verified). It no longer drives the decision since exec form is chosen.

**Decision**

Hook entries use exec form at both scopes on all OSes, never shell form. No entry uses `"shell": "bash"` or a polyglot command. This removes the Git Bash versus PowerShell difference and all quoting (see Quoting and backslashes).

- User scope, guard events (PreToolUse, PermissionRequest): `{"type":"command","command":"<absolute fixed shim path>","args":["hook","<name>"],"onFailure":"block"}`. Other events use the same entry without `onFailure`: `{"type":"command","command":"<absolute fixed shim path>","args":["hook","<name>"]}`.
  - Windows shim path: `%USERPROFILE%\.local\share\agent-config\bin\agi.exe`. `XDG_DATA_HOME` is honoured like the other XDG vars.
  - The shim is a real `.exe` launcher shipped in the release zip. It is not a copy of `agi.exe` and not a `.cmd`, `.bat` or `.ps1`.
  - It runs the `agi.exe` recorded in a target file beside it. It passes stdin, stdout, stderr and the exit code through.
  - When the target is missing it prints an install line to stderr and exits 2.
  - A Windows install channel updates the target file, never the shim path; `make install` does not install the shim. A locked running `agi.exe` (finding 15) therefore never blocks the shim.
  - `install.ps1` and Scoop install the launcher: they copy `agi-hook-shim.exe` from the zip to `<data dir>\bin\agi.exe` and write `agi.target` beside it, one line naming the `agi.exe` they installed (see Install channels and Scoop below).
  - `install.ps1` and Scoop install no `agent-config` or `model-ladder` aliases (symlinks need Developer Mode or admin, and a copy would go stale on self-update; GoReleaser cannot emit Scoop aliases). Only `make install` from Git Bash adds them, as hard links.
  - On Linux and macOS the shim is `$XDG_DATA_HOME/agent-config/bin/agi` (default `~/.local/share/agent-config/bin/agi`), a POSIX sh script written by agi through a file Op. It runs the first `agi` found on PATH, then in the install.sh, Homebrew and AUR bin dirs, and exits 2 with an install line when none is found, so switching channels needs no re-apply.
- Project scope (committed, used by any teammate), guard events: `{"type":"command","command":"agi","args":["hook","<name>"],"onFailure":"block"}`. Other events omit `onFailure`.
  - A missing `agi` fails to start. With `onFailure: "block"` that blocks like exit 2. This is fail closed in every shell, Git Bash or not.
  - Limit against decision project-hooks: the blocking text is Claude Code's start-failure text, not our install link. The install link lives in `agi doctor` and the README. RIG-37 records the exact text Claude shows.
- `onFailure: "block"` goes on guard events (PreToolUse, PermissionRequest) at both scopes. Other events leave it unset.
- Minimum Claude Code version for this contract: 2.1.295 (`onFailure`). `agi doctor` does not check the Claude Code version yet, so it gives no warning below it. If `args` turns out to be newer, raise the minimum.

**Windows test (RIG-37 contract, RIG-62 on windows-latest)**

- Matrix: {Git Bash installed, absent} x {agi present, absent} x {user, project scope}.
- Present: the guard verdict is honoured. Absent: the tool call is blocked. Record Claude's message.
- Run the same on Linux and macOS.
- Verify `args` is honoured at the minimum version, and run exec form on a Claude Code version below 2.1.295 too, to find where `args` arrived. Raise the minimum if needed.

## Install channels

`install.ps1` and Scoop install the release zip; `make install` from Git Bash builds
from a clone and installs `agi.exe` with hard-linked `agent-config.exe` and
`model-ladder.exe`, but no hook launcher. [install.md](install.md#windows-installps1)
has the full `install.ps1` reference. In short:

- It picks the machine's native architecture (`IsWow64Process2`, then the registry
  and environment), so an emulated x64 PowerShell on ARM64 gets the `windows_arm64`
  zip. Only amd64 and arm64 are accepted.
- The default bin dir is `%USERPROFILE%\.local\bin` (`-BinDir` or
  `AGENT_CONFIG_BIN_DIR` override it); the bin dir is added to the user `PATH`.
- It reinstalls over a running `agi.exe`: it holds the `agi.exe.updating` lock that
  `agi self-update` uses, stages `.new` files, renames the old binaries to `.old` and
  moves the new ones in. A still-running `agi.exe.old` is removed by `agi` at its next
  start. A locked binary that cannot be renamed rolls the install back.
- It writes the launcher `<data dir>\bin\agi.exe` and `agi.target`, naming
  `<bin dir>\agi.exe`.
- It takes over a TypeScript install made under Git Bash: it runs the downloaded
  `agi.exe finish-upgrade --yes` before the swap
  ([install.md](install.md#installps1-on-windows)).
- The last channel to install (`install.ps1` or Scoop) owns `agi.target`; each
  install or update rewrites it to name its own `agi.exe`.

## Scoop

The Scoop manifest ([release.md](release.md#scoop)) shims `agi.exe` and
`agi-hook-shim.exe`. Its `post_install` installs the launcher:

- It copies `agi-hook-shim.exe` to `<data dir>\bin\agi.exe` (data dir =
  `$XDG_DATA_HOME\agent-config`, default `%USERPROFILE%\.local\share\agent-config`)
  and writes `agi.target` beside it. The launcher is replaced only when its hash
  differs; the old one is renamed to `agi.exe.old` first, since a running hook
  may hold it open, and that file is deleted after the copy when it is free.
- `agi.target` names the `current` junction path,
  `...\scoop\apps\agent-config\current\agi.exe`, not the version directory. Scoop
  runs `post_install` after linking `current`, so `$dir` is that path, and
  `scoop update` repoints the junction, so the target stays valid across updates.
  `post_install` rewrites it on every install and update anyway, which also covers
  Scoop's `no_junction` mode, where `$dir` is the version directory.
- `agi self-update` never rewrites the target: it refuses package-managed installs
  and prints `scoop update agent-config`.
- Uninstall leaves the launcher and a target naming a removed path (GoReleaser's
  `scoops` has no `pre_uninstall`). Hooks then fail closed with exit 2 and the
  install line.
- So run `agi uninstall` before `scoop uninstall agent-config`: it removes the
  hook and status line entries while `agi` still exists. Run after, the entries
  stay and every guarded tool call is blocked until they are removed by hand.
- `scoop install -g` writes the launcher for the installing user only.
- If `install.ps1` and Scoop are both used, the last channel to install wins
  `agi.target`.

## Exec-form .exe requirement

**Facts**

- "On Windows, exec form requires command to resolve to a real executable such as a .exe. The .cmd and .bat shims that npm, npx, eslint, and other tools install in node_modules/.bin are not executables and can't be spawned without a shell." https://code.claude.com/docs/en/hooks
- Plan decision windows-install: the Windows install path is `git clone` + `make install` from Git Bash. With `OS=Windows_NT` (set by Windows, so Git Bash has it) the Makefile installs `$(BINDIR)/agi.exe` and hard-links `agent-config.exe` and `model-ladder.exe` to it, since `ln -s` copies under Git Bash. `TestInstallWindowsExe` checks this on `windows-latest` (RIG-62). It does not change `PATH`.

**Decision**

Every hook `command` on Windows resolves to a `.exe`. The user shim is `agi.exe`. At project scope, `agi` must resolve to `agi.exe` on PATH. `make install`, `install.ps1` and Scoop each install `agi.exe` with no `.cmd` or `.ps1` wrapper. `install.ps1` adds its bin dir to the user `PATH`; after `make install` the bin dir must be on `PATH` already.

**Windows test (RIG-62)**

From a Claude hook, exec form resolves `agi` after `make install`. `TestInstallWindowsExe` covers the install; the hook resolving `agi` on `PATH` is still open.

## Quoting and backslashes

**Facts**

- With Git Bash, `${CLAUDE_PLUGIN_ROOT}` expands to a backslash path and bash eats the backslashes (`C:Usersusername.claude... command not found`). The issue was closed "not planned" by the stale bot on 2026-03-05 with no fix. The thread's only workaround is `cygpath`. https://github.com/anthropics/claude-code/issues/21878
- Plan fact 27 says to quote `${CLAUDE_PROJECT_DIR}`. Forward slashes or quoting as a fix are not documented: unverified.

**Decision**

`agi` never puts a path inside a shell-form command. Exec form passes argv without a shell, so backslashes and spaces in the shim path need no quoting. The JSON writer does the JSON escaping (`\\`).

No `${CLAUDE_PROJECT_DIR}` appears in agi's entries. `agi hook` takes the project dir from the `CLAUDE_PROJECT_DIR` environment variable Claude exports to hooks (plan fact 27: "${CLAUDE_PROJECT_DIR} is exported"), not from a path in the command.

Paths inside hook input (`tool_input.file_path` and similar) may use backslashes or drive letters. Guards normalise them with `filepath` on Windows (RIG-62).

**Windows test (RIG-62)**

- Shim under a profile path with a space (`C:\Users\Jane Doe`).
- Guard input with `C:\` and forward-slash forms.

## Status line command

`statusLine` has no exec form: Claude Code runs its command through a shell, Git Bash on
Windows when it is installed, else PowerShell (https://code.claude.com/docs/en/statusline).
`hookcmd.StatusLineCommand` (`internal/hookcmd/statusline.go`) builds the command from the
user shim path (RIG-106):

- macOS and Linux: the shim path double-quoted, then `statusline` (TS parity).
- Windows: the launcher path with forward slashes, then `statusline`. When the path is a
  plain word (only letters, digits and `_ . / : - ~ +`, not starting with `-` or `~`) it
  is unquoted, so the same string runs in Git Bash and in PowerShell. Otherwise (a space
  in the profile path, as in `C:/Users/Jane Doe/...`) it is POSIX single-quoted, which
  only Git Bash runs.

Limit: no quoting works in both shells (a quoted first word is a PowerShell parse error
without `&`, and a leading `&` is a bash syntax error). So on Windows without Git Bash,
where Claude Code runs the status line in PowerShell, a launcher path that is not a plain
word gives no status line. Hooks are not affected: they use exec form.

## Symlink privileges and the restore fallback

**Facts**

- `SYMBOLIC_LINK_FLAG_ALLOW_UNPRIVILEGED_CREATE` lets a non-elevated process create links only with Developer Mode on. Otherwise `SeCreateSymbolicLinkPrivilege` (admin) is needed. https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-createsymboliclinkw
- Go `os.Symlink` on Windows tries the unprivileged flag first and retries without it. https://go.googlesource.com/go/+/refs/heads/master/src/os/file_windows.go
- The error without privilege is likely `ERROR_PRIVILEGE_NOT_HELD` (1314): unverified.
- Directory junctions (`mklink /J`) are made without the symlink privilege. The page does not state this explicitly: unverified. https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/mklink
- TS restores a replaced symlink with `symlinkSync` (`src/ops.ts:688`, `:1000`, plan finding 8).
- The rollback at `internal/ops/ops.go:213-225` compiles on Windows (`GOOS=windows go build ./...` passes); its behaviour on junctions and directory links is untested.

**Decision**

Create or restore a link with `os.Symlink`. If it fails on Windows:

- A directory link whose target is an absolute path on a local volume is recreated as a junction.
- Any other link (file target, relative target, UNC target) is not replaced by a copy. The step fails with a message naming the path and target and saying "enable Developer Mode or run as administrator". The backup stays. The manifest entry stays, so re-running uninstall retries.
- Never a silent copy.

The `ops.go` rollback is tested on junctions and directory links before it is relied on.

**Windows test (RIG-61)**

- Runner without Developer Mode and non-admin.
- Uninstall restoring a dir link: a junction is made.
- Uninstall restoring a file link: clear error, backup and manifest kept, retry succeeds after enabling Developer Mode.
- Assert the exact error code (confirms 1314).
- Run the `ops.go` rollback on a junction and on a directory link.

## Backup paths for drive letters

**Facts**

- `internal/manifest/backup.go:30-31` builds `<backups>/<stamp>/<path without leading "/">`. TS does the same (`src/ops.ts:647-654`).
- A path like `C:\Users\x\f` would be joined as is. "C:" in the middle of a path is invalid on Windows.
- Go `filepath.VolumeName` gives `C:` or `\\server\share` (UNC). Issue 56336 notes edge cases (`\\?\` and `\\.\` prefixes). https://golang.org/issue/56336

**Decision**

On Windows the backup destination is `<backups>\<stamp>\<volume>\<rest>`. Volume `C:` becomes `C`. UNC `\\server\share` becomes `UNC\server\share`. Paths with a `\\?\` or `\\.\` prefix are refused with an error, because agi never writes there.

Restore uses the backup path recorded in the manifest and never recomputes it. POSIX output is unchanged (TS parity). The stamp already has no `:`.

**Windows test (RIG-61)**

Backup and restore for `C:\...`, `D:\...` and a UNC path. Manifest round-trip.

## The shell splitter and PowerShell / cmd syntax

**Facts**

- TS `assets/shell-split.mjs` is POSIX-only. It splits on `&&`, `||`, `;`, `&` and newline, and on pipes `|` and `|&`. `'` is literal. `"` allows `\` escapes and `$VAR` expansion. Unquoted `\` escapes. Heredocs are skipped. `$( )` and backticks are not parsed by it; planning-guard masks them (`assets/planning-guard.mjs:843-897`).
- Read from `assets/shell-split.mjs` in the TS 0.26 reference. PowerShell: backtick is not an escape to the splitter. `$env:X` becomes `$env` plus `:X`. A leading `&` call operator yields an empty command name.
- Read from `assets/shell-split.mjs` in the TS 0.26 reference. cmd: `^` and `%VAR%` stay literal. `&` and `&&` split.
- "With Git for Windows, Claude Code uses Git Bash for the Bash tool". "If Git for Windows is not installed, Claude Code uses PowerShell as the shell tool instead". https://code.claude.com/docs/en/setup
- `CLAUDE_CODE_GIT_BASH_PATH` is the `bash.exe` path. https://code.claude.com/docs/en/env-vars
- The PowerShell tool is named `PowerShell`. It is enabled with `CLAUDE_CODE_USE_POWERSHELL_TOOL=1` and automatically on Windows without Git Bash. It is a preview. https://code.claude.com/docs/en/tools-reference
- The hooks docs show the matcher `Bash|PowerShell`. https://code.claude.com/docs/en/hooks

**Decision**

The Go splitter stays a POSIX (bash) splitter on every OS, matching TS. It is not taught PowerShell or cmd.

The decision: guards that act on commands (planning-guard, brief guard) treat as opaque, and deny while their guard is active, any command they cannot read. As built, only planning-guard does (see below):

- A Bash command whose command word is `powershell`, `pwsh` or `cmd` (or the `.exe` forms), or that contains a `-Command` or `/c` payload.
- Every call of Claude's `PowerShell` tool. The guard does not parse PowerShell, so its input is opaque and denied while planning is active.

Guard matchers are `Bash|PowerShell`. Command names are matched case-insensitively with an optional `.exe` on Windows.

As built (RIG-63), only planning-guard applies these rules (`internal/hooks/planningguard/windows.go`). It denies every `PowerShell` tool call while planning is active, and treats as opaque a Bash command that runs `powershell`, `pwsh`, `cmd`, `wsl`, a WSL distribution launcher, `winpty`, `start`, `conhost`, `wt`, `runas` or an 8.3 short name, or that holds a `-Command`, `/c`, `//c`, `/k`, `//k`, `/r`, `//r`, `-EncodedCommand`, `-enc` or `-ec` word. Limits:

- brief-guard lists `PowerShell` in its matcher on Windows but has no rule for it, so it lets every `PowerShell` tool call through, as it does any tool it does not check.
- `wmic`, `cscript`, `wscript`, `mshta` and `.bat` or `.cmd` runners are not on the opaque list. planning-guard does not look inside what they run, so a write they make is unchecked.

On Windows, planning and brief (and any action whose guard reads shell commands) require Git for Windows, so store commands come through the Bash tool (Git Bash). Without Git Bash every command arrives through the PowerShell tool, so every PowerShell tool call is denied while planning is active (brief-guard lets it through), with a message to install Git for Windows. `agi doctor` on Windows warns when Git Bash is not found. The `git bash` line looks at `CLAUDE_CODE_GIT_BASH_PATH`, then `Git\bin\bash.exe` and `Git\usr\bin\bash.exe` under `ProgramFiles`, `ProgramW6432`, `ProgramFiles(x86)` and `LocalAppData\Programs`, then `bash` on PATH, ignoring the WSL launcher in `System32` and `WindowsApps` (RIG-107). The planning skill text also says Git for Windows is required on Windows.

**Windows test (RIG-62)**

- Guard fixtures for `pwsh -Command ...`, `cmd /c ...` and PowerShell tool input (all denied while active). Plain bash keeps its verdicts.
- Splitter fixtures, one each for: backtick, `$env:X`, a leading `&`, `^`, `%VAR%`.
- Without Git Bash, an active guard denies a command and the message names Git for Windows.

## Skills calling sqlite3 or python3

TS `src/planning.ts:122` `PYTHON_FALLBACK`: when `sqlite3` is missing, pipe the statements to `python3 -m sqlite3 <store>`.

**Facts**

- Windows ships no `sqlite3` CLI. Git for Windows bundling `sqlite3` is unverified (no evidence found).
- `python3` on Windows may be the Microsoft Store App Execution Alias stub, which returns an error when Python is not installed. The `py` launcher (`py -3`) exists for python.org installs, not the Store build. https://learn.microsoft.com/en-us/windows/python/faqs
- The `python -m sqlite3` CLI was added in Python 3.12. https://docs.python.org/3.12/library/sqlite3.html , https://docs.python.org/3/whatsnew/3.12.html
- Plan finding 45: TS planning-guard recognises only `sqlite3` and `python[0-9.]*` with POSIX `.plans/` paths.

**Decision**

Skills keep `sqlite3` first and `python3 -m sqlite3` second. On Windows the text adds a third fallback, `py -3 -m sqlite3 <store>`, and says to write the store path with forward slashes.

The Windows text also renders at project scope. A project-scope skill applied on Windows therefore differs from one applied on Linux or macOS, and a repo that commits it sees the text change with the OS of whoever applied last. This is an accepted difference, listed in `testdata/differences/content-windows.yaml`.

A second project-scope difference: the planning-guard and brief-guard hook matchers read `Bash|PowerShell` on Windows only (`content.WindowsShellTools`), so a project-scope `.claude/settings.json` applied on Windows differs from one applied on Linux or macOS in the same way. It is listed in the same file.

planning-guard on Windows accepts `sqlite3` and `sqlite3.exe`, `python`, `python3` and `python3.x` (with `.exe`), and `py -3[.x]`, as Bash tool input (Git Bash; see the shell splitter topic). It treats `.plans\` and drive-letter paths under the repo's `.plans` as inside (RIG-63). The same commands sent through the PowerShell tool are denied, not accepted.

`agi doctor` on Windows checks that one of these runs `SELECT 1`. It reports the Store stub as missing Python. The `sqlite` line tries `sqlite3`, `python3 -m sqlite3`, `python -m sqlite3` and `py -3 -m sqlite3` in that order, each with `:memory:` and `SELECT 1;`, and stops at the first that prints a `1` (RIG-107).

**Windows test (RIG-63)**

- Each of the three commands, sent as Bash tool input, writing a store under `.plans\` is allowed. One writing outside is denied.
- The same command as PowerShell tool input with no Git Bash is denied with the Git for Windows message.
- Doctor output with none installed.
- Check whether Git for Windows ships `sqlite3`.

## TUI terminals

**Facts**

- Bubble Tea (v1.3) opens the TUI only when stdin and stdout are both consoles. On Windows it sets them to raw mode and turns on virtual terminal input and processing with GetConsoleMode and SetConsoleMode. Windows Terminal and conhost (PowerShell, Command Prompt) both work.
- Git Bash's default window is mintty, a pty over pipes, not a console. `x/term.IsTerminal` is false there.
- Mintty's stdin and stdout are named pipes named like `\\.\pipe\msys-…-pty0-from-master` (`cygwin-…` under Cygwin). go-isatty's `IsCygwinTerminal` recognizes them.
- A plain pipe or redirect (`agi | cat`) is neither a console nor one of those pty pipes.
- Git for Windows ships winpty, which gives a console program a hidden console under mintty.

**Decision**

Bare `agi` on Windows whose stdin and stdout are both mintty pty pipes (not a console) prints a message naming what to run instead: Windows Terminal (whose Git Bash profile works), PowerShell or Command Prompt, or `winpty agi`. It exits 2 without the help text. A plain pipe or redirect keeps the help path, as do Linux and macOS: help, then "no terminal for the TUI", exit 2. Git Bash inside Windows Terminal has a console and opens the TUI. Accessible mode (`ACCESSIBLE`, `TERM=dumb`) and `NO_COLOR` read the same variables as on Unix.

Detection is `tuiapp.Terminal.Mintty` in `internal/tui/app/terminal.go`. The console and pty checks sit behind the `Console` interface, so tests use fakes.

**Windows test (RIG-66)**

- The `windows` job in `.github/workflows/ci.yml` runs `go vet` and `go test` on `internal/tui/app` on `windows-latest` on every pull request.
- A real console session in Windows Terminal or conhost is a manual check.

## Known limits

These Windows gaps are accepted and open. Each is recorded as a skipped test that names its story.

**Brief guard paths in Bash commands (RIG-111)**

The brief guard's Bash check holds a clipboard copy that names a brief to the copy alone, then checks that the brief on disk exists and is complete. On Windows that on-disk check fails open for a brief path written as `C:/...`, `~/...` or `$HOME/...`: in the Windows tests the guard returns no deny for a missing or incomplete brief at those paths. By the code, it reads only a path starting with `/` as absolute and joins anything else to the working folder, and `~/` and `$HOME/` expand to `HOME`, a drive path there; a missing file also denies only on `ENOENT`, which a Windows not-found error is suspected not to match. A deny reason that names a resolved brief path prints it with backslashes. The 28 recorded cases in `internal/hookfixtures/briefguard_gaps.go` and `TestCopyReadsOnlyTheBrief` in `internal/hooks/briefguard/briefguard_test.go` are skipped on Windows for this.

The guard recognises a brief only by a `/`-separated `agent-config/briefs/<ID>.md` path. A Bash command that writes the brief path with backslashes is not treated as naming a brief, and a Write whose `file_path` uses backslashes is not checked; no Windows test records which form Claude Code sends. By the code, the copy-alone rule (one brief, `pbcopy < <brief>` or `cat <brief> | pbcopy`, nothing beside it) reads no file, so it should still deny on `C:/`, `~/` and `$HOME/` paths, but no Windows test covers it. The handoff rung checks involve no paths.

**Take-over and rollback (RIG-113)**

- Take-over compares the TypeScript manifest's entries with agi's by path. Entries recorded with `/` paths (as in the Linux-recorded TypeScript manifests the tests use) do not match native `C:\...` entries, so take-over re-plans every one as a create.
- A rooted path without a drive letter, such as a project entry `/repo`, is not absolute on Windows, so `config.Parse` drops that project.
- Rolling back an upgrade that restores a symlinked directory fails in the Windows test with `mkdir ...\.claude\skills: Cannot create a file when that file already exists`.
- A TypeScript-era install laid out with sh wrappers and POSIX records is not detected as a TypeScript install on Windows, so the TUI's finish banner does not show.

The supported layout is tested: the `takeover-windows` job in `.github/workflows/handoff.yml` installs TypeScript agent-config under Git Bash and takes it over with `install.ps1` (RIG-69), under pwsh and Windows PowerShell 5.1, on every pull request.

**Cosmetic follow-ups**

- RIG-110: the user-scope brief and continue skills name the briefs folder as the absolute `C:\...` path instead of `~/.local/state/agent-config/briefs`, because `briefDirText` abbreviates only a path under the home folder plus `/`.
- RIG-112: the status line takes the folder name by splitting only on `/`, so it shows the whole `C:\...` working directory.

**Stable release**

Installing the stable 0.30.0 release on Windows, from the published Scoop bucket, is tested at the cutover's retire gate (RIG-76). Until then CI tests snapshot builds.

## Sources

- https://code.claude.com/docs/en/settings
- https://code.claude.com/docs/en/hooks
- https://code.claude.com/docs/en/claude-directory
- https://code.claude.com/docs/en/setup
- https://code.claude.com/docs/en/env-vars
- https://code.claude.com/docs/en/tools-reference
- https://nodejs.org/api/os.html#oshomedir
- https://bun.com/reference/node/os/homedir
- https://raw.githubusercontent.com/anomalyco/opencode/dev/packages/util/src/global-roots.ts
- https://github.com/anomalyco/opencode/issues/8235
- https://opencode.ai/docs/config/
- https://github.com/anomalyco/opencode/pull/47468
- https://opencode.ai/docs/cli/
- https://raw.githubusercontent.com/openai/codex/main/codex-rs/utils/home-dir/src/lib.rs
- https://developers.openai.com/codex/app/windows.md
- https://raw.githubusercontent.com/badlogic/pi-mono/main/packages/coding-agent/src/config.ts
- https://pi.dev/docs/latest/configuration
- https://github.com/anthropics/claude-code/issues/21878
- https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-createsymboliclinkw
- https://go.googlesource.com/go/+/refs/heads/master/src/os/file_windows.go
- https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/mklink
- https://golang.org/issue/56336
- https://learn.microsoft.com/en-us/windows/python/faqs
- https://docs.python.org/3/whatsnew/3.12.html
- https://docs.python.org/3.12/library/sqlite3.html

## Open checks

| Check | Story | What decides it |
| --- | --- | --- |
| `OPENCODE_CONFIG_DIR` is additive | RIG-61 | Compare `opencode debug paths` with the variable set |
| Explicit `"shell": "bash"` without Git Bash | RIG-62 | Hook matrix run with Git Bash absent |
| Claude Code version that added `args` | RIG-62 | Exec-form hook run at 2.1.295 and at an older version |
| Each runtime writes under `USERPROFILE`, not `HOME` | RIG-61 | Windows runner with `HOME` set to a different dir |
| Codex `CODEX_HOME` semantics and `%USERPROFILE%\.codex` default | RIG-61 | A Codex run on Windows |
| Splitter fixtures (backtick, `$env:X`, leading `&`, `^`, `%VAR%`) | RIG-62 | Fixture per syntax in the Windows test |
| `ops.go` rollback on junctions and directory links | RIG-61 | Run the rollback on both |
| Claude's text when a hook fails to start | RIG-37 | Record the message in the matrix run |
| A hook resolves `agi.exe` on PATH after `make install` (the install itself is covered by `TestInstallWindowsExe`) | RIG-62 | Hook resolves `agi` after `make install` |
| Symlink error without privilege is 1314 | RIG-61 | Assert the error code on a non-admin runner without Developer Mode |
| Junction needs no symlink privilege | RIG-61 | Restore a dir link on that runner |
| Quoting or forward slashes fix issue 21878 | RIG-62 | Not needed by exec form; run the path-with-space test |
| Git for Windows ships `sqlite3` | RIG-63 | List the tools on a `windows-latest` runner |
| Store commands as Bash tool input are allowed under `.plans\`; PowerShell tool input with no Git Bash is denied with the Git for Windows message | RIG-63 | Send the three store commands both ways in the Windows test |
| TUI renders and navigates in Windows Terminal and conhost; mintty prints what to run instead (unverified until the first ci.yml windows job run passes) | RIG-66 | ci.yml windows job on windows-latest; manual console run |
