# CI

CI runs only on Linux, on a self-hosted GitHub Actions runner in the homelab.
Self-hosted jobs spend no GitHub Actions minutes, which are exhausted on this
account. GitHub-hosted runners (`ubuntu-latest`, `macos-latest`) still spend
minutes, so no workflow job that runs on its own may use them.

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
test (`install.yml`, job `snapshot-linux`) on the same runner. `release.yml`,
`packages.yml` and the GitHub-hosted `install.yml` jobs stay manual-only
([Release](release.md#the-workflow-is-manual-only)).

macOS and Windows have no CI runner. For now, macOS installs through the
Homebrew cask, whose install test (`packages.yml`) is dispatched by hand, and
every OS can install from a git clone with `make install`, which needs Go and
git ([Build](build.md#make)).

## The runner

| | |
| --- | --- |
| Runner name | `gh-runner-agent-config` |
| Labels | `self-hosted`, `Linux`, `X64`, `homelab-lxc` |
| Host | Unprivileged LXC container `101` (`gh-runner-agent-config`) on the Proxmox node `pve-3` |
| OS | Debian 13 (`debian-13-standard_13.6-1_amd64`) |
| Resources | 4 cores, 8 GiB RAM, 2 GiB swap, 40 GiB rootfs on `local-lvm`; `nesting=1,keyctl=1`; starts at boot |
| Network | `192.168.1.101/24` on `vmbr0`, gateway and DNS `192.168.1.254` |
| Runner | actions/runner 2.338.2 (linux-x64) in `/home/runner/actions-runner`, user `runner` |
| Service | `actions.runner.elvisgastelum-agent-config-binary.gh-runner-agent-config.service` |

The container has `git`, `make`, `build-essential`, `curl`, `jq` and the
runner's own dependencies. Go is not installed system-wide: jobs install the
version in `go.mod` with `actions/setup-go`, and its tool cache persists between
runs. The `runner` user has passwordless sudo.

## Operating it

Run these from the Proxmox node (`pct enter 101` opens a shell in the container):

```sh
pct exec 101 -- systemctl status 'actions.runner.*'
pct exec 101 -- systemctl restart 'actions.runner.*'
```

`gh api repos/elvisgastelum/agent-config-binary/actions/runners` shows whether
the runner is `online`.

To rebuild it, create a Debian LXC with the resources above, install the
packages, then install the latest
[actions/runner](https://github.com/actions/runner/releases) release as the
`runner` user, register it with a short-lived token, and install the service:

```sh
token=$(gh api -X POST repos/elvisgastelum/agent-config-binary/actions/runners/registration-token -q .token)
./config.sh --unattended --url https://github.com/elvisgastelum/agent-config-binary \
  --token "$token" --name gh-runner-agent-config --labels homelab-lxc --work _work --replace
sudo ./svc.sh install runner && sudo ./svc.sh start
```

The repository is private, so only its collaborators' pull requests reach the
runner.
