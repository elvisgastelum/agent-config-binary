# Changelog

Notable changes to the Go `agi` CLI. Release notes for each tag are generated
from the git history by GoReleaser; this file records milestones.

## Unreleased: v0.30.0-beta.1

### Linux + macOS parity milestone (RIG-73)

Linux and macOS reach parity with the TypeScript 0.26.x CLI. Team sync, Windows
and the extra channels (AUR, Scoop, `install.ps1`) may start.

- Parity is proven when these checks pass on GitHub-hosted `ubuntu-latest` and
  `macos-latest`: every golden replay (each item x scope x runtime, seeded and
  combination), the CLI content checks, the TUI teatest flows, the ported hook,
  delegate, macfix and selfupdate tests, the start-up re-apply tests, the
  hand-off workflow and the rollback rehearsal.
- These checks are required on `main` (GitHub check names; `go-test`,
  `takeover` and `rehearsal` are matrix jobs, one check per OS):
  - `test` (`ci.yml`, homelab Linux runner)
  - `go-test (ubuntu-latest)`, `go-test (macos-latest)` (`parity.yml`, the
    whole Go suite)
  - `takeover (ubuntu-latest)`, `takeover (macos-latest)` (`handoff.yml`)
  - `rehearsal (ubuntu-latest)`, `rehearsal (macos-latest)` (`cutover.yml`,
    merge and rollback rehearsal)
- The milestone's pre-release will be tagged `v0.30.0-beta.1` and published on
  agent-config-binary only (nothing on agent-config), installed with
  `install.sh --pre` on Linux and macOS. A follow-up commit dates this heading
  once it is published.
