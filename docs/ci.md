# CI

CI runs on a self-hosted GitHub Actions runner in the homelab. Releases run on
a second, dedicated self-hosted runner that no other workflow may use
([The runners](#the-runners)). The repository is public, so GitHub-hosted
runners (`ubuntu-latest`, `macos-latest`) are free and the install, snapshot
and package workflows may use them.

## What runs

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs on every pull
request, every push to `main`, and by hand (`gh workflow run ci.yml`):

- `go vet ./...` and `go test ./...`, the merge gate (what `make test` runs).
  The hook timing test (`TestHookMedianRunTime`, a 30ms median bound) runs in
  a step of its own: beside the other test packages the runner's cores are
  contended and its median drifts past the bound.
- A `make install` / `make uninstall` round trip into a temporary `PREFIX`,
  which also runs `agi --version` and `agent-config --version`.

Every job uses `runs-on: [self-hosted, Linux, X64, homelab-lxc]`.
[`tools/release/config_test.go`](../tools/release/config_test.go)
(`TestCIWorkflowSelfHosted`) fails when a `ci.yml` job runs anywhere else.

Pull requests also run the snapshot build (`snapshot.yml`) and the Linux install
test (`install.yml`, job `snapshot-linux`) on the same runner. `snapshot.yml`,
`install.yml`, `packages.yml` and `parity.yml` trigger on `pull_request` and
`workflow_dispatch`, and nothing else. Jobs in those workflows run on the
homelab runner or on the GitHub-hosted labels `ubuntu-latest` or `macos-latest`.
The exceptions are the `ci.yml` job `windows`, the `install.yml` job
`snapshot-windows`, the `packages.yml` job `scoop` and the `handoff.yml` job
`takeover-windows`, which run on `windows-latest`; no other job may
(`TestCIWorkflowWindowsJob`).
`release.yml` runs only when dispatched by
hand, and only on the dedicated release runner, `runs-on: [homelab-release]`
(`TestReleaseWorkflowSelfHosted`); no job in any other workflow may name that
label (`TestReleaseRunnerReserved`), so no pull request job can run on the
runner that holds the release signing identity
([Release](release.md#the-release-workflows)).

Several GitHub-hosted jobs run in every pull request, in addition to the homelab
jobs above:

- `parity.yml`, job `go-test`, on `ubuntu-latest` and `macos-latest`, the full Go
  suite (`go vet ./...` and `go test ./...`, the golden replays, content checks,
  TUI flows and the hook, delegate, macfix, selfupdate and start-up re-apply
  tests) for the Linux + macOS parity milestone. It skips the hook timing test,
  which `ci.yml` measures on the homelab runner.
- `cutover.yml`, job `rehearsal`, the cutover merge rehearsal, on `ubuntu-latest`
  and `macos-latest`.
- `ci.yml`, job `windows`, on GitHub-hosted `windows-latest`, with `bash` as the
  shell. It runs on pull requests only, never on a push to main
  (`TestCIWorkflowWindowsJob` pins the label, the `if` and the steps;
  `TestCIWorkflowSelfHosted` pins that it is the only job off the homelab
  runner). It runs:
  - `go vet ./...`;
  - `go test ./...` (RIG-109) except the hook timing test `TestHookMedianRunTime`
    (Linux runs it in a step of its own; it does not run on Windows), including
    the golden replay of `testdata/golden/windows` (`internal/golden`). A test that
    compares against Linux-recorded goldens normalizes path separators and file
    modes on Windows, or skips there with the remaining Windows gap as its reason;
  - the self-update swap test `TestWindowsSwapRunningExe` 20 times (RIG-65);
  - `TestStoreCommands`, which runs the skills' `sqlite3`, `python -m sqlite3` and
    `py -3 -m sqlite3` store commands against the plan schema (RIG-63);
  - the doctor Windows checks tests `TestDoctorWindows*` in `internal/app`
    (git bash and the sqlite runner, RIG-107);
  - `TestInstallWindowsExe`, which runs `make install` with `OS=Windows_NT` and
    checks that `agi.exe` and the `.exe` aliases install (RIG-62).

  It then uploads the `golden-windows` artifact (kept 14 days): what `agi`
  produced on Windows, in the golden layout, for re-reviewing the Windows goldens
  in `testdata/golden/windows`.
- `install.yml`, job `snapshot-macos`, installs the pull request snapshot served
  by the local release server through `install.sh --pre` and the stable channel,
  the same checks `snapshot-linux` runs on Linux.
- `install.yml`, job `snapshot-windows`, on `windows-latest` with `pwsh` as the
  default shell. It builds the snapshot and the stable rebuild, builds the release
  server, lints `install.ps1` and `tests/install-windows/` with PSScriptAnalyzer
  1.25.0, and runs `tests/install-windows/unit.ps1` and `e2e.ps1` under `pwsh` and
  under Windows PowerShell 5.1 (RIG-67). `e2e.ps1` starts the release servers
  itself and installs through both channels.
- `handoff.yml`, job `takeover-windows`, on `windows-latest` with `pwsh` as the
  shell. It builds the snapshot and the release server, then runs
  `tests/install-windows/handoff.ps1`: TypeScript agent-config is installed with
  its `install.sh` under Git Bash into a temporary profile, and `install.ps1`
  takes it over (a failed `finish-upgrade` changes nothing, then the take-over,
  a reinstall and `-Uninstall`), once under `pwsh` and once under Windows
  PowerShell 5.1. It runs on pull requests and by hand.
- `packages.yml`, job `homebrew`, the Homebrew cask install test. It builds an
  unsigned snapshot, serves it from the local release server, points the rendered
  cask at it, runs `brew install --cask` from a throwaway tap, then checks that
  `agi --version` works and that no `com.apple.quarantine` attribute is left on
  the installed `agi` binary.
- `packages.yml`, job `aur`, on `ubuntu-latest` (x86_64, Docker preinstalled), the
  AUR install test. It builds an unsigned snapshot, then runs
  `go test ./tests/packages/aur/ -v -count=1 -aur-container`, which serves the
  snapshot from the local release server, builds the rendered PKGBUILD with
  `makepkg` as a non-root user in an `archlinux:base-devel` container, installs it
  with `pacman -U`, and checks that `agi --version` prints the snapshot version
  and that `agent-config --version`, `model-ladder --version` and
  `pacman -Qi agent-config-bin` work. A plain `go test ./...` skips this test.

- `packages.yml`, job `scoop`, on `windows-latest` (pull requests and
  `workflow_dispatch` only), the Scoop install test. It builds an unsigned
  snapshot, installs Scoop with the official installer (`get.scoop.sh`,
  `-RunAsAdmin`), then runs `go test ./tests/packages/scoop/ -v -count=1
  -scoop-install`, which serves `dist/` from the local release server, installs
  the rendered manifest file, runs `agi --version`, checks the launcher and
  `agi.target` (the `current` path), and checks that the launcher exits 2 without
  a target.

No `packages.yml` job needs the homelab runner or a secret. A new push to a
pull request cancels the superseded run.

The `published-pre` job of `install.yml` (the newest published pre-release, on
`ubuntu-latest` and `macos-latest`) stays `workflow_dispatch` only:
`gh workflow run install.yml -f source=published-pre`. The only Windows jobs in
CI are `ci.yml` `windows` (pull requests only), `install.yml` `snapshot-windows`
(pull requests and manual snapshot runs, `install.ps1` lint, unit and install
tests) and `packages.yml` `scoop` (pull requests and by hand, the Scoop install
test). Windows builds from a clone, or installs with Scoop once a stable release is published ([windows.md](windows.md)), and
every OS can install from a git clone with `make install`, which needs Go and git
([Build](build.md#make)).

## The runners

| | PR runner | Release runner |
| --- | --- | --- |
| Runs | `ci.yml`, `snapshot.yml`, `install.yml` job `snapshot-linux` (the macOS jobs run on GitHub-hosted `macos-latest`, the `packages.yml` `aur` job on `ubuntu-latest`, and every Windows job (`ci.yml` `windows`, `install.yml` `snapshot-windows`, `packages.yml` `scoop` and `handoff.yml` `takeover-windows`) on `windows-latest`, not here) | `release.yml` only |
| Runner name | `gh-runner-agent-config` | `gh-runner-agent-config-release` |
| Labels | `self-hosted`, `Linux`, `X64`, `homelab-lxc` | `homelab-release` only (registered with `--no-default-labels`) |
| Host | Unprivileged LXC container `101` on the Proxmox node `pve-3` | Unprivileged LXC container `116` on the Proxmox node `pve-3` (`192.168.1.53`) |
| OS | Debian 13 (`debian-13-standard_13.6-1_amd64`) | Debian 13 (`debian-13-standard_13.6-1_amd64`) |
| Resources | 4 cores, 8 GiB RAM, 2 GiB swap, 40 GiB rootfs on `local-lvm`; `nesting=1,keyctl=1`; starts at boot | 4 cores (`cpuunits 50`), 4 GiB RAM, 1 GiB swap, 20 GiB rootfs on `local-lvm`; `nesting=1`; starts at boot |
| Network | `192.168.1.101/24` on `vmbr0`, gateway and DNS `192.168.1.254` | `192.168.1.116/24`, gateway and DNS `192.168.1.254`; Proxmox firewall on (`firewall=1`) |
| Runner | actions/runner 2.338.2 (linux-x64) in `/home/runner/actions-runner`, user `runner` | actions/runner 2.338.2 (linux-x64) in `/home/runner/actions-runner`, user `runner` |
| Packages | `git`, `make`, `build-essential`, `curl`, `jq`, `gettext-base` and the runner's own dependencies | `git`, `curl`, `tar`, `jq`, `make`, `gettext-base`, `ca-certificates` and the runner's own dependencies |
| sudo | `runner` has passwordless sudo | none: `sudo` is not installed |
| Service | `actions.runner.elvisgastelum-agent-config-binary.gh-runner-agent-config.service` and `actions.runner.elvisgastelum-agent-config.gh-runner-agent-config.service` | `actions.runner.elvisgastelum-agent-config-binary.gh-runner-agent-config-release.service` and `actions.runner.elvisgastelum-agent-config.gh-runner-agent-config-release.service` |

A repository-level self-hosted runner belongs to exactly one repository, so each
runner is registered on both repositories: `agent-config-binary` now, and
`agent-config`, the target for stable releases. The `agent-config` registration
is a second actions/runner copy in `/home/runner/actions-runner-agent-config` in
the same container, with the same name and labels and its own service
(`actions.runner.elvisgastelum-agent-config.gh-runner-agent-config.service` and
`actions.runner.elvisgastelum-agent-config.gh-runner-agent-config-release.service`).
The `agent-config-binary` registrations stay until that repository is retired.

Go is not installed system-wide on either runner: jobs install the version in
`go.mod` with `actions/setup-go`, and its tool cache persists between runs.

Every other tool a job needs is installed by the workflow, pinned, never from
the container. `release.yml` installs Go (`actions/setup-go`), cosign
(`sigstore/cosign-installer`), GoReleaser (`goreleaser/goreleaser-action`) and
`gh` (a pinned `cli/cli` release archive checked against its SHA-256, unpacked
into `$RUNNER_TEMP`); it uses only `git`, `curl`, `tar`, `sha256sum` and
`envsubst` (Debian's `gettext-base`, which `sigstore/cosign-installer` runs) from
the container. `snapshot.yml` and `install.yml` install Go and GoReleaser the same
way.

## Operating them

Run these from the Proxmox node `pve-3` (`pct enter 101` or `pct enter 116`
opens a shell in the container):

```sh
pct exec 101 -- systemctl status 'actions.runner.*'   # PR runner
pct exec 116 -- systemctl status 'actions.runner.*'   # release runner
pct exec 101 -- systemctl restart 'actions.runner.*'
pct exec 116 -- systemctl restart 'actions.runner.*'
```

`gh api repos/elvisgastelum/agent-config-binary/actions/runners` and
`gh api repos/elvisgastelum/agent-config/actions/runners` show whether each
runner is `online` and its labels on each repository.

To rebuild the PR runner, create a Debian LXC with the resources above, install
the packages, then install the latest
[actions/runner](https://github.com/actions/runner/releases) release as the
`runner` user, register it with a short-lived token, and install the service.
For `agent-config`, the owner first unpacks the same release into
`/home/runner/actions-runner-agent-config`, owned by `runner` (its dependencies
are already installed in the container). Set `repo` and `dir` once per
repository, with `repo=agent-config-binary` or `repo=agent-config`, then run:

```sh
repo=agent-config-binary   # or agent-config
dir=actions-runner         # or actions-runner-agent-config for agent-config
cd ~/$dir
token=$(gh api -X POST repos/elvisgastelum/$repo/actions/runners/registration-token -q .token)
./config.sh --unattended --url https://github.com/elvisgastelum/$repo \
  --token "$token" --name gh-runner-agent-config --labels homelab-lxc --work _work --replace
sudo ./svc.sh install runner && sudo ./svc.sh start
```

To rebuild the release runner, create a Debian LXC with the resources above and
install the packages, but not `sudo`. As root (from `pve-3`), unpack the latest
actions/runner release into `/home/runner/actions-runner`, owned by `runner`,
and install its dependencies. For `agent-config`, unpack the same release into
`/home/runner/actions-runner-agent-config` as well, owned by `runner` (its
dependencies are already installed in the container):

```sh
pct exec 116 -- bash -c 'cd /home/runner/actions-runner && ./bin/installdependencies.sh'
```

Get a short-lived registration token on an admin machine with `gh`, then
register the runner as `runner` with only the release label. Set `repo` and
`dir` once per repository (`repo=agent-config-binary` or `repo=agent-config`,
and `dir=actions-runner` or `dir=actions-runner-agent-config` for
`agent-config`), then run the block:

```sh
repo=agent-config-binary   # or agent-config
dir=actions-runner         # or actions-runner-agent-config for agent-config
token=$(gh api -X POST repos/elvisgastelum/$repo/actions/runners/registration-token -q .token)
# on pve-3, with repo, dir and token set to the same values:
pct exec 116 -- su - runner -c "cd ~/$dir && ./config.sh --unattended \
  --url https://github.com/elvisgastelum/$repo --token $token \
  --name gh-runner-agent-config-release \
  --labels homelab-release --no-default-labels --work _work --replace"
```

`runner` has no sudo, so install and start the service as root, from the same
`dir`:

```sh
pct exec 116 -- bash -c "cd /home/runner/$dir && ./svc.sh install runner && ./svc.sh start"
```

## Public repository risk

The repository is public, so a fork's pull request runs `ci.yml`,
`snapshot.yml` and `install.yml` (job `snapshot-linux`) on the PR runner, whose tool cache persists
and whose `runner` user has passwordless sudo. Releases no longer share that
runner: `release.yml` runs only on the release runner, which no pull request
workflow targets, so state a pull request job leaves behind cannot reach a
release run. The release signing identity depends on the workflow file and the
ref it runs from, not on the runner ([Verify](verify.md)).

A fork's pull request can still edit a workflow's `runs-on` to target
`homelab-release`, and `TestReleaseRunnerReserved` only fails after the job
has run. The remaining control is Settings > Actions > General > "Approval for
running fork pull request workflows from contributors" set to "Require approval
for all external contributors" (already set): read a fork's changes before
approving its run, and never approve a fork run whose diff touches
`.github/workflows`. `agent-config` is public too, so the same setting, "Require
approval for all external contributors", must also be set on it.
