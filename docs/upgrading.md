# Upgrading from the TypeScript CLI

This page is for a machine that has the TypeScript agent-config 0.26 installed. Run one command per machine, not per repo.

## The one command

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

Windows (PowerShell):

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1)))
```

The script installs `agi`. When it finds a TypeScript 0.26 install, it runs `agi finish-upgrade --yes` itself. That command rewrites the TypeScript manifest and hook records in the Go format, swaps the node hooks and the status line for `agi` entries, removes the `.mjs` hooks and `statusline.sh`, re-applies every scope, then removes the TypeScript checkout and wrappers. A failure puts every file back and the TypeScript install keeps working. See [handoff.md](handoff.md#finishing-the-upgrade) for the steps, and [install.md](install.md#taking-over-a-typescript-install) for the take-over in `install.sh` and `install.ps1`.

## Layout older than 0.26

`agi` refuses a layout older than 0.26 (pre-rename `model-ladder` folders, `MODEL_LADDER_*` variables) and exits 1 before it touches the disk. See [handoff.md](handoff.md#layout-older-than-026). Update TypeScript to v0.26.0 first, then run the Go installer:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/v0.26.0/install.sh | AGENT_CONFIG_REF=v0.26.0 bash
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

These are the two lines `agi` prints. A test in `internal/handoff/detect` compares them with what `agi` prints.

## Breaking change

Every machine runs the upgrade once. The TypeScript manifest and hook records are rewritten, so 0.26 cannot read them back. Do not run the TypeScript CLI after the upgrade.

## Teammates

Project-scope hooks that `agi` writes call `agi` in exec form (`{"command":"agi","args":["hook","<name>"]}`, see [windows.md](windows.md#hook-shell-entry-form-and-the-fixed-shim)). Guard events carry `onFailure: "block"`, so on a machine without `agi` on `PATH` the hook fails to start and blocks the tool call (fail closed). `agi doctor` there warns `project hooks`.

Every teammate must upgrade `agi` before re-applying a shared repo. Upgrade first, then run `agi apply` (or re-apply from the TUI).

## Package channels

Homebrew cask, AUR (`agent-config-bin`) and Scoop get stable releases only. To test a pre-release, opt in with `--pre` or `-Pre`:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh -s -- --pre
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1))) -Pre
```

### Package-channel installs with a TypeScript install

A package-channel install does not run `finish-upgrade`. If the machine has a TypeScript install, the post-install message says:

```text
If this machine has a TypeScript agent-config install, finish the upgrade once with:
  <absolute path>/agi finish-upgrade
```

It names the absolute path because TypeScript wrappers earlier on `PATH` can shadow a bare `agi`.

| Channel | Command in the message |
| --- | --- |
| Homebrew cask | `$(brew --prefix)/bin/agi finish-upgrade` (the caveats print it expanded: `/opt/homebrew/bin/agi` on Apple silicon, `/usr/local/bin/agi` on Intel) |
| AUR | `/usr/bin/agi finish-upgrade` |
| Scoop | `<scoop dir>\apps\agent-config\current\agi.exe finish-upgrade` (printed with the real path) |

Or run the `install.sh` one-liner above (`install.ps1` on Windows), which runs `finish-upgrade` itself. Until it is done, `agi doctor` prints `warn typescript install` and exits 1, and the start-up notice points at `agi finish-upgrade`.

## Known limit

Windows take-over gaps (RIG-113): see [windows.md](windows.md#known-limits).

## See also

- [Intentional differences](intentional-differences.md) from TypeScript 0.26.
