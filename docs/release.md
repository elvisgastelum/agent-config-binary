# Release

GoReleaser builds every release from [`.goreleaser.yaml`](../.goreleaser.yaml),
started by [`.github/workflows/release.yml`](../.github/workflows/release.yml).
[`tools/release/config_test.go`](../tools/release/config_test.go) checks the
parts of this contract that other tooling relies on (targets, version ldflag,
archive and checksum names, `prerelease: auto`, `skip_upload: auto`, the
cosign signing and attestation setup, the release workflow's manual trigger and
dedicated runner, and the runners of the CI, snapshot and install workflows), so `go test ./...` fails if they drift.

## Releases today

CI runs on the self-hosted homelab runner, and `release.yml` runs on its own
dedicated release runner. Pre-releases are published on
agent-config-binary (the first, `v0.30.0-alpha.1`, is under
[Release runs](#release-runs)); there is no stable release yet, so no Homebrew
cask, AUR package or Scoop manifest. Without a release, install a clone of a tag, built and
installed with `make`:

```sh
git clone https://github.com/elvisgastelum/agent-config-binary
cd agent-config-binary
git checkout <tag or main>
make install
```

The version comes from the git tag, as GoReleaser's `{{ .Version }}` would give
it: a clean tag such as `v0.30.0-alpha.1` builds as `0.30.0-alpha.1`, and commits
after the tag build as `0.30.0-alpha.1+3.gabc1234`. A clone with no tags builds as
`0.30.0-dev`, so run `git fetch --tags` first. The targets and variables are in
[build.md](build.md#make), and the install is in [install.md](install.md).

`release.yml` runs only when dispatched by hand
([below](#the-release-workflows)). `packages.yml` and the `snapshot-macos` job of
`install.yml` run on every pull request; `published-pre` is started by hand.
Changes to release files are gated locally by
[`tools/release/config_test.go`](../tools/release/config_test.go) and the snapshot
check below.

## The release workflows

There are four release workflows: `release.yml`, `snapshot.yml`, `install.yml`
and `packages.yml`. The repository is public, so GitHub-hosted runners
(`ubuntu-latest`, `macos-latest`) are free, and `install.yml`, `snapshot.yml` and
`packages.yml` jobs may use them, as do the pull request test workflows
`parity.yml`, `handoff.yml` and `cutover.yml`. `release.yml` is manual-only by design, so a
release is always a deliberate dispatch.

| Workflow | Runs on pull requests | Runner |
|---|---|---|
| `ci.yml` | yes, and on every push to `main` | homelab |
| `snapshot.yml` | yes | homelab |
| `install.yml`, job `snapshot-linux` | yes | homelab |
| `install.yml`, job `snapshot-macos` | yes | GitHub-hosted (`macos-latest`) |
| `install.yml`, job `published-pre` | no, by hand only | GitHub-hosted |
| `release.yml` | no, by hand only | homelab release runner (`homelab-release`) |
| `packages.yml`, job `homebrew` | yes | GitHub-hosted (`macos-latest`) |
| `packages.yml`, job `aur` | yes | GitHub-hosted (`ubuntu-latest`) |
| `packages.yml`, job `scoop` | yes | GitHub-hosted (`windows-latest`) |
| `parity.yml`, job `go-test` | yes | GitHub-hosted (`ubuntu-latest`, `macos-latest`) |
| `handoff.yml`, job `takeover` | yes | GitHub-hosted (`ubuntu-latest`, `macos-latest`) |
| `handoff.yml`, job `takeover-windows` | yes | GitHub-hosted (`windows-latest`) |
| `cutover.yml`, job `rehearsal` | yes | GitHub-hosted (`ubuntu-latest`, `macos-latest`) |

`release.yml` is manual-only: it has a single trigger, `workflow_dispatch`, with
no push, pull request, schedule, tag or release triggers. `snapshot.yml`,
`install.yml` and `packages.yml` trigger on `pull_request` and
`workflow_dispatch`, with a 30-minute job timeout, and a new push to a pull
request cancels the run still in progress. On a pull request, `install.yml` runs
`snapshot-linux` on the homelab runner, which runs the `tests/install` harness
and installs the real snapshot with `install.sh --pre` and, from a
stable-versioned rebuild, with plain `install.sh`
([docs/install.md, "Tests"](install.md#tests)), and `snapshot-macos` on
GitHub-hosted `macos-latest`, which installs the snapshot through both channels
the same way. `published-pre`, which installs the newest published pre-release on
`ubuntu-latest` and `macos-latest` with `--require-signature`, stays
`workflow_dispatch` only (`gh workflow run install.yml -f source=published-pre`);
`-f source=snapshot` by hand still runs both snapshot jobs. `packages.yml` has
three jobs. `homebrew` runs on GitHub-hosted `macos-latest`: it builds an unsigned
snapshot, serves it from [`tools/releaseserver`](../tools/releaseserver), points
the rendered Homebrew cask at it, installs it with `brew install --cask` from a
throwaway local tap, then checks that `agi --version` works and that no
`com.apple.quarantine` attribute is left on the installed `agi` binary. `aur`
runs on GitHub-hosted `ubuntu-latest` (x86_64, with Docker preinstalled): it
builds an unsigned snapshot, then runs the opt-in Arch container install test
([AUR](#aur)), which builds and installs the rendered package in an
`archlinux:base-devel` container. `scoop` runs on GitHub-hosted `windows-latest`: it builds an unsigned snapshot,
installs Scoop with the official installer, then runs the opt-in Scoop install
test ([Scoop](#scoop)), which installs the rendered manifest from the local
release server. No job needs the homelab runner or a secret.

[`ci.yml`](../.github/workflows/ci.yml) is Linux CI
on the self-hosted homelab runner. It runs
`go vet ./...` and `go test ./...` (the hook timing test in a step of its own) and a `make install` /
`make uninstall` round trip on every pull request and every push to `main`.
[CI](ci.md) describes the runner. `golden-pin.yml` stays removed, and
[`tools/release/config_test.go`](../tools/release/config_test.go) fails on any
other workflow, on any trigger but `workflow_dispatch` in `release.yml`, on any
trigger but `pull_request` and `workflow_dispatch` in `snapshot.yml`,
`install.yml` and `packages.yml`, on a `packages.yml` `homebrew` job that does
not run on `macos-latest`, on a `packages.yml` `aur` job that does not run on
`ubuntu-latest` or does not run the AUR test with `-aur-container`, on a
`packages.yml` `scoop` job that does not run on `windows-latest`, on a
`handoff.yml` `takeover-windows` job that does not run on `windows-latest` or
does not run `tests/install-windows/handoff.ps1` (with the `ci.yml` `windows`
job and the `install.yml` `snapshot-windows` job, the only `windows-latest`
jobs), on an
`install.yml` `snapshot-macos` job that does not run on `macos-latest` or whose `if` does not allow `pull_request`, on a
`published-pre` job that runs on pull requests, on a `ci.yml` or `snapshot.yml`
job or the `install.yml` `snapshot-linux` job that does not run on the homelab
runner, on a job of `install.yml`, `snapshot.yml` or `packages.yml` that runs on
neither the homelab runner nor the GitHub-hosted labels `ubuntu-latest` and
`macos-latest` (a `matrix.os` made only of those counts), on a `release.yml` job
that does not run on exactly `[homelab-release]`, and on any other workflow that
names `homelab-release`.

Run a release once the tag exists on the remote:

```sh
git tag v0.30.0-alpha.1 && git push origin v0.30.0-alpha.1
gh workflow run release.yml -f tag=v0.30.0-alpha.1
```

The workflow must be run from `main` (it fails from any other ref), and the
repository must be public. agent-config-binary was made public before the first
dispatch ([Release runs](#release-runs)), with the
fork pull request approval setting in [CI](ci.md#public-repository-risk) on: GitHub stores artifact attestations only for public repositories (or
private ones on GitHub Enterprise Cloud), so the "Require a public repository"
gate stays and the workflow refuses to start on a private repository rather
than publish a release it cannot attest. Only tags whose `.goreleaser.yaml` has the `signs:` block (tags
cut after RIG-55 merged) are releasable; the workflow refuses older ones. It
checks that the input is `v<semver>`, checks out that tag, runs `go vet ./...` and
`go test ./...` (the hook timing test on its own, as `ci.yml` does), then
`goreleaser release --clean`, which signs `checksums.txt` with cosign. It then
attests the archives and uploads the attestation bundle with `gh`. It runs on
the dedicated self-hosted release runner (label `homelab-release`,
[CI](ci.md#the-runners)); cosign and the attestation sign with the job's GitHub
OIDC token, which self-hosted runners get too, so the signing identity
(`release.yml@refs/heads/main`) depends on the workflow file and ref, not on
the runner. No other workflow may name that runner's label, so no pull request
job in the repository's workflows runs on the runner that holds the release
signing identity. A fork's pull request could still edit `runs-on` to reach it,
so never approve a fork run whose diff touches `.github/workflows` ([CI](ci.md#public-repository-risk)). See [verify.md](verify.md).

To turn automatic releases back on, swap the `on:` block for a tag push
trigger (the steps are described in the comment at the top of the file):

```yaml
on:
  push:
    tags:
      - "v*"
```

## Snapshot check before merging

`snapshot.yml` builds a snapshot on every PR (see below). To check a change to
the build or release files before pushing it, run the same build locally:

```sh
goreleaser check
goreleaser release --snapshot --clean --skip=sign   # writes ./dist (git-ignored)
```

Without GoReleaser installed, `go run github.com/goreleaser/goreleaser/v2@latest`
works in place of `goreleaser`. Every snapshot is versioned
`0.30.0-0.snapshot+<short commit>`, for example `0.30.0-0.snapshot+63b082f`:
above `0.30.0-0`, so its records never count as TypeScript-era, and below
every real release, so self-update always offers a release over it.

[`.github/workflows/snapshot.yml`](../.github/workflows/snapshot.yml) builds the
same snapshot and smoke-tests it through the local release server. It runs on
every pull request on the self-hosted homelab runner, and by hand with
`gh workflow run snapshot.yml`.

## Local release server

Installer, package and hand-off tests run against the snapshot of the change
itself, not the last published release. The local release server,
[`tools/releaseserver`](../tools/releaseserver), serves the top-level release
assets of a dist directory in the GitHub Releases layout: the archives,
`checksums.txt`, and the sigstore bundles if present. Nothing else in the
directory is served.

It listens on a loopback IP only: `127.0.0.1` on an ephemeral port by default,
and non-loopback addresses are refused. It serves the release under both
`elvisgastelum/agent-config` (every Go release after the cutover) and
`elvisgastelum/agent-config-binary` (the pre-cutover pre-releases). One base
URL stands in for both `https://github.com` and `https://api.github.com`:

| Endpoint | Returns |
| --- | --- |
| `GET /<owner>/<repo>/releases/download/<tag>/<asset>` | Asset bytes |
| `GET /<owner>/<repo>/releases/latest/download/<asset>` | Asset bytes, if the release is not a pre-release |
| `GET /repos/<owner>/<repo>/releases` | JSON list with the one release |
| `GET /repos/<owner>/<repo>/releases/latest` | JSON release; 404 for a pre-release |
| `GET /repos/<owner>/<repo>/releases/tags/<tag>` | JSON release |

Snapshot versions are pre-releases, so `/releases/latest` answers 404, as on
GitHub, unless the server runs with `-stable`. Everything else is a 404.

### CLI

```sh
go run ./tools/releaseserver/cmd/releaseserver -dir dist
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-dir` | `dist` | GoReleaser dist directory to serve |
| `-addr` | `127.0.0.1:0` | Loopback host:port to listen on; port 0 picks a free one |
| `-repo` | both repositories | `owner/name` to serve, repeatable |
| `-tag` | `v<version>` | Release tag; by default read from the archive names |
| `-stable` | off | Publish as a stable release, so `/releases/latest` serves it |
| `-url-file` | none | Also write the bare base URL to this file once listening |

On start it prints `AGI_RELEASE_BASE_URL=http://127.0.0.1:<port>` on stdout,
then serves until SIGINT or SIGTERM. For background use, pass `-url-file` and
wait for the file, as the "Start release server" step in `snapshot.yml` does:

```sh
go run ./tools/releaseserver/cmd/releaseserver -dir dist -url-file "$RUNNER_TEMP/release-url" > "$RUNNER_TEMP/releaseserver.log" 2>&1 &
for _ in $(seq 1 60); do
  [ -s "$RUNNER_TEMP/release-url" ] && break
  sleep 1
done
echo "AGI_RELEASE_BASE_URL=$(cat "$RUNNER_TEMP/release-url")"
```

Install, package and hand-off jobs (RIG-56, the `packages.yml` job for RIG-57,
the hand-off tests) start the server with this same step. A job that starts it
on a pull request runs on the self-hosted homelab runner (`snapshot.yml`, the
`install.yml` `snapshot-linux` job), on GitHub-hosted `macos-latest` (the
`install.yml` `snapshot-macos` job and the `packages.yml` `homebrew` job) or on
GitHub-hosted `ubuntu-latest` (the `packages.yml` `aur` job, whose test starts
the server itself).

### Go API

Tests start the server with `releaseserver.StartT`, which closes it when the
test ends:

```go
srv := releaseserver.StartT(t, releaseserver.Options{Dir: dist})
```

`StartT` returns a `*Server` with `.URL` (the base URL), `.Release` (the tag,
version, pre-release flag and assets) and `.DownloadURL(repo, asset)`. Outside
tests, `releaseserver.Start` returns the same `*Server` and `Close` stops it.
`releaseserver.EnvBaseURL` is the variable name, `AGI_RELEASE_BASE_URL`.

### AGI_RELEASE_BASE_URL is test-only

`install.sh` (RIG-56) and self-update (RIG-51) replace `https://github.com` and
`https://api.github.com` with the value of `AGI_RELEASE_BASE_URL` when it is
set. Production never sets it. Checksum verification stays on with it set.
The install script and its options are in [install.md](install.md).

Snapshot tests run with cosign and `gh` off `PATH`, so they exercise the
checksum-only path, which prints a warning, since snapshots carry no signature.
The signature paths are tested against published pre-releases instead.

## Versions

The tag is `v` plus semver. GoReleaser's `{{ .Version }}` is the tag without
the `v`, and the build injects it with

```text
-X github.com/elvisgastelum/agent-config/internal/version.Version={{ .Version }}
```

so `agi --version` prints bare semver (`0.30.0-alpha.1`, `0.30.0`). Builds use
`CGO_ENABLED=0`, `-trimpath` and `-s -w`. Go releases start at `0.30.0`;
pre-releases are `0.30.0-alpha.N` and `0.30.0-beta.N`. Versions below
`0.30.0-0` are the TypeScript era (0.26.x).

## Release assets

Every release (pre-release or stable) carries exactly these assets, where
`<version>` is the bare semver (no `v`):

| Asset | Contents |
| --- | --- |
| `agent-config_<version>_linux_amd64.tar.gz` | `agi`, `LICENSE`, `README.md` |
| `agent-config_<version>_linux_arm64.tar.gz` | `agi`, `LICENSE`, `README.md` |
| `agent-config_<version>_darwin_amd64.tar.gz` | `agi`, `LICENSE`, `README.md` |
| `agent-config_<version>_darwin_arm64.tar.gz` | `agi`, `LICENSE`, `README.md` |
| `agent-config_<version>_windows_amd64.zip` | `agi.exe`, `agi-hook-shim.exe`, `LICENSE`, `README.md` |
| `agent-config_<version>_windows_arm64.zip` | `agi.exe`, `agi-hook-shim.exe`, `LICENSE`, `README.md` |
| `checksums.txt` | SHA-256 of each archive above |
| `checksums.txt.sigstore.json` | Sigstore bundle: keyless cosign signature of `checksums.txt` |
| `attestation.sigstore.json` | Sigstore bundle: build provenance attestation for every archive |

- OS names are Go's `GOOS` (`linux`, `darwin`, `windows`) and arch names are
  Go's `GOARCH` (`amd64`, `arm64`), unmapped.
- Files sit at the archive root (no wrapping directory). The Windows zips also
  ship `agi-hook-shim.exe`, the hook launcher that install channels copy to the
  hook shim path ([windows.md](windows.md)).
- `checksums.txt` has the fixed name (no version in it) and one line per
  archive in `sha256sum` format: `<64 hex digits><two spaces><asset name>`.
  `sha256sum --check --ignore-missing checksums.txt` verifies a download.
- Download URLs follow the GitHub pattern
  `https://github.com/<owner>/<repo>/releases/download/v<version>/<asset>`.

Signing and attestations are described in [verify.md](verify.md). The local
release server ([RIG-59](#local-release-server)), install.sh (RIG-56) and release verification
(RIG-52) build on these names; a change here is a breaking change for them.

## Where releases and tags land

The release repository is the repository the workflow runs in: the config sets
no `release.github` owner or name, so GoReleaser takes it from the checkout's
git remote. The same file therefore publishes on agent-config-binary now and
on agent-config after the cutover merge. `prerelease: auto` marks a release as
a GitHub pre-release when its tag has a semver pre-release part.

| Tags | Repository | Notes |
| --- | --- | --- |
| `v0.30.0-alpha.N`, `v0.30.0-beta.N` (Go pre-releases before the cutover) | `elvisgastelum/agent-config-binary` only | Never pushed to agent-config, and never moved: they stay there after the repository is archived. |
| `v0.26.x` (TypeScript) | `elvisgastelum/agent-config` | On TS commits; expected and left as is. |
| `v0.30.0` and later (Go stable) | `elvisgastelum/agent-config` main | The first, `v0.30.0`, is tagged on agent-config main right after the cutover merge. |
| Go pre-releases after the cutover | `elvisgastelum/agent-config` main | GitHub pre-releases on the same repository as stable, published by the same `release.yml`. |

Nothing is tagged or published on agent-config before the merge. After a
pre-release, this still lists only `v0.26.x` tags:

```sh
git ls-remote --tags https://github.com/elvisgastelum/agent-config
```

Because the pre-cutover alpha and beta tags stay on agent-config-binary, no Go
tag ever points at a TypeScript commit, and the merge brings no tag
collisions. Stable releases always live on agent-config, so the stable
download and update URL never changes.

### The pre-release channel after the cutover

Decided on 2026-12-11 (RIG-115):

1. After the cutover, Go pre-releases are published as GitHub pre-releases on
   elvisgastelum/agent-config, the repository that also holds stable releases.
   agent-config-binary is archived and takes no new release.
2. The install one-liners point at
   `https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh`
   (and `install.ps1`); the repository is merged into, not renamed.
3. agent-config-binary's existing pre-releases stay downloadable, so an install
   made before the cutover with `--pre` keeps updating.
4. agent-config-binary's tags and releases are not moved.

`install.sh`, `install.ps1` and `agi self-update` (`internal/selfupdate`)
resolve a channel the same way, from two repositories named once near the
top of each (`AGI_REPO` and `LEGACY_PRE_REPO`, `$script:AgiRepo` and
`$script:AgiLegacyPreRepo`, `selfupdate.Repo` and `selfupdate.LegacyPreRepo`):

- A release counts only when its tag is `v` plus well-formed semver at or
  above `0.30.0-0`, so agent-config's TypeScript `v0.26.x` releases never
  count, and it is a pre-release exactly when its version has a semver
  pre-release part (what `prerelease: auto` marks).
- **stable** is the newest stable release on agent-config. It never takes a
  pre-release and never reads agent-config-binary.
- **pre** is the newest release on agent-config, pre-releases included, unless
  the newest release on agent-config-binary is strictly newer; a tie stays on
  agent-config. Before the cutover (and until the first pre-release lands on
  agent-config) this is agent-config-binary's newest pre-release, as before.
- A pinned pre-release version is taken from agent-config when it is listed
  there, else from agent-config-binary.
- The signing identity follows the repository the release came from:
  agent-config's `release.yml` for agent-config, agent-config-binary's for
  agent-config-binary ([verify.md](verify.md)).

The receipt's `repo` only records where the installed binary came from; the
channel decides where updates come from. A receipt written before the cutover
(`"channel": "pre"`, `"repo": "elvisgastelum/agent-config-binary"`) therefore
moves onto agent-config at the first pre-release (or stable release) there
that is newer, and the receipt is rewritten with the new `repo`. Binaries
released before this change list only agent-config-binary for pre-releases:
they move forward when agent-config has a newer stable release, or by
reinstalling with the one-liner and `--pre`. So before agent-config-binary is
archived, the cutover publishes one last pre-release there from a commit that
contains this change: every `--pre` install updates to it and from then on also
lists agent-config. agent-config-binary must stay readable (archived, not
deleted) for as long as such installs exist.

## Release runs

| Tag | Date | Commit | Run | Result |
| --- | --- | --- | --- | --- |
| `v0.30.0-alpha.1` | 2026-12-09 | `b032a32` (main after RIG-100) | [48390276328](https://github.com/elvisgastelum/agent-config-binary/actions/runs/48390276328) | [Pre-release](https://github.com/elvisgastelum/agent-config-binary/releases/tag/v0.30.0-alpha.1) |
| `v0.30.0-beta.1` | 2026-12-10 | `ac279ab` (main after RIG-73) | [48656502417](https://github.com/elvisgastelum/agent-config-binary/actions/runs/48656502417) | [Pre-release](https://github.com/elvisgastelum/agent-config-binary/releases/tag/v0.30.0-beta.1) |
| `v0.30.0-beta.2` | 2026-12-11 | `8ec6d6c` (main after RIG-115 and RIG-114) | [48857092799](https://github.com/elvisgastelum/agent-config-binary/actions/runs/48857092799) | [Pre-release](https://github.com/elvisgastelum/agent-config-binary/releases/tag/v0.30.0-beta.2) |

`v0.30.0-alpha.1` was first tagged on `021d633`, never released from there, and
moved to `b032a32` before the first dispatch (RIG-95). The run took 9 minutes on
the release runner (`homelab-release`) and published the six archives
(linux, darwin and windows on amd64 and arm64), `checksums.txt`,
`checksums.txt.sigstore.json` and `attestation.sigstore.json` as a GitHub
pre-release. GoReleaser skipped the Homebrew cask (`prerelease detected with
'auto' upload`); AUR has no publisher, and agent-config got no tag or
release. It was verified with:

```sh
sha256sum --check --strict checksums.txt          # all six archives OK
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity https://github.com/elvisgastelum/agent-config-binary/.github/workflows/release.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt                                   # Verified OK
gh attestation verify <archive> -R elvisgastelum/agent-config-binary \
  --signer-workflow elvisgastelum/agent-config-binary/.github/workflows/release.yml
                                                  # all six, SLSA provenance v1
sh install.sh --pre --require-signature --bin-dir <dir>
<dir>/agi --version                               # 0.30.0-alpha.1
```

`v0.30.0-beta.1` is the Linux and macOS parity milestone (RIG-73, see the
changelog). Its run took 5 minutes and published the same nine assets.

`v0.30.0-beta.2` is the last pre-release on agent-config-binary before it is
archived (RIG-117). It is tagged on main after RIG-115, so it carries the
channel rule in
[The pre-release channel after the cutover](#the-pre-release-channel-after-the-cutover):
earlier binaries list only agent-config-binary for pre-releases, and this one
also lists agent-config. The run took 10 minutes and published the same nine
assets, and agent-config again got no tag or release. It was verified with a
`--pre` install of `v0.30.0-beta.1` in a scratch `HOME` (the beta.1
`install.sh`, `--version 0.30.0-beta.1`):

```sh
<dir>/agi self-update --pre --yes                 # beta.1 -> beta.2, signature verified
<dir>/agi --version                               # 0.30.0-beta.2
```

Against a stub releases API (`AGI_RELEASE_BASE_URL`) that lists a newer
`v0.30.0-beta.3` pre-release on agent-config only, `agi self-update --pre
--dry-run --json` picks agent-config-binary's `v0.30.0-beta.2` from the
beta.1 binary and agent-config's `v0.30.0-beta.3` from the beta.2 binary.

## Package managers

Pre-releases go to GitHub Releases only (agent-config-binary before the cutover,
agent-config after it), never to a package manager.

### Homebrew

The Homebrew cask is `agent-config` in `elvisgastelum/homebrew-tap`, configured
under `homebrew_casks:` in [`.goreleaser.yaml`](../.goreleaser.yaml) with
`skip_upload: auto`. Only stable tags (`v0.30.0`) publish it; pre-releases
(`v0.30.0-alpha.N`) never touch the tap. The cask installs `agi`, and a
post-install hook removes the quarantine attribute, since Homebrew no longer has
`--no-quarantine`. Users run:

```sh
brew install --cask elvisgastelum/tap/agent-config
```

This matches `internal/selfupdate/channel.go`.

What is tested where: the snapshot cask is checked by the `homebrew` job of `packages.yml`, which runs
on every pull request and can be dispatched by hand
(`gh workflow run packages.yml`). The offline Go checks run
with `go test ./tests/packages/... ./tools/release/...`. The published cask is
install-tested on 0.30.0 at the retire gate (RIG-76).

### AUR

The AUR package is `agent-config-bin`, configured under `aurs:` in
[`.goreleaser.yaml`](../.goreleaser.yaml) with `skip_upload: auto` and pushed to
`ssh://aur@aur.archlinux.org/agent-config-bin.git`. Only stable tags publish
it; for a pre-release (any semver prerelease, such as `v0.30.0-alpha.N`) the
PKGBUILD is rendered but nothing is pushed. It is a `-bin` package: the PKGBUILD
downloads the release archives from the GitHub release (`x86_64` is
`linux_amd64`, `aarch64` is `linux_arm64`) with their sha256 sums. `package()`
installs `agi` to `/usr/bin/agi`, symlinks `/usr/bin/agent-config` and
`/usr/bin/model-ladder` to it, and installs the `LICENSE` under
`/usr/share/licenses/agent-config-bin/`. The package provides and conflicts with
`agent-config`. Users run, once a stable release is published:

```sh
yay -S agent-config-bin
```

`agi` selfupdate detects this package by `/usr/bin/agi` being owned by
`agent-config-bin`.

What is tested where: GoReleaser renders `dist/aur/agent-config-bin.pkgbuild`
and `.srcinfo` on every run, including `--snapshot --skip=sign`. The snapshot
`pkgver` is the snapshot version with `-` as `_`, for example
`0.30.0_0.snapshot+3d10be8`. `TestRenderedPKGBUILD` in
`tests/packages/aur/aur_test.go` checks the rendered files whenever `dist/aur`
exists. `TestArchContainerInstallsSnapshotPackage` is opt-in
(`-aur-container`): it serves the snapshot from the local release server
(`tools/releaseserver`), points a copy of the rendered PKGBUILD at it, runs
`makepkg` as a non-root user in an `archlinux:base-devel` container (override
with `-aur-image`; docker or podman, with `--platform linux/amd64 --network
host`), installs the package with `pacman -U`, and checks `agi --version`,
`agent-config --version`, `model-ladder --version` and `pacman -Qi`. Run it
locally with:

```sh
goreleaser release --snapshot --clean --skip=sign
go test ./tests/packages/aur/ -v -count=1 -aur-container
```

The `aur` job of `packages.yml` runs exactly these two commands on every pull
request, and by hand (`gh workflow run packages.yml`), on GitHub-hosted
`ubuntu-latest`, which is x86_64 with Docker preinstalled. A plain
`go test ./...` skips the container test, because it needs `-aur-container`. An
install test of the published package from the stable channel waits for the
retire gate.

### Scoop

The Scoop manifest is `agent-config.json` in the bucket repo
`elvisgastelum/scoop-bucket` (at the repo root), configured under `scoops:` in
[`.goreleaser.yaml`](../.goreleaser.yaml) with `skip_upload: auto`. Only stable
tags publish it; for a pre-release the manifest is rendered to
`dist/scoop/agent-config.json` but nothing is pushed. Before the first stable
release publishes it, the owner creates `elvisgastelum/scoop-bucket` as a public
repository (`scoop bucket add` clones it without credentials) with a default
branch (an initial commit, such as a README), and only then creates the
`SCOOP_BUCKET_TOKEN` secret ([Tokens and secrets](#tokens-and-secrets)), since a
fine-grained token can only be scoped to an existing repository. The
manifest points at the `windows_amd64` (`64bit`) and `windows_arm64` zips on the
GitHub release with their sha256 hashes, and shims `agi.exe` and
`agi-hook-shim.exe` (GoReleaser lists every binary in the zip). GoReleaser cannot
emit Scoop `bin` aliases, so `agent-config` and `model-ladder` are not shimmed.
Its `post_install` installs the hook launcher ([windows.md](windows.md#scoop)).
Users run, once a stable release is published:

```powershell
scoop bucket add elvisgastelum https://github.com/elvisgastelum/scoop-bucket
scoop install elvisgastelum/agent-config
scoop update agent-config
```

`agi self-update` detects Scoop from the `scoop\apps` path and prints the
update command (`internal/selfupdate/channel.go`).

What is tested where: GoReleaser renders `dist/scoop/agent-config.json` on every
run, including `--snapshot --skip=sign`. `TestGoreleaserContract` and
`TestGoreleaserScoop` in `tools/release/config_test.go` check the config. The
`scoop` job of `packages.yml` runs on every pull request and by hand on
GitHub-hosted `windows-latest`: it installs Scoop (`get.scoop.sh`, `-RunAsAdmin`)
and runs `go test ./tests/packages/scoop/ -v -count=1 -scoop-install`, which
serves `dist/` from the local release server, installs the rendered manifest
file, runs `agi --version`, checks the launcher and `agi.target` (the `current`
path), and checks that the launcher exits 2 without a target. Installing from the
published bucket on stable 0.30.0 (`scoop bucket add`, `scoop install
elvisgastelum/agent-config`, `agi --version`, the launcher and target check) is
left for the retire gate (RIG-76).

### Publishers

Every publisher must set `skip_upload: auto`, so GoReleaser skips them for
pre-releases and only stable releases reach them. The config test fails on any
publisher without it.

## Tokens and secrets

No token or key is stored in the repository.

| Secret | Set by | Used for |
| --- | --- | --- |
| `GITHUB_TOKEN` | GitHub, automatically per run | Creating the release and uploading assets on the workflow's own repository (the workflow grants `contents: write`), and `gh release upload` of the attestation bundle. |
| `GitHub OIDC token` | GitHub, per run (`id-token: write`) | Keyless cosign signing and the attestation; nothing stored. |
| `HOMEBREW_TAP_TOKEN` | Owner, as a repository secret on `elvisgastelum/agent-config`; may be empty until the first stable release, since pre-releases never read it | Goreleaser step in `release.yml` pushing the cask to `elvisgastelum/homebrew-tap`. A fine-grained token with Contents read/write on `elvisgastelum/homebrew-tap` only; used only by stable releases. |
| `AUR_KEY` | Owner, as a repository secret on `elvisgastelum/agent-config`; may be empty until the first stable release, since pre-releases never read it. The owner registers the matching public key on the AUR account; an agent never creates or reads it | Goreleaser step in `release.yml` pushing `agent-config-bin` to the AUR over SSH. The SSH private key; read only when GoReleaser pushes a stable release. |
| `SCOOP_BUCKET_TOKEN` | Owner, as a repository secret on `elvisgastelum/agent-config`; may be empty until the first stable release, since pre-releases never read it | Goreleaser step in `release.yml` pushing the manifest to `elvisgastelum/scoop-bucket`. A fine-grained token with Contents read/write on `elvisgastelum/scoop-bucket` only; read only when a stable release publishes. |

### Stable release prerequisites on agent-config

| Requirement | Why | Check (read-only) |
| --- | --- | --- |
| Repository is public | `release.yml` step "Require a public repository" fails otherwise | `gh api repos/elvisgastelum/agent-config --jq .visibility` |
| Runner `gh-runner-agent-config` with label `homelab-lxc` online | `ci.yml`, `snapshot.yml` and `install.yml` job `snapshot-linux` | `gh api repos/elvisgastelum/agent-config/actions/runners` |
| Runner `gh-runner-agent-config-release` with only the label `homelab-release` online | `release.yml` | `gh api repos/elvisgastelum/agent-config/actions/runners` |
| Secrets `HOMEBREW_TAP_TOKEN`, `AUR_KEY` and `SCOOP_BUCKET_TOKEN` set | The GoReleaser step in `release.yml`; needed for stable releases only (pre-releases skip every publisher) | `gh secret list -R elvisgastelum/agent-config` (names only) |
| `elvisgastelum/homebrew-tap` is public | The cask is pushed there and users tap it without credentials | `gh repo view elvisgastelum/homebrew-tap` |
| `elvisgastelum/scoop-bucket` is public with a default branch | The manifest is pushed there and `scoop bucket add` clones it without credentials | `gh repo view elvisgastelum/scoop-bucket` |
| Fork PR approval set to "Require approval for all external contributors" | A fork's pull request must not run on the self-hosted runners unreviewed ([CI](ci.md#public-repository-risk)) | Settings > Actions > General |

These are owner-only steps (runners in [CI](ci.md#operating-them)); none of them
are done by an agent, and secret values are never written to the repository or a
ticket.

## Cutover runbook

The one-time merge of this repository into `elvisgastelum/agent-config` and the
stable `v0.30.0` (RIG-76). No script pushes: the owner runs these steps by
hand, in order, in one shell, and stops at the first check that fails.

- agent-config has **no branch protection** on `main` (owner decision): the
  push in step 6 lands directly and nothing else gates it.
- The repository is merged into, not renamed: the install one-liners stay
  `https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh`
  (and `install.ps1`). install.sh sends the GitHub token only on the release
  listing request (RIG-73); with no rename there is no redirect, so that
  concern does not apply.
- RIG-113 (Windows take-over gaps) does not block `v0.30.0`; it goes in the
  release notes as a known limit (step 7).
- Tag policy: agent-config carries only `v0.26.x` and `v0.30.0`+ tags. No
  agent-config-binary tag (`v0.30.0-alpha.N`, `v0.30.0-beta.N`) is ever
  pushed there.

Needs `git`, `gh` logged in as the owner, `cosign`, and Node 22.13+ (the
rehearsal installs TypeScript 0.26).

### 1. Gate: goldens green on Linux, macOS and Windows

`release.yml` tests on Linux only and no check is required on `main`
(RIG-116), so confirm that the agent-config-binary `main` commit being merged
passed on every OS:

```sh
BIN=elvisgastelum/agent-config-binary
BIN_SHA="$(git ls-remote "https://github.com/$BIN.git" refs/heads/main | cut -f1)"
gh run list -R "$BIN" --workflow ci.yml --branch main --commit "$BIN_SHA" \
  --json workflowName,event,status,conclusion,url
PR="$(gh api "repos/$BIN/commits/$BIN_SHA/pulls" --jq '.[0].number')"
gh pr checks "$PR" -R "$BIN"
```

The ci.yml push run must be `completed` / `success` (job `test`: Linux,
homelab). `gh pr checks` must show every check as `pass`, including `test` and
`windows` (ci.yml: Linux and the Windows goldens), `go-test (ubuntu-latest)`
and `go-test (macos-latest)` (parity.yml: the golden replays on Linux and
macOS) and `rehearsal (ubuntu-latest)` and `rehearsal (macos-latest)`
(cutover.yml, `STRICT=1`). The pull request must have been up to date with
`main` when it merged; otherwise stop and rerun its checks.

### 2. Clone agent-config and check its tags

```sh
cd "$(mktemp -d)"
git clone https://github.com/elvisgastelum/agent-config.git agent-config
cd agent-config
git config push.followTags false
TS_SHA="$(git rev-parse main)"
git ls-remote --tags origin | awk '{print $2}' |
  grep -Ev '^refs/tags/v0\.26\.[0-9]+(\^\{\})?$' && echo "STOP: stray tag" || echo ok
```

### 3. Fetch agent-config-binary main without tags

```sh
git remote add binary "https://github.com/$BIN.git"
git config remote.binary.tagOpt --no-tags
git fetch --no-tags binary main
test "$(git rev-parse binary/main)" = "$BIN_SHA" && echo ok
git tag -l | grep -Ev '^v0\.26\.[0-9]+$' && echo "STOP: stray local tag" || echo ok
```

### 4. Merge as the rehearsal does

Go wins every conflict, and the TypeScript-only `assets/statusline.sh` and
every Node file (the `is_node` patterns of `scripts/cutover/merge-rehearsal.sh`)
are removed:

```sh
git checkout main
git merge --allow-unrelated-histories --no-commit --no-ff -X theirs binary/main || true
git rm -q -f --ignore-unmatch -- assets/statusline.sh
git ls-files -z |
  grep -zE '(^|/)(package\.json|package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|\.npmrc|\.nvmrc|\.node-version|pnpm-[^/]*\.(json|yaml)|tsconfig[^/]*\.(json|yaml)|vite\.config\.[^/]*|vitest\.config\.[^/]*|[^/]*\.(ts|mts|cts|tsx|mjs|cjs))$|(^|/)(dist|node_modules)/' |
  xargs -0 -r git rm -q -f --
test -z "$(git ls-files -u)" && echo ok
git commit -m "chore(cutover): merge agent-config-binary into agent-config (RIG-76)"
MERGE_SHA="$(git rev-parse HEAD)"
```

### 5. Rehearse with STRICT=1 and compare

The rehearsal redoes the merge from the same two commits in a scratch
directory, pushes only to a local bare repository, and checks the tags, that no
Node file is left, the TypeScript 0.26 self-update rollback and the v0.26.0
one-liner. The real merge must have its tree and parents:

```sh
RH="$(mktemp -d)"
STRICT=1 KEEP_WORK=1 WORK_DIR="$RH" GO_REPO="$PWD" GO_REF=refs/remotes/binary/main \
  scripts/cutover/merge-rehearsal.sh
test "$(git rev-parse 'HEAD^{tree}')" = "$(git -C "$RH/merged" rev-parse 'HEAD^{tree}')" && echo "ok: same tree"
test "$(git rev-parse HEAD^1) $(git rev-parse HEAD^2)" = "$TS_SHA $BIN_SHA" && echo "ok: parents"
```

The rehearsal must end with `ok: cutover rehearsal passed`.

### 6. Push main, then tag v0.30.0 on the merge commit

```sh
git push --no-follow-tags origin main
git ls-remote --tags origin | awk '{print $2}' |
  grep -Ev '^refs/tags/v0\.26\.[0-9]+(\^\{\})?$' && echo "STOP: stray tag" || echo ok
git tag -a v0.30.0 -m v0.30.0 "$MERGE_SHA"
git push origin refs/tags/v0.30.0
git ls-remote --tags origin | awk '{print $2}' |
  grep -Ev '^refs/tags/(v0\.26\.[0-9]+|v0\.30\.0)(\^\{\})?$' && echo "STOP: stray tag" || echo ok
test "$(git ls-remote origin 'refs/tags/v0.30.0^{}' | cut -f1)" = "$MERGE_SHA" && echo ok
```

### 7. Release

Confirm the
[stable release prerequisites](#stable-release-prerequisites-on-agent-config),
then dispatch from `main` and follow the run:

```sh
AC=elvisgastelum/agent-config
gh run list -R "$AC" --workflow ci.yml --branch main --commit "$MERGE_SHA" --json status,conclusion,url
BEFORE="$(date -u -d '-1 minute' +%Y-%m-%dT%H:%M:%SZ)"
gh workflow run release.yml -R "$AC" --ref main -f tag=v0.30.0
RUN=""
for _ in $(seq 1 24); do
  sleep 5
  RUN="$(gh run list -R "$AC" --workflow release.yml --event workflow_dispatch --limit 1 \
    --json databaseId,createdAt --jq ".[] | select(.createdAt >= \"$BEFORE\") | .databaseId")"
  [ -n "$RUN" ] && break
done
[ -n "$RUN" ] && echo "run $RUN" || echo "STOP: no release run found"
gh run watch "$RUN" -R "$AC" --exit-status
gh release view v0.30.0 -R "$AC" --json body --jq .body > notes.md
printf '\n## Known limits\n\n- Windows: taking over a TypeScript install and rolling back have gaps (RIG-113); see https://github.com/elvisgastelum/agent-config/blob/main/docs/windows.md#known-limits\n' >> notes.md
gh release edit v0.30.0 -R "$AC" --notes-file notes.md
```

### 8. Post-release checks (RIG-120)

```sh
D="$(mktemp -d)" && cd "$D"
gh release download v0.30.0 -R "$AC" -p 'agent-config_*' -p 'checksums.txt*' -p 'attestation.sigstore.json'
sha256sum --check --strict checksums.txt
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
for a in agent-config_*; do
  gh attestation verify "$a" -R "$AC" --signer-workflow "$AC/.github/workflows/release.yml"
done
# Sandboxed on purpose: with the owner's PATH, install.sh would take over the
# owner's own TypeScript install instead of installing into $D.
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh |
  env -i HOME="$D/home" PATH="$(dirname "$(command -v cosign)"):/usr/bin:/bin" \
  sh -s -- --require-signature --bin-dir "$D/home/.local/bin"
"$D/home/.local/bin/agi" --version
git ls-remote --tags "https://github.com/$AC.git"
```

`agi --version` prints `0.30.0`, and the tags are `v0.26.x` and `v0.30.0`
only. Then check that the Homebrew cask, the AUR package and the Scoop
manifest ([Package managers](#package-managers)) show 0.30.0, record the run
in [Release runs](#release-runs), and archive (never delete)
agent-config-binary.
