# Changelog

Notable changes to the Go `agi` CLI. Release notes for each tag are generated
from the git history by GoReleaser; this file records milestones.

## Unreleased

### Windows (RIG-7)

`agi` runs on native Windows. [docs/windows.md](docs/windows.md) records each
decision and its limits.

- Install with `install.ps1` (Windows PowerShell 5.1 and PowerShell 7+, native
  architecture, user `PATH`, safe reinstall over a running `agi.exe`) or, from
  the first stable release on, with Scoop from `elvisgastelum/scoop-bucket`.
  `install.ps1` takes over a TypeScript install made under Git Bash with
  `agi finish-upgrade --yes`. `make install` from Git Bash builds from a clone. `install.ps1` and Scoop
  install no `agent-config` or `model-ladder` aliases; run `agi uninstall`
  before `scoop uninstall agent-config`.
- The Windows zips ship `agi-hook-shim.exe`, which `install.ps1` and Scoop
  install as the hook launcher `<data dir>\bin\agi.exe` beside `agi.target`.
  Hooks run it in exec form. The status line runs it with forward slashes,
  unquoted when the path is a plain word; otherwise it is single-quoted, which
  only Git Bash runs.
- Paths map to `%USERPROFILE%`, backups handle drive letters and UNC paths, and
  link restores fall back to junctions. `agi self-update` swaps a running
  `agi.exe`.
- planning-guard denies the PowerShell tool and commands that run another shell
  while planning is active; brief-guard does not read the PowerShell tool. The
  skills add `py -3 -m sqlite3` as a store fallback. `agi doctor` adds the
  `git bash` and `sqlite` lines.
- Under mintty, bare `agi` says what to run instead of opening the TUI.
- Known limits, accepted and open: brief-guard's brief-on-disk check fails open
  on `C:/`, `~/` and `$HOME/` brief paths in Bash commands (RIG-111);
  take-over and rollback have gaps on Windows paths (RIG-113); the brief skills
  show the absolute briefs path (RIG-110) and the status line the full `C:\...` path (RIG-112). See
  docs/windows.md, "Known limits".

## v0.30.0-beta.1 (2026-12-10)

### Linux + macOS parity milestone (RIG-73)

Linux and macOS reach parity with the TypeScript 0.26.x CLI. Team sync, Windows
and the extra channels (AUR, Scoop, `install.ps1`) may start.

- Parity is proven when these checks pass on GitHub-hosted `ubuntu-latest` and
  `macos-latest`: every golden replay (each item x scope x runtime, seeded and
  combination), the CLI content checks, the TUI teatest flows, the ported hook,
  delegate, macfix and selfupdate tests, the start-up re-apply tests, the
  hand-off workflow and the rollback rehearsal.
- These checks cover the parity criteria and are intended to become required
  on `main`. They are not required yet: `main` has no branch protection, so
  they are advisory for now. (GitHub check names; `go-test`, `takeover` and
  `rehearsal` are matrix jobs, one check per OS.)
  - `test` (`ci.yml`, homelab Linux runner)
  - `go-test (ubuntu-latest)`, `go-test (macos-latest)` (`parity.yml`, the
    whole Go suite)
  - `takeover (ubuntu-latest)`, `takeover (macos-latest)` (`handoff.yml`)
  - `rehearsal (ubuntu-latest)`, `rehearsal (macos-latest)` (`cutover.yml`,
    merge and rollback rehearsal)
- The milestone's pre-release, `v0.30.0-beta.1`, was published on 2026-12-10 on
  agent-config-binary only (nothing on agent-config), tagged on `ac279ab`
  (release run 48656502417). `install.sh --pre --require-signature` installs it
  on `ubuntu-latest` and `macos-latest` (install run 48661186341).
