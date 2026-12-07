# Release

GoReleaser builds every release from [`.goreleaser.yaml`](../.goreleaser.yaml),
started by [`.github/workflows/release.yml`](../.github/workflows/release.yml).
[`tools/release/config_test.go`](../tools/release/config_test.go) checks the
parts of this contract that other tooling relies on (targets, version ldflag,
archive and checksum names, `prerelease: auto`, `skip_upload: auto`, the
cosign signing and attestation setup, and the manual-only workflow), so `go test ./...` fails if they drift.

## The workflow is manual-only

GitHub Actions minutes are exhausted, so by user decision `release.yml` has a
single trigger, `workflow_dispatch`: no push, pull request, schedule, tag or
release triggers. It never runs on its own. It is also the only workflow in the
repository: there is no CI workflow, and the merge gate is local
(`go vet ./...`, `go test ./...`, and the snapshot below).

Run a release once the tag exists on the remote:

```sh
git tag v0.30.0-alpha.1 && git push origin v0.30.0-alpha.1
gh workflow run release.yml -f tag=v0.30.0-alpha.1
```

The workflow must be run from `main` (it fails from any other ref), and the
repository must be public: GitHub stores artifact attestations only for public
repositories (or private ones on GitHub Enterprise Cloud), so the workflow
refuses to start on a private repository rather than publish a release it
cannot attest. Make agent-config-binary public before the first signed
pre-release. Only tags whose `.goreleaser.yaml` has the `signs:` block (tags
cut after RIG-55 merged) are releasable; the workflow refuses older ones. It
checks that the input is `v<semver>`, checks out that tag, runs `go vet ./...` and
`go test ./...`, then `goreleaser release --clean`, which signs `checksums.txt`
with cosign. It then attests the archives and uploads the attestation bundle.
See [verify.md](verify.md).

To turn automatic releases back on, swap the `on:` block for a tag push
trigger (the steps are described in the comment at the top of the file):

```yaml
on:
  push:
    tags:
      - "v*"
```

## Snapshot check before merging

The ticket asked for a snapshot build in CI on every PR; with no CI, run it
locally instead before merging a change that touches the build or release
files:

```sh
goreleaser check
goreleaser release --snapshot --clean --skip=sign   # writes ./dist (git-ignored)
```

Without GoReleaser installed, `go run github.com/goreleaser/goreleaser/v2@latest`
works in place of `goreleaser`. Every snapshot is versioned
`0.30.0-0.snapshot+<short commit>`, for example `0.30.0-0.snapshot+63b082f`:
above `0.30.0-0`, so its records never count as TypeScript-era, and below
every real release, so self-update always offers a release over it.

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
| `agent-config_<version>_windows_amd64.zip` | `agi.exe`, `LICENSE`, `README.md` |
| `agent-config_<version>_windows_arm64.zip` | `agi.exe`, `LICENSE`, `README.md` |
| `checksums.txt` | SHA-256 of each archive above |
| `checksums.txt.sigstore.json` | Sigstore bundle: keyless cosign signature of `checksums.txt` |
| `attestation.sigstore.json` | Sigstore bundle: build provenance attestation for every archive |

- OS names are Go's `GOOS` (`linux`, `darwin`, `windows`) and arch names are
  Go's `GOARCH` (`amd64`, `arm64`), unmapped.
- Files sit at the archive root (no wrapping directory).
- `checksums.txt` has the fixed name (no version in it) and one line per
  archive in `sha256sum` format: `<64 hex digits><two spaces><asset name>`.
  `sha256sum --check --ignore-missing checksums.txt` verifies a download.
- Download URLs follow the GitHub pattern
  `https://github.com/<owner>/<repo>/releases/download/v<version>/<asset>`.

Signing and attestations are described in [verify.md](verify.md). The local
release server (RIG-59), install.sh (RIG-56) and release verification
(RIG-52) build on these names; a change here is a breaking change for them.

## Where releases and tags land

The release repository is the repository the workflow runs in: the config sets
no `release.github` owner or name, so GoReleaser takes it from the checkout's
git remote. The same file therefore publishes on agent-config-binary now and
on agent-config after the cutover merge. `prerelease: auto` marks a release as
a GitHub pre-release when its tag has a semver pre-release part.

| Tags | Repository | Notes |
| --- | --- | --- |
| `v0.30.0-alpha.N`, `v0.30.0-beta.N` (Go pre-releases) | `elvisgastelum/agent-config-binary` only | Never pushed to agent-config. |
| `v0.26.x` (TypeScript) | `elvisgastelum/agent-config` | On TS commits; expected and left as is. |
| `v0.30.0` and later (Go stable) | `elvisgastelum/agent-config` main | The first, `v0.30.0`, is tagged on agent-config main right after the cutover merge. |

Nothing is tagged or published on agent-config before the merge. After a
pre-release, this still lists only `v0.26.x` tags:

```sh
git ls-remote --tags https://github.com/elvisgastelum/agent-config
```

Because alpha and beta tags stay on agent-config-binary, no Go tag ever points
at a TypeScript commit, and the merge brings no tag collisions. Stable
releases always live on agent-config, so the stable download and update URL
never changes.

## Package managers

Pre-releases go to GitHub Releases on agent-config-binary only. The Homebrew
cask (`elvisgastelum/homebrew-tap`), AUR package (`agent-config-bin`) and Scoop
bucket (`elvisgastelum/scoop-bucket`) are added by later tickets, and every
publisher must set `skip_upload: auto`, so GoReleaser skips them for
pre-releases and only stable releases reach them. The config test fails on any
publisher without it.

## Tokens and secrets

No token or key is stored in the repository.

| Secret | Set by | Used for |
| --- | --- | --- |
| `GITHUB_TOKEN` | GitHub, automatically per run | Creating the release and uploading assets on the workflow's own repository (the workflow grants `contents: write`), and `gh release upload` of the attestation bundle. |
| `GitHub OIDC token` | GitHub, per run (`id-token: write`) | Keyless cosign signing and the attestation; nothing stored. |
| Homebrew tap token | User, as a repository secret, when the cask is added | Pushing the cask to `elvisgastelum/homebrew-tap` (stable releases only). |
| AUR SSH private key | User, as a repository secret, when the AUR package is added | Pushing `agent-config-bin` to the AUR (stable releases only). |
| Scoop bucket token | User, as a repository secret, when the bucket is added | Pushing the manifest to `elvisgastelum/scoop-bucket` (stable releases only). |

After the cutover the same secrets must be set on elvisgastelum/agent-config,
since stable releases run there.
