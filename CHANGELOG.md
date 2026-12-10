# Changelog

Notable changes to the Go `agi` CLI. Release notes for each tag are generated
from the git history by GoReleaser; this file records milestones.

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
