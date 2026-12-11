# Intentional differences from TypeScript 0.26

The Go `agi` follows the TypeScript 0.26.x CLI with strict parity. This page lists where it deliberately does not. The summary comes first; the full list follows.

## Summary

### Hooks are agi subcommands

Hooks run as `agi hook <name>` in exec form (`command` plus `args`, no shell). There are no `.mjs` files and no `node`. See [windows.md](windows.md#hook-shell-entry-form-and-the-fixed-shim).

### Status line

The status line is `agi statusline`. Go writes no `statusline.sh` and needs no `jq`.

### The fixed hook shim

User-scope hooks call a fixed shim under `<data dir>/bin`. On Linux and macOS it is a POSIX sh script that finds `agi`, so switching install channels needs no re-apply. On Windows it is the `agi.exe` launcher from the release zip, which runs the `agi.exe` named in `agi.target`.

### Fail-closed project hooks

Project-scope hooks call `agi` from `PATH`, and guard events carry `onFailure: "block"`. Without `agi` the hook cannot start and blocks the tool call. `agi doctor` has a `project hooks` check for it (RIG-84); TypeScript had none.

### Install channels

`install.sh`, `install.ps1`, Homebrew, AUR and Scoop install a release binary. `make install` builds from a clone. TypeScript installed from a git clone with its own installer. See [install.md](install.md).

### Self-update

`agi self-update` updates the binary from the receipt that the installer wrote. It refuses package-managed installs and names the package manager's command. See [install.md](install.md#receipt).

### JSON shapes

`--json` output follows the documents in [json/](json/). Where they differ from TypeScript, they say so.

### finish-upgrade

`agi finish-upgrade` takes over a TypeScript install without losing uninstall information. See [handoff.md](handoff.md#finishing-the-upgrade) and [upgrading.md](upgrading.md).

## Listed differences

Below is every entry of `testdata/differences/*.yaml` and `testdata/differences/windows/*.yaml`. A test keeps it in sync with those files. Regenerate it with:

```sh
go test ./internal/golden -run TestIntentionalDifferencesDoc -update
```

<!-- BEGIN GENERATED: testdata/differences -->

### brief.yaml

- Go installs no guard script; the guard is the `agi hook brief-guard` subcommand. (decision: docs/windows.md hook entry form (RIG-37): hook entries run agi in exec form)
  - `brief-*-claude/0[12]-*/*/.claude/hooks/agent-config/brief-guard.mjs`
- The guard script's folder is not created because Go installs no guard script. (decision: docs/windows.md hook entry form (RIG-37): hook entries run agi in exec form)
  - `brief-*-claude/0[12]-*/*/.claude/hooks/agent-config`
  - `brief-*-claude/0[12]-*/*/.claude/hooks`
- The PreToolUse entry under the same matcher is exec form, {"type":"command","command":<shim path at user scope, agi at project scope>,"args":["hook","brief-guard"],"onFailure":"block"}, instead of `node ".../brief-guard.mjs"`. (decision: docs/windows.md hook entry form (RIG-37): hook entries run agi in exec form)
  - `brief-*-claude/0[12]-*/*/.claude/settings.json`
- The user-scope hook entry runs the fixed shim, which agi writes under the data dir. (decision: docs/windows.md hook entry form (RIG-37): fixed user-scope shim)
  - `brief-user-claude/0[12]-*/HOME/.local/share/**`
- The manifest records the exec-form hook entry and the shim instead of the guard script. (decision: docs/windows.md hook entry form (RIG-37): hook entries run agi in exec form)
  - `brief-*-claude/0[12]-*/manifest.json`
- At user scope apply, reapply, status, status --json and uninstall output list the hook shim's line or record in place of the brief-guard hook script. At project scope no shim line appears: the brief-guard hook script line or record is simply gone, and apply prints "Applied 2 change(s)" instead of 3. In status --json the hook record runs agi (project scope) or the shim (user scope) with args ["hook", "brief-guard"] instead of node on brief-guard.mjs. (decision: docs/windows.md hook entry form (RIG-37): hook entries run agi in exec form)
  - `brief-*-claude/0[12348]-*/stdout`

### cli.yaml

- Go prints its own build version (internal/version.Version, 0.30.0-replay in the replay) in the help banner and in --version, where TS printed 0.26.0. (decision: parity)
  - `help/0[1-46-9]-*/stdout`
- Go prints its own build version (internal/version.Version, 0.30.0-replay in the replay) in the help banner, where TS printed 0.26.0. (decision: parity)
  - `help/1[0-8]-*/stdout`
- The help banner printed before the no-TTY error carries Go's build version (0.30.0-replay in the replay) where TS printed 0.26.0. (decision: parity)
  - `bad-flags/06-no-args-no-tty/stderr`

### commit.yaml

- Go writes no commit-guard.mjs, so the "commit-guard hook script" line, op or record is gone from apply, reapply, status, status --json and uninstall output, and project-scope apply prints "Applied 7 change(s)" instead of 8; at user scope the fixed hook shim's line or record takes its place. In status --json the hook record runs agi (project scope) or the shim (user scope) with args ["hook", "commit-guard"] instead of node on commit-guard.mjs, and catalog --json counts "files": 7 instead of 8 for the commit entry. Doctor prints no hook script line; its node and project hooks lines are listed in doctor.yaml. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `commit-*-claude/0[^56]-*/stdout`

### content-windows.yaml

- The store fallback sentence ends with the Windows text (content.PythonFallbackWindows, RIG-63): Git for Windows is required, `py -3 -m sqlite3 <store>` is the third fallback and the store path takes forward slashes. (decision: docs/windows.md (RIG-60): Skills calling sqlite3 or python3)
  - `planning-*/*/**/skills/planning/SKILL.md`
  - `planning-*/*/**/commands/planning.md`
  - `planning-*/*/**/prompts/planning.md`
  - `brief-*/*/**/skills/brief/SKILL.md`
  - `brief-*/*/**/commands/brief.md`
  - `brief-*/*/**/prompts/brief.md`
  - `continue-*/*/**/skills/continue/SKILL.md`
  - `continue-*/*/**/commands/continue.md`
  - `continue-*/*/**/prompts/continue.md`
  - `combo-figma-on-off/*/**/skills/planning/SKILL.md`
  - `combo-figma-on-off/*/**/skills/brief/SKILL.md`
  - `combo-figma-on-off/*/**/skills/continue/SKILL.md`
  - `combo-t3-composed-user-claude/*/**/skills/planning/SKILL.md`
  - `combo-t3-composed-user-claude/*/**/skills/brief/SKILL.md`
  - `combo-t3-composed-user-claude/*/**/skills/continue/SKILL.md`
  - `combo-t3-first-project-codex/*/**/skills/planning/SKILL.md`
  - `combo-t3-first-project-codex/*/**/skills/brief/SKILL.md`
  - `combo-t3-first-project-codex/*/**/skills/continue/SKILL.md`
  - `combo-shared-files-*/*/**/skills/planning/SKILL.md`
  - `combo-shared-files-*/*/**/commands/planning.md`
  - `combo-shared-files-*/*/**/prompts/planning.md`
  - `handoff-*-full/*/**/skills/planning/SKILL.md`
  - `handoff-*-full/*/**/commands/planning.md`
  - `handoff-*-full/*/**/prompts/planning.md`
  - `handoff-*-full/*/**/skills/brief/SKILL.md`
  - `handoff-*-full/*/**/commands/brief.md`
  - `handoff-*-full/*/**/prompts/brief.md`
  - `handoff-*-full/*/**/skills/continue/SKILL.md`
  - `handoff-*-full/*/**/commands/continue.md`
  - `handoff-*-full/*/**/prompts/continue.md`
- The file record's sha is the Windows text's (the skill text that renders the Windows store fallback, RIG-63). (decision: docs/windows.md (RIG-60): Skills calling sqlite3 or python3)
  - `planning-*/*/manifest.json`
  - `planning-*/*/HOME/.local/state/agent-config/manifest.json`
  - `brief-*/*/manifest.json`
  - `brief-*/*/HOME/.local/state/agent-config/manifest.json`
  - `continue-*/*/manifest.json`
  - `continue-*/*/HOME/.local/state/agent-config/manifest.json`
  - `combo-figma-on-off/*/manifest.json`
  - `combo-figma-on-off/*/HOME/.local/state/agent-config/manifest.json`
  - `combo-t3-composed-user-claude/*/manifest.json`
  - `combo-t3-composed-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `combo-t3-first-project-codex/*/manifest.json`
  - `combo-t3-first-project-codex/*/HOME/.local/state/agent-config/manifest.json`
  - `combo-shared-files-*/*/manifest.json`
  - `combo-shared-files-*/*/HOME/.local/state/agent-config/manifest.json`
  - `handoff-*-full/*/manifest.json`
  - `handoff-*-full/*/HOME/.local/state/agent-config/manifest.json`
- The planning-guard and brief-guard hook matchers list PowerShell after Bash on Windows (content.WindowsShellTools, RIG-63), so the entry's matcher and its label "PreToolUse hook (<matcher>) ..." differ. (decision: docs/windows.md (RIG-60): The shell splitter and PowerShell / cmd syntax)
  - `planning-*-claude/*/**/.claude/settings.json`
  - `planning-*-claude/*/stdout`
  - `brief-*-claude/*/**/.claude/settings.json`
  - `brief-*-claude/*/stdout`
  - `combo-figma-on-off/*/**/.claude/settings.json`
  - `combo-figma-on-off/*/stdout`
  - `combo-t3-composed-user-claude/*/**/.claude/settings.json`
  - `combo-t3-composed-user-claude/*/stdout`
  - `combo-shared-files-*/*/**/.claude/settings.json`
  - `combo-shared-files-*/*/stdout`
  - `handoff-*-full/*/**/.claude/settings.json`
  - `handoff-*-full/*/stdout`

### doctor.yaml

- Missing first line `ok node <NODE_VERSION>` (agi needs no Node runtime) and extra last line `warn project hooks <PROJECT>/.claude/settings.json runs agi hooks but agi is not on PATH, ...` (agi's project hooks check; the sandbox has no agi on PATH); every other line equals the golden. (decision: parity: RIG-36 open point on the TS node line; user decision 2026-12-04 (RIG-37): exec-form hook entries, checked by agi doctor)
  - `brief-project-claude/05-doctor/stdout`
  - `commit-project-claude/05-doctor/stdout`
  - `planning-project-claude/05-doctor/stdout`
- Missing first check {name: node} (agi needs no Node runtime) and extra last check {name: project hooks, ok: false} (agi's project hooks check; the sandbox has no agi on PATH); every other check equals the golden. (decision: parity: RIG-36 open point on the TS node line; user decision 2026-12-04 (RIG-37): exec-form hook entries, checked by agi doctor)
  - `brief-project-claude/06-doctor-json/stdout`
  - `commit-project-claude/06-doctor-json/stdout`
  - `planning-project-claude/06-doctor-json/stdout`
- Missing first line `ok node <NODE_VERSION>`: agi needs no Node runtime; every other line equals the golden. (decision: parity: RIG-36 open point on the TS node line, Go prints nothing in its place)
  - `content-[ei]*/*-doctor/stdout`
  - `brief-user-*/05-doctor/stdout`
  - `brief-project-[cop][oip]*/05-doctor/stdout`
  - `commit-user-*/05-doctor/stdout`
  - `commit-project-[cop][oip]*/05-doctor/stdout`
  - `continue-*/05-doctor/stdout`
  - `kaneo-*/05-doctor/stdout`
  - `model-ladder-*/05-doctor/stdout`
  - `planning-user-*/05-doctor/stdout`
  - `planning-project-[cop][oip]*/05-doctor/stdout`
  - `t3-code-integration-*/05-doctor/stdout`
  - `figma-source-of-truth-*/05-doctor/stdout`
  - `statusline-*/05-doctor/stdout`
  - `bypass-permissions-*/05-doctor/stdout`
  - `fix-claude-code-permissions-*/05-doctor/stdout`
- Missing first check {name: node}: agi needs no Node runtime; every other check equals the golden. (decision: parity: RIG-36 open point on the TS node line, Go prints nothing in its place)
  - `content-[ei]*/*-doctor-json/stdout`
  - `brief-user-*/06-doctor-json/stdout`
  - `brief-project-[cop][oip]*/06-doctor-json/stdout`
  - `commit-user-*/06-doctor-json/stdout`
  - `commit-project-[cop][oip]*/06-doctor-json/stdout`
  - `continue-*/06-doctor-json/stdout`
  - `kaneo-*/06-doctor-json/stdout`
  - `model-ladder-*/06-doctor-json/stdout`
  - `planning-user-*/06-doctor-json/stdout`
  - `planning-project-[cop][oip]*/06-doctor-json/stdout`
  - `t3-code-integration-*/06-doctor-json/stdout`
  - `figma-source-of-truth-*/06-doctor-json/stdout`
  - `statusline-*/06-doctor-json/stdout`
  - `bypass-permissions-*/06-doctor-json/stdout`
  - `fix-claude-code-permissions-*/06-doctor-json/stdout`

### hook-command-swap.yaml

- Go adds the new hook entry before removing the old one in one write and carries hookCreated, createdFile and createdDirs, so the entry keeps its compact layout; TypeScript removes the old hook then adds it fresh in a second write. (decision: user decision 2026-12-03 (RIG-21): follow the ticket wording for hook command swaps)
  - `hook-command-swap-file-created-by-agi/2/tree/.claude/settings.json`
  - `hook-command-swap-file-created-by-agi-different-matcher/2/tree/.claude/settings.json`
  - `hook-command-swap-file-created-by-agi-with-set/2/manifest`
  - `hook-command-swap-file-created-by-agi-with-set/2/tree/.claude/settings.json`
  - `hook-command-swap-file-created-by-agi-with-set/3/tree/.claude/settings.json`
  - `hook-command-swap-file-created-by-agi-user-added-key-then-dropped/3/manifest`
  - `hook-command-swap-file-created-by-agi-user-added-key-then-dropped/3/tree/.claude/settings.json`
  - `hook-command-swap-file-created-by-agi-user-added-key-then-dropped/4/manifest`
  - `hook-command-swap-file-created-by-agi-user-added-key-then-dropped/5/tree/.claude/settings.json`
  - `hook-command-swap-old-created-*/2/tree/.claude/settings.json`
  - `hook-command-swap-new-joins-user-group*/2/manifest`
  - `hook-command-swap-reformatted-by-user/3/manifest`
  - `hook-command-swap-reformatted-by-user-sole-group/3/tree/.claude/settings.json`
  - `hook-command-swap-*-sole-entry/2/tree/.claude/settings.json`
  - `hook-command-swap-other-hook-kept/2/tree/.claude/settings.json`
  - `hook-command-swap-legacy-migration/2/tree/.claude/settings.json`
  - `hook-command-swap-ops-first-order/2/manifest`
  - `hook-command-swap-ops-first-order/3/tree/.claude/settings.json`

### hooks-windows.yaml

- Missing on Windows: agi writes no shim there; the user-scope shim is the launcher agi.exe shipped in the release zip (RIG-105), which runs the agi.exe named in agi.target beside it. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `commit-user-claude/*/HOME/.local/share/**`
  - `brief-user-claude/*/HOME/.local/share/**`
  - `planning-user-claude/*/HOME/.local/share/**`
  - `model-ladder-user-claude/*/HOME/.local/share/**`
  - `model-ladder-user-claude-custom/*/HOME/.local/share/**`
  - `model-ladder-user-claude-existing/*/HOME/.local/share/**`
  - `model-ladder-user-all/*/HOME/.local/share/**`
  - `combo-figma-on-off/*/HOME/.local/share/**`
  - `combo-shared-files-user/*/HOME/.local/share/**`
  - `combo-t3-composed-user-claude/*/HOME/.local/share/**`
  - `content-installed/*/HOME/.local/share/**`
  - `handoff-project-full/*/HOME/.local/share/**`
  - `handoff-user-full/*/HOME/.local/share/**`
  - `seeded-broken-links/*/HOME/.local/share/**`
  - `seeded-existing-backups/*/HOME/.local/share/**`
  - `seeded-jsonc-claude-settings/*/HOME/.local/share/**`
  - `seeded-symlinked-dotfiles/*/HOME/.local/share/**`
  - `seeded-user-edited/*/HOME/.local/share/**`
  - `uninstall-edited-exit-3/*/HOME/.local/share/**`
  - `uninstall-runtime-exit-3/*/HOME/.local/share/**`
  - `statusline-user-claude/*/HOME/.local/share/**`
- User-scope hook and statusLine commands name the shim as <USERPROFILE>\.local\share\agent-config\bin\agi.exe (Windows path, .exe launcher) instead of the sh shim path. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `commit-user-claude/*/HOME/.claude/settings.json`
  - `brief-user-claude/*/HOME/.claude/settings.json`
  - `planning-user-claude/*/HOME/.claude/settings.json`
  - `model-ladder-user-claude/*/HOME/.claude/settings.json`
  - `model-ladder-user-claude-custom/*/HOME/.claude/settings.json`
  - `model-ladder-user-claude-existing/*/HOME/.claude/settings.json`
  - `model-ladder-user-all/*/HOME/.claude/settings.json`
  - `combo-figma-on-off/*/HOME/.claude/settings.json`
  - `combo-shared-files-user/*/HOME/.claude/settings.json`
  - `combo-t3-composed-user-claude/*/HOME/.claude/settings.json`
  - `content-installed/*/HOME/.claude/settings.json`
  - `handoff-project-full/*/HOME/.claude/settings.json`
  - `handoff-user-full/*/HOME/.claude/settings.json`
  - `seeded-broken-links/*/HOME/.claude/settings.json`
  - `seeded-existing-backups/*/HOME/.claude/settings.json`
  - `seeded-jsonc-claude-settings/*/HOME/.claude/settings.json`
  - `seeded-symlinked-dotfiles/*/HOME/.claude/settings.json`
  - `seeded-user-edited/*/HOME/.claude/settings.json`
  - `uninstall-edited-exit-3/*/HOME/.claude/settings.json`
  - `uninstall-runtime-exit-3/*/HOME/.claude/settings.json`
- The json-hook records carry the agi.exe launcher path as command and the manifest lists no shim file record (agi does not write the launcher). (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `commit-user-claude/*/manifest.json`
  - `brief-user-claude/*/manifest.json`
  - `planning-user-claude/*/manifest.json`
  - `model-ladder-user-claude/*/manifest.json`
  - `model-ladder-user-claude-custom/*/manifest.json`
  - `model-ladder-user-claude-existing/*/manifest.json`
  - `model-ladder-user-all/*/manifest.json`
  - `combo-figma-on-off/*/manifest.json`
  - `combo-shared-files-user/*/manifest.json`
  - `combo-t3-composed-user-claude/*/manifest.json`
  - `content-installed/*/manifest.json`
  - `handoff-project-full/*/manifest.json`
  - `handoff-user-full/*/manifest.json`
  - `seeded-broken-links/*/manifest.json`
  - `seeded-existing-backups/*/manifest.json`
  - `seeded-jsonc-claude-settings/*/manifest.json`
  - `seeded-symlinked-dotfiles/*/manifest.json`
  - `seeded-user-edited/*/manifest.json`
  - `uninstall-edited-exit-3/*/manifest.json`
  - `uninstall-runtime-exit-3/*/manifest.json`
  - `statusline-user-claude/*/manifest.json`
- statusLine.command names the shim as <USERPROFILE>/.local/share/agent-config/bin/agi.exe with forward slashes and no quotes when the path is a plain word (runs in Git Bash and PowerShell), else single-quoted for Git Bash, instead of the double-quoted sh shim path. The hook commands name the agi.exe launcher as on the other user-scope scenarios. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim; statusLine quoting RIG-106 (hookcmd.StatusLineCommand))
  - `statusline-user-claude/*/HOME/.claude/settings.json`

### hooks.yaml

- The json-hook records carry the shim path as command and args ["hook", <name>] instead of the node command, and the manifest lists the shim file record. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `commit-user-claude/*/manifest.json`
  - `planning-user-claude/*/manifest.json`
  - `model-ladder-user-claude/*/manifest.json`
  - `model-ladder-user-claude-custom/*/manifest.json`
  - `model-ladder-user-claude-existing/*/manifest.json`
  - `model-ladder-user-all/*/manifest.json`
- Hook entries call the fixed shim in exec form with args ["hook", <name>] and onFailure block on guard events, instead of `node "<HOME>/.claude/hooks/agent-config/<name>.mjs"`. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `commit-user-claude/*/HOME/.claude/settings.json`
  - `planning-user-claude/*/HOME/.claude/settings.json`
  - `model-ladder-user-claude/*/HOME/.claude/settings.json`
  - `model-ladder-user-claude-custom/*/HOME/.claude/settings.json`
  - `model-ladder-user-claude-existing/*/HOME/.claude/settings.json`
  - `model-ladder-user-all/*/HOME/.claude/settings.json`
- Extra: Go writes the fixed hook shim (an executable sh script) under the data dir; TypeScript had none. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `commit-user-claude/*/HOME/.local/share/**`
  - `planning-user-claude/*/HOME/.local/share/**`
  - `model-ladder-user-claude/*/HOME/.local/share/**`
  - `model-ladder-user-claude-custom/*/HOME/.local/share/**`
  - `model-ladder-user-claude-existing/*/HOME/.local/share/**`
  - `model-ladder-user-all/*/HOME/.local/share/**`
  - `combo-figma-on-off/*/HOME/.local/share/**`
  - `combo-shared-files-user/*/HOME/.local/share/**`
  - `combo-t3-composed-user-claude/*/HOME/.local/share/**`
  - `content-installed/*/HOME/.local/share/**`
  - `handoff-project-full/*/HOME/.local/share/**`
  - `handoff-user-full/*/HOME/.local/share/**`
  - `seeded-broken-links/*/HOME/.local/share/**`
  - `seeded-existing-backups/*/HOME/.local/share/**`
  - `seeded-jsonc-claude-settings/*/HOME/.local/share/**`
  - `seeded-symlinked-dotfiles/*/HOME/.local/share/**`
  - `seeded-user-edited/*/HOME/.local/share/**`
  - `uninstall-edited-exit-3/*/HOME/.local/share/**`
  - `uninstall-runtime-exit-3/*/HOME/.local/share/**`
- Missing: guards run inside agi, so Go writes no .mjs hook files. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `commit-user-claude/*/HOME/.claude/hooks/**`
  - `planning-user-claude/*/HOME/.claude/hooks/**`
  - `model-ladder-user-claude/*/HOME/.claude/hooks/**`
  - `model-ladder-user-claude-custom/*/HOME/.claude/hooks/**`
  - `model-ladder-user-claude-existing/*/HOME/.claude/hooks/**`
  - `model-ladder-user-all/*/HOME/.claude/hooks/**`
  - `commit-project-claude/*/PROJECT/.claude/hooks/**`
  - `planning-project-claude/*/PROJECT/.claude/hooks/**`
  - `combo-figma-on-off/*/HOME/.claude/hooks/**`
  - `combo-shared-files-project/*/PROJECT/.claude/hooks/**`
  - `combo-shared-files-user/*/HOME/.claude/hooks/**`
  - `combo-t3-composed-user-claude/*/HOME/.claude/hooks/**`
  - `content-installed/*/HOME/.claude/hooks/**`
  - `handoff-project-full/*/HOME/.claude/hooks/**`
  - `handoff-project-full/*/PROJECT/.claude/hooks/**`
  - `handoff-user-full/*/HOME/.claude/hooks/**`
  - `seeded-broken-links/*/HOME/.claude/hooks/**`
  - `seeded-existing-backups/*/HOME/.claude/hooks/**`
  - `seeded-jsonc-claude-settings/*/HOME/.claude/hooks/**`
  - `seeded-jsonc-project-claude-settings/*/PROJECT/.claude/hooks/**`
  - `seeded-symlinked-dotfiles/*/HOME/.claude/hooks/**`
  - `seeded-user-edited/*/HOME/.claude/hooks/**`
  - `uninstall-edited-exit-3/*/HOME/.claude/hooks/**`
  - `uninstall-runtime-exit-3/*/HOME/.claude/hooks/**`
- The json-hook records use command "agi" with args ["hook", <name>] instead of the node command. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `commit-project-claude/*/manifest.json`
  - `planning-project-claude/*/manifest.json`
- Hook entries use command "agi" in exec form; a missing agi fails to start, which onFailure block turns into a block, so the hook fails closed. TypeScript ran node $CLAUDE_PROJECT_DIR/... and its install-line block is replaced: the install command and link live in agi doctor and the README, not the hook output. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `commit-project-claude/*/PROJECT/.claude/settings.json`
  - `planning-project-claude/*/PROJECT/.claude/settings.json`
- The refused plan printed on stderr has the hook shim line in place of the "read-guard hook script" line (Go writes no .mjs). (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `bad-flags/01-install-no-yes/stderr`
- Hook entries call agi in exec form (user scope: the fixed shim; project scope: agi on PATH) with args ["hook", <name>] and onFailure block on guard events, instead of `node "<...>/.claude/hooks/agent-config/<name>.mjs"`. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `combo-figma-on-off/*/HOME/.claude/settings.json`
  - `combo-shared-files-project/*/PROJECT/.claude/settings.json`
  - `combo-shared-files-user/*/HOME/.claude/settings.json`
  - `combo-t3-composed-user-claude/*/HOME/.claude/settings.json`
  - `content-installed/*/HOME/.claude/settings.json`
  - `handoff-project-full/*/HOME/.claude/settings.json`
  - `handoff-project-full/*/PROJECT/.claude/settings.json`
  - `handoff-user-full/*/HOME/.claude/settings.json`
  - `seeded-broken-links/*/HOME/.claude/settings.json`
  - `seeded-existing-backups/*/HOME/.claude/settings.json`
  - `seeded-jsonc-claude-settings/*/HOME/.claude/settings.json`
  - `seeded-jsonc-project-claude-settings/*/PROJECT/.claude/settings.json`
  - `seeded-symlinked-dotfiles/*/HOME/dotfiles/claude/settings.json`
  - `seeded-user-edited/*/HOME/.claude/settings.json`
  - `uninstall-edited-exit-3/*/HOME/.claude/settings.json`
  - `uninstall-runtime-exit-3/*/HOME/.claude/settings.json`
- The manifest file differs as listed for manifest.json (shim record and exec-form json-hook records); this is its tree entry. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `combo-figma-on-off/*/HOME/.local/state/agent-config/manifest.json`
  - `combo-shared-files-project/*/HOME/.local/state/agent-config/manifest.json`
  - `combo-shared-files-user/*/HOME/.local/state/agent-config/manifest.json`
  - `combo-t3-composed-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `content-installed/*/HOME/.local/state/agent-config/manifest.json`
  - `handoff-project-full/*/HOME/.local/state/agent-config/manifest.json`
  - `handoff-user-full/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-broken-links/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-existing-backups/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-jsonc-claude-settings/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-jsonc-project-claude-settings/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-symlinked-dotfiles/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-user-edited/*/HOME/.local/state/agent-config/manifest.json`
  - `uninstall-edited-exit-3/*/HOME/.local/state/agent-config/manifest.json`
  - `uninstall-runtime-exit-3/*/HOME/.local/state/agent-config/manifest.json`
  - `brief-project-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `brief-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `commit-project-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `commit-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `planning-project-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `planning-user-claude/*/HOME/.local/state/agent-config/manifest.json`
- The json-hook records carry the shim path or agi as command and args ["hook", <name>] instead of the node command, and the manifest lists the shim file record. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `combo-figma-on-off/*/manifest.json`
  - `combo-shared-files-project/*/manifest.json`
  - `combo-shared-files-user/*/manifest.json`
  - `combo-t3-composed-user-claude/*/manifest.json`
  - `content-installed/*/manifest.json`
  - `handoff-project-full/*/manifest.json`
  - `handoff-user-full/*/manifest.json`
  - `seeded-broken-links/*/manifest.json`
  - `seeded-existing-backups/*/manifest.json`
  - `seeded-jsonc-claude-settings/*/manifest.json`
  - `seeded-jsonc-project-claude-settings/*/manifest.json`
  - `seeded-symlinked-dotfiles/*/manifest.json`
  - `seeded-user-edited/*/manifest.json`
  - `uninstall-edited-exit-3/*/manifest.json`
  - `uninstall-runtime-exit-3/*/manifest.json`
- Install and uninstall print no "<name>-guard hook script" / "status line script" lines (Go writes no .mjs or statusline.sh), print the hook shim line in their place at user scope, and their change counts drop accordingly. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `combo-figma-on-off/02-install-brief/stdout`
  - `combo-figma-on-off/03-install-planning/stdout`
  - `combo-figma-on-off/04-install-figma-defaults/stdout`
  - `combo-figma-on-off/05-install-figma-all-off/stdout`
  - `combo-figma-on-off/06-install-figma-frontend-required/stdout`
  - `combo-figma-on-off/07-reapply-figma-frontend-required/stdout`
  - `combo-figma-on-off/10-uninstall-brief/stdout`
  - `combo-figma-on-off/11-uninstall-planning/stdout`
  - `combo-shared-files-project/02-install-commit/stdout`
  - `combo-shared-files-project/03-install-planning/stdout`
  - `combo-shared-files-project/04-install-t3-code-integration/stdout`
  - `combo-shared-files-project/05-reapply-commit/stdout`
  - `combo-shared-files-project/06-uninstall-commit/stdout`
  - `combo-shared-files-project/09-uninstall-planning/stdout`
  - `combo-shared-files-user/01-install-model-ladder/stdout`
  - `combo-shared-files-user/03-install-commit/stdout`
  - `combo-shared-files-user/04-install-planning/stdout`
  - `combo-shared-files-user/05-install-t3-code-integration/stdout`
  - `combo-shared-files-user/08-uninstall-commit/stdout`
  - `combo-shared-files-user/10-uninstall-planning/stdout`
  - `combo-shared-files-user/12-uninstall-model-ladder/stdout`
  - `combo-t3-composed-user-claude/02-install-brief/stdout`
  - `combo-t3-composed-user-claude/03-install-planning/stdout`
  - `combo-t3-composed-user-claude/05-install-t3-code-integration/stdout`
  - `combo-t3-composed-user-claude/06-reapply-t3-code-integration/stdout`
  - `combo-t3-composed-user-claude/11-uninstall-brief/stdout`
  - `combo-t3-composed-user-claude/12-uninstall-planning/stdout`
  - `content-installed/01-install-model-ladder/stdout`
  - `handoff-project-full/01-install-model-ladder/stdout`
  - `handoff-project-full/03-install-commit/stdout`
  - `handoff-project-full/05-install-brief/stdout`
  - `handoff-project-full/06-install-planning/stdout`
  - `handoff-project-full/07-install-t3-code-integration/stdout`
  - `handoff-project-full/08-install-figma-source-of-truth/stdout`
  - `handoff-project-full/09-reapply-commit/stdout`
  - `handoff-user-full/01-install-model-ladder/stdout`
  - `handoff-user-full/03-install-commit/stdout`
  - `handoff-user-full/05-install-brief/stdout`
  - `handoff-user-full/06-install-planning/stdout`
  - `handoff-user-full/07-install-t3-code-integration/stdout`
  - `handoff-user-full/08-install-figma-source-of-truth/stdout`
  - `handoff-user-full/09-install-statusline/stdout`
  - `handoff-user-full/12-reapply-model-ladder/stdout`
  - `seeded-broken-links/01-install-commit/stdout`
  - `seeded-broken-links/03-uninstall-commit/stdout`
  - `seeded-existing-backups/01-install-commit/stdout`
  - `seeded-existing-backups/02-reapply-commit/stdout`
  - `seeded-existing-backups/03-uninstall-commit/stdout`
  - `seeded-existing-backups/04-install-commit-again/stdout`
  - `seeded-existing-backups/05-uninstall-commit-again/stdout`
  - `seeded-jsonc-claude-settings/01-install-model-ladder/stdout`
  - `seeded-jsonc-claude-settings/02-install-commit/stdout`
  - `seeded-jsonc-claude-settings/03-reapply-commit/stdout`
  - `seeded-jsonc-claude-settings/05-uninstall-commit/stdout`
  - `seeded-jsonc-claude-settings/06-uninstall-model-ladder/stdout`
  - `seeded-jsonc-project-claude-settings/01-install-commit/stdout`
  - `seeded-jsonc-project-claude-settings/02-reapply-commit/stdout`
  - `seeded-jsonc-project-claude-settings/03-uninstall-commit/stdout`
  - `seeded-symlinked-dotfiles/01-install-model-ladder/stdout`
  - `seeded-symlinked-dotfiles/02-install-commit/stdout`
  - `seeded-symlinked-dotfiles/03-reapply-commit/stdout`
  - `seeded-symlinked-dotfiles/04-uninstall-commit/stdout`
  - `seeded-symlinked-dotfiles/05-uninstall-model-ladder/stdout`
  - `seeded-user-edited/01-install-commit/stdout`
  - `seeded-user-edited/05-reinstall-commit/stdout`
  - `seeded-user-edited/07-uninstall-commit/stdout`
  - `uninstall-edited-exit-3/01-install/stdout`
  - `uninstall-edited-exit-3/03-uninstall/stdout`
  - `uninstall-runtime-exit-3/01-install/stdout`
- "files" counts one file less: Go writes no <name>-guard hook script (or statusline.sh) for this entry; the hook shim record belongs to no catalog entry. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `brief-project-claude/07-catalog-json/stdout`
  - `brief-user-claude/07-catalog-json/stdout`
  - `content-installed/04-catalog-json/stdout`
  - `handoff-project-full/11-catalog-json/stdout`
  - `handoff-user-full/14-catalog-json/stdout`
  - `model-ladder-user-all/07-catalog-json/stdout`
  - `model-ladder-user-claude/07-catalog-json/stdout`
  - `model-ladder-user-claude-custom/07-catalog-json/stdout`
  - `model-ladder-user-claude-existing/07-catalog-json/stdout`
  - `planning-project-claude/07-catalog-json/stdout`
  - `planning-user-claude/07-catalog-json/stdout`
  - `statusline-user-claude/07-catalog-json/stdout`
- The records list the hook shim file and exec-form json-hook records (command: the shim or agi, args ["hook", <name>]) in place of the <name>-guard hook script (or status line script) record and the node command. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `combo-shared-files-user/09-status-json/stdout`
  - `combo-t3-composed-user-claude/07-status-json/stdout`
  - `content-installed/06-status-json/stdout`
  - `handoff-project-full/10-status-json/stdout`
  - `handoff-user-full/13-status-json/stdout`
  - `model-ladder-user-all/04-status-json/stdout`
  - `model-ladder-user-claude/04-status-json/stdout`
  - `model-ladder-user-claude-custom/04-status-json/stdout`
  - `model-ladder-user-claude-existing/04-status-json/stdout`
  - `seeded-broken-links/02-status-json/stdout`
  - `seeded-jsonc-claude-settings/04-status-json/stdout`
  - `seeded-user-edited/04-status-json/stdout`
- Status lists the hook shim line in place of the <name>-guard hook script line (Go writes no .mjs). (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `content-installed/05-status/stdout`
  - `model-ladder-user-all/03-status/stdout`
  - `model-ladder-user-claude/03-status/stdout`
  - `model-ladder-user-claude-custom/03-status/stdout`
  - `model-ladder-user-claude-existing/03-status/stdout`
  - `seeded-user-edited/03-status/stdout`

### ladder.yaml

- The manifest file differs as listed for manifest.json (shim record and exec-form json-hook records); this is its tree entry. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `model-ladder-user-all/*/HOME/.local/state/agent-config/manifest.json`
  - `model-ladder-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `model-ladder-user-claude-custom/*/HOME/.local/state/agent-config/manifest.json`
  - `model-ladder-user-claude-existing/*/HOME/.local/state/agent-config/manifest.json`
- Install and uninstall print no "<name>-guard hook script" / "status line script" lines (Go writes no .mjs or statusline.sh), print the hook shim line in their place at user scope, and their change counts drop accordingly. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `model-ladder-user-all/01-apply/stdout`
  - `model-ladder-user-all/02-reapply/stdout`
  - `model-ladder-user-all/08-uninstall/stdout`
  - `model-ladder-user-claude/01-apply/stdout`
  - `model-ladder-user-claude/02-reapply/stdout`
  - `model-ladder-user-claude/08-uninstall/stdout`
  - `model-ladder-user-claude-custom/01-apply/stdout`
  - `model-ladder-user-claude-custom/02-reapply/stdout`
  - `model-ladder-user-claude-custom/08-uninstall/stdout`
  - `model-ladder-user-claude-existing/01-apply/stdout`
  - `model-ladder-user-claude-existing/02-reapply/stdout`
  - `model-ladder-user-claude-existing/08-uninstall/stdout`

### planning.yaml

- No "planning-guard hook script" line, op or record for planning-guard.mjs in apply, reapply, status and status --json (Go writes no hook script), so project-scope apply prints "Applied 6 change(s)" instead of 7; at user scope the fixed hook shim's line or record appears instead. In status --json the hook record runs agi (project scope) or the shim (user scope) with args ["hook", "planning-guard"] instead of node on planning-guard.mjs. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `planning-*-claude/0[1-4]-*/stdout`
- No "removed planning-guard hook script" line for planning-guard.mjs (Go writes no hook script); at user scope the removed hook shim is reported instead. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `planning-*-claude/08-uninstall/stdout`

### statusline.yaml

- statusLine.command is `"<shim>" statusline` (the fixed shim at <data dir>/bin/agi) instead of `bash "<HOME>/.claude/statusline.sh"`. (decision: plan decision statusline: agi statusline subcommand, no jq (RIG-34))
  - `statusline-user-claude/*/HOME/.claude/settings.json`
- Missing: the status line is rendered by agi statusline, so Go writes no statusline.sh script. (decision: plan decision statusline: agi statusline subcommand, no jq (RIG-34))
  - `statusline-user-claude/*/HOME/.claude/statusline.sh`
- Extra: Go writes the fixed agi shim (an executable sh script) under the data dir for the statusLine command; TypeScript had none. (decision: plan decision statusline: agi statusline subcommand, no jq (RIG-34))
  - `statusline-user-claude/*/HOME/.local/share/**`
- The manifest lists the shim file record (item agi-hook-shim, createdDirs under <HOME>/.local) instead of the statusline.sh file record, and the statusLine json-set record carries the shim command and createdDirs ["<HOME>/.claude"] instead of []: with no script file there, the json-set record owns ~/.claude, so uninstall of that record may remove ~/.claude once it is empty. (decision: plan decision statusline: agi statusline subcommand, no jq (RIG-34))
  - `statusline-user-claude/*/manifest.json`
- Apply, reapply, status and status --json list the hook shim op or record (label hook shim, <data dir>/bin/agi) instead of the status line script at ~/.claude/statusline.sh. In status --json the statusLine json-set record carries the shim command and createdDirs ["<HOME>/.claude"] instead of [], as in the manifest, so uninstall of that record may remove ~/.claude once it is empty. (decision: plan decision statusline: agi statusline subcommand, no jq (RIG-34))
  - `statusline-user-claude/0[1-4]-*/stdout`
- Uninstall removes the hook shim instead of ~/.claude/statusline.sh. (decision: plan decision statusline: agi statusline subcommand, no jq (RIG-34))
  - `statusline-user-claude/08-uninstall/stdout`
- The manifest file differs as listed for manifest.json (shim record and exec-form json-hook records); this is its tree entry. (decision: user decision 2026-12-04 (RIG-37): follow docs/windows.md, exec-form hook entries)
  - `statusline-user-claude/*/HOME/.local/state/agent-config/manifest.json`
- Missing: Go writes no statusline.sh; the status line runs `agi statusline` through the fixed shim. (decision: plan decision statusline (RIG-34))
  - `handoff-user-full/1[12]-*/HOME/.claude/statusline.sh`

### windows/content-sha-windows.yaml

- The sha of the brief skill, command or prompt is the Windows text's (content.PythonFallbackWindows, RIG-63). (decision: docs/windows.md (RIG-60): Skills calling sqlite3 or python3)
  - `brief-*/*-status-json/stdout`
- The sha of the continue skill, command or prompt is the Windows text's (content.PythonFallbackWindows, RIG-63). (decision: docs/windows.md (RIG-60): Skills calling sqlite3 or python3)
  - `continue-*/*-status-json/stdout`
- The sha of the planning skill, command or prompt is the Windows text's (content.PythonFallbackWindows, RIG-63). (decision: docs/windows.md (RIG-60): Skills calling sqlite3 or python3)
  - `planning-*/*-status-json/stdout`
  - `combo-shared-files-user/*-status-json/stdout`
- The sha of the brief, continue and planning skills is the Windows text's (content.PythonFallbackWindows, RIG-63). (decision: docs/windows.md (RIG-60): Skills calling sqlite3 or python3)
  - `combo-t3-first-project-codex/*-status-json/stdout`
  - `combo-t3-composed-user-claude/*-status-json/stdout`
  - `handoff-*-full/*-status-json/stdout`

### windows/doctor-windows.yaml

- Two Windows-only lines between `gentle-ai` and `managed files`: `git bash` (found, <GIT_BASH_PATH>, or the Git for Windows warning) and `sqlite` (`<SQLITE_RUNNER>` runs SELECT 1, or the Python/sqlite3 warning). (decision: docs/windows.md (RIG-60): The shell splitter and PowerShell / cmd syntax; Skills calling sqlite3 or python3 (RIG-107))
  - `*/*-doctor/stdout`
- Two Windows-only check records between `gentle-ai` and `managed files`: `git bash` and `sqlite`, as in the text doctor. (decision: docs/windows.md (RIG-60): The shell splitter and PowerShell / cmd syntax; Skills calling sqlite3 or python3 (RIG-107))
  - `*/*-doctor-json/stdout`

### windows/paths-windows.yaml

- Backups mirror the original's absolute path as <stamp>\<volume>\<rest> (C\Users\...\home\...), which normalises to <STAMP>/<HOME>/...; Linux and macOS append the absolute path to the stamp (<STAMP><HOME>/...). (decision: docs/windows.md (RIG-60): Backup paths for drive letters)
  - `*/*/HOME/.local/state/agent-config/backups/**`
- The seeded symlinks read back with backslash targets (..\nowhere): Go's os.Symlink writes Windows separators. (decision: docs/windows.md (RIG-60): Symlink privileges and the restore fallback)
  - `seeded-broken-links/*/HOME/.claude/**`
- The seeded symlinks read back with backslash targets (..\dotfiles\claude\skills, <HOME>\dotfiles\claude\CLAUDE.md): Go's os.Symlink writes Windows separators. (decision: docs/windows.md (RIG-60): Symlink privileges and the restore fallback)
  - `seeded-symlinked-dotfiles/*/HOME/.claude/*`
- The settings.json written through the ~/.claude/settings.json symlink: its user-scope hook commands name the agi.exe launcher, as in hooks-windows.yaml. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `seeded-symlinked-dotfiles/*/HOME/dotfiles/claude/settings.json`

### windows/shim-windows.yaml

- The plan printed before the --yes error has no hook-shim line: agi writes no shim on Windows. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `bad-flags/*/stderr`
- The manifest has no hook-shim file record: agi writes no shim on Windows. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `commit-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `content-installed/*/HOME/.local/state/agent-config/manifest.json`
  - `model-ladder-user-all/*/HOME/.local/state/agent-config/manifest.json`
  - `model-ladder-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `model-ladder-user-claude-custom/*/HOME/.local/state/agent-config/manifest.json`
  - `model-ladder-user-claude-existing/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-broken-links/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-existing-backups/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-jsonc-claude-settings/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-symlinked-dotfiles/*/HOME/.local/state/agent-config/manifest.json`
  - `seeded-user-edited/*/HOME/.local/state/agent-config/manifest.json`
  - `statusline-user-claude/*/HOME/.local/state/agent-config/manifest.json`
  - `uninstall-edited-exit-3/*/HOME/.local/state/agent-config/manifest.json`
  - `uninstall-runtime-exit-3/*/HOME/.local/state/agent-config/manifest.json`
- The hook-shim plan or status line (or its --json record) is absent, `Applied N change(s)` counts one change fewer, and the `status --json` hook records name the `agi.exe` launcher as their `command`: agi writes no shim on Windows. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `commit-user-claude/*/stdout`
  - `content-installed/*/stdout`
  - `model-ladder-user-all/*/stdout`
  - `model-ladder-user-claude/*/stdout`
  - `model-ladder-user-claude-custom/*/stdout`
  - `model-ladder-user-claude-existing/*/stdout`
  - `seeded-broken-links/*/stdout`
  - `seeded-jsonc-claude-settings/*/stdout`
  - `seeded-user-edited/*/stdout`
  - `statusline-user-claude/*/stdout`
  - `brief-user-claude/*/stdout`
  - `combo-shared-files-user/*/stdout`
  - `combo-t3-composed-user-claude/*/stdout`
  - `handoff-project-full/*/stdout`
  - `planning-user-claude/*/stdout`
- The hook-shim plan or status line (or its --json record) is absent, and `Applied N change(s)` counts one change fewer: agi writes no shim on Windows. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `seeded-existing-backups/*/stdout`
  - `seeded-symlinked-dotfiles/*/stdout`
  - `uninstall-edited-exit-3/*/stdout`
  - `uninstall-runtime-exit-3/*/stdout`
  - `combo-figma-on-off/*/stdout`
- The hook-shim plan or status line (or its --json record) is absent, `Applied N change(s)` counts one change fewer, and the `status --json` hook and statusLine records name the `agi.exe` launcher as their `command`: agi writes no shim on Windows. (decision: docs/windows.md (RIG-60): Hook shell, entry form and the fixed shim)
  - `handoff-user-full/*/stdout`

<!-- END GENERATED: testdata/differences -->
