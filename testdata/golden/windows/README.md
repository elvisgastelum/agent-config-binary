# Windows goldens

What the Go CLI produces on native Windows (`windows-latest`) for every scenario of
`testdata/golden/{base,seeded,cli,handoff}`, in the same layout. The TypeScript CLI has no
Windows reference (docs/windows.md), so these goldens are Go's own output, reviewed by hand
(RIG-64).

- On Windows, `TestReplayRealAgi` replays them with no differences list: any change in
  Windows output fails.
- On Linux and macOS, `TestWindowsGoldensJustified` replays the same scenarios and requires every
  place these goldens differ from Go's output there to be listed, with a reason, in
  `testdata/differences/*-windows.yaml` (`goos: [windows]`).
- `TestWindowsGoldensComplete` requires every base scenario and step to be here, with the same
  `scenario.json`, `cmd` and `edits.json`. The sandbox is always seeded from the base group's
  `00-seed`.

## Doctor steps

The `doctor` steps were recorded after RIG-107 (PR #94) merged. On Windows `agi doctor` adds a
`git bash` and a `sqlite` check between `gentle-ai` and `managed files`, in text and `--json`.
The replay sandbox has `PATH=<BIN>` and no `ProgramFiles` or `LocalAppData`, so on every runner
both checks warn with fixed text (the Git for Windows and Python/sqlite3 install hints), and
the goldens hold no machine-specific value. When a check does find Git Bash or a sqlite runner,
the normaliser writes `found, <GIT_BASH_PATH>` and `` `<SQLITE_RUNNER>` runs SELECT 1``
(`docs/golden.md`).

## Review: how Windows differs from Linux and macOS

Every difference below was read by hand against Go's Linux output. Each is listed in
`testdata/differences/*-windows.yaml` or `testdata/differences/windows/` (the last column).
The cross-check sets the first row aside mechanically (`windowsCanonical`). Everything else in
those files has to be listed scenario by scenario.

| Where | Difference | Why | Listed in |
| --- | --- | --- | --- |
| `stdout`, `stderr`, `manifest.json`, `HOME/.local/state/agent-config/manifest.json` | Paths are native: `~\.claude\...`, `<HOME>\...`, and `\\` in JSON | agi joins paths with `\` on Windows | set aside by `windowsCanonical` (`windows/paths-windows.yaml`) |
| `HOME/.local/state/agent-config/backups/**`, "saved to" and "restored from" lines | `<STAMP>/<HOME>/...` instead of `<STAMP><HOME>/...` | backups mirror `C:\x` as `<stamp>\C\x` | `windows/paths-windows.yaml` (text lines set aside by `windowsCanonical`) |
| seeded symlinks (`seeded-broken-links`, `seeded-symlinked-dotfiles`) | targets read back as `..\nowhere` | `os.Symlink` writes Windows separators | `windows/paths-windows.yaml` |
| user scope `HOME/.local/share/**`, the shim manifest record | absent | the shim is the `agi.exe` launcher from the release zip; agi does not write it (RIG-62, RIG-105) | `hooks-windows.yaml` |
| user-scope Claude plan and status output (22 scenarios) | no hook-shim line; `Applied N change(s)` one lower; in `status --json` the hook records (and the statusLine record of `handoff-user-full`) name the `agi.exe` launcher as their `command` (16 scenarios) | same | `windows/shim-windows.yaml` |
| user scope `HOME/.claude/settings.json` (and the `dotfiles` file behind a symlink) | the hook command is the `agi.exe` launcher path | RIG-62 | `hooks-windows.yaml`, `windows/paths-windows.yaml` |
| brief, continue and planning skill, command and prompt texts (both scopes) | the store fallback sentence ends with the Windows commands | RIG-63 | `content-windows.yaml` |
| `status --json` of the brief, continue and planning scenarios | the `sha` of those texts | same | `windows/content-sha-windows.yaml` |
| planning-guard and brief-guard matchers in `settings.json` and plan lines (both scopes) | `PowerShell` is added | RIG-63 | `content-windows.yaml` |
| `*-doctor` and `*-doctor-json` stdout (84 scenarios each) | a `git bash` and a `sqlite` line (or JSON record) between `gentle-ai` and `managed files`; nothing else, and stderr and exit codes match | RIG-107 | `windows/doctor-windows.yaml` |
| file modes | none | Windows reports no exec bit, but the only `0755` file Go writes on Linux is the shim, which Windows does not have | |

The rest of the project-scope tree (`PROJECT/**`) is byte-identical to Linux and macOS: no
`*-windows.yaml` entry covers `PROJECT/` except the two RIG-63 content rows above.

## Recording again

The ci.yml `windows` job uploads a `golden-windows` artifact on every pull request. It holds
what agi produced on that runner, replayed from the base goldens. To refresh these goldens:

1. `gh run download <run> -n golden-windows -D <dir>`.
2. Diff each group against this directory and review every change by hand.
3. Copy the reviewed files here.
4. Make `go test ./internal/golden/` pass on Linux. It names each difference that is not listed
   in a `*-windows.yaml` file, and each entry that has gone stale.

Never copy a recording here without reviewing it.
