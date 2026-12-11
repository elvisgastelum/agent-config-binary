# Verify a release

`checksums.txt` detects a corrupted download. It cannot detect tampering,
because whoever replaces an archive can replace the checksum too. Two more
proofs cover that: a Sigstore signature on `checksums.txt` and a GitHub build
provenance attestation for every archive. Both are keyless: no signing key and
no secret exists anywhere. Signing uses the GitHub OIDC token of the workflow
run. See [release.md](release.md) for the release flow.

## Stable constants

These names are a contract. `internal/verify` (RIG-52) and `install.sh`
(RIG-56) rely on them, so changing any of them is a breaking change.

| Constant | Value |
| --- | --- |
| Checksums signature bundle asset | `checksums.txt.sigstore.json`: cosign keyless `sign-blob` of `checksums.txt`, Sigstore bundle format |
| Attestation bundle asset | `attestation.sigstore.json`: SLSA build provenance, one attestation whose subjects are every archive in `checksums.txt`; also stored in GitHub's attestation store |
| OIDC issuer | `https://token.actions.githubusercontent.com` |
| Certificate identity for pre-releases made before the cutover (agent-config-binary, archived) | `https://github.com/elvisgastelum/agent-config-binary/.github/workflows/release.yml@refs/heads/main` |
| Certificate identity for releases after the cutover (stable and pre-releases) | `https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main` |

Accept exactly these two identities, by exact match (no regexp), with that
issuer.

## Why the identity ends in @refs/heads/main

The workflow is manual-only (`workflow_dispatch`, a deliberate choice). The
certificate identity is the workflow file at the ref the workflow ran from ("Use workflow from", or
`gh workflow run --ref`). It is not the tag the workflow checks out and
releases. `release.yml` refuses to run from any ref but `main`, so every
signature carries the `@refs/heads/main` identity.

The certificate therefore binds a release to this repository's `release.yml`
on `main`. Its commit extension is the head of `main` at dispatch time, which
is not necessarily the tagged commit.

## If tag triggers are re-enabled

The identity becomes
`https://github.com/<owner>/<repo>/.github/workflows/release.yml@refs/tags/v<version>`,
one per tag. Then:

- Verifiers must switch to that exact per-version identity, built from the
  version being verified.
- This file, `internal/verify` and `install.sh` change in the same PR.
- Releases signed before the switch keep the `main` identity, so verifiers
  must keep accepting it for older versions.

## Verify a release

Releases live on `elvisgastelum/agent-config`. A pre-release made before the
cutover, such as `0.30.0-alpha.1`, lives on the archived `agent-config-binary`:
use `elvisgastelum/agent-config-binary` in the repository and in the identity
instead.
cosign v3 or later is needed (the bundle is written by cosign v3.1.5).

```sh
VERSION=0.30.0 # the release to verify
gh release download "v$VERSION" -R elvisgastelum/agent-config -p 'agent-config_*' -p 'checksums.txt*' -p 'attestation.sigstore.json'
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --check --ignore-missing checksums.txt
gh attestation verify agent-config_${VERSION}_linux_amd64.tar.gz \
  --repo elvisgastelum/agent-config \
  --cert-identity https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main \
  --cert-oidc-issuer https://token.actions.githubusercontent.com
# without the attestation API, with the bundle from the release
# (Sigstore's trust root is still fetched):
gh attestation verify agent-config_${VERSION}_linux_amd64.tar.gz \
  --bundle attestation.sigstore.json \
  --repo elvisgastelum/agent-config \
  --cert-identity https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main
```

Order matters: verify the signature on `checksums.txt` first, then check the
archive's hash against it. On macOS, use `shasum -a 256 -c --ignore-missing
checksums.txt` in place of `sha256sum`.

## In Go: internal/verify

`agi self-update` verifies a download natively with
[sigstore-go](https://github.com/sigstore/sigstore-go) (pinned in `go.mod`),
with no `cosign` or `gh` binary. The constants in the table above are Go
constants in `internal/verify/verify.go` (`BundleAsset`, `Issuer`,
`IdentityBinary`, `IdentityStable`), and `internal/verify/docs_test.go` fails
if this table and the code disagree.

```go
tr, err := verify.PublicGoodTrustedRoot("")         // TUF-updated Sigstore public-good root
sums, err := verify.VerifyChecksums(checksumsTxt, bundleJSON, verify.Options{TrustedMaterial: tr})
err = sums.VerifyFile("agent-config_0.30.0_linux_amd64.tar.gz", downloadedPath)
// or both steps at once: verify.VerifyRelease(path, assetName, checksumsTxt, bundleJSON, opts)
```

The policy, all of it required:

- The bundle holds a message signature over the exact `checksums.txt` bytes
  (what `cosign sign-blob` writes); DSSE envelopes and key-signed bundles are
  refused.
- The certificate chains to a Fulcio CA in the trusted root, carries a signed
  certificate timestamp from a trusted CT log, and its issuer and identity
  match `Issuer` and one of the two identities exactly.
  `Options.Identities` can narrow the two to one, never widen them.
- The signature is in a trusted transparency log, and a log or timestamp
  authority time falls inside the certificate's validity.
- `checksums.txt` is strict sha256sum output: lowercase hex, two spaces (or
  ` *`), one entry per name, no blank lines; any deviation fails.
- The archive is hashed with streaming SHA-256 and checked against the entry
  for its exact asset name.

`VerifiedChecksums` can only come from `VerifyChecksums`, so an archive is
never checked against an unsigned list. Every error matches one `verify.Err*`
sentinel with `errors.Is`, and any error means unverified: do not run or
install the archive.

cosign v3 compatibility: cosign v3 `sign-blob` writes a
`application/vnd.dev.sigstore.bundle.v0.3+json` bundle with a message
signature, a `hashedrekord` 0.0.1 log entry with an inclusion proof, and an
RFC 3161 timestamp. sigstore-go v1.4.1 verifies that format. It was checked
offline against GoReleaser v2.20.5's published `checksums.txt.sigstore.json`,
with SCTs required, and the check fails once `checksums.txt` is tampered.

### Tests

The tests never touch the network and hold no keys. `internal/verify` builds
signed fixtures in memory with sigstore-go's virtual Sigstore
(`pkg/testing/ca`: a throwaway Fulcio CA, Rekor log, CT log and timestamp
authority) and serves them through the local release server
(`tools/releaseserver`). The virtual CA issues certificates without SCTs, so
only the tests drop that requirement, through an unexported option.
`TestPublishedRelease` checks a real published release against the real
trusted root once its files are in `testdata/verify/published` (see the README
there for how to fetch them).

## Signing runs only in the workflow

Signing needs the GitHub OIDC token, so `goreleaser release --snapshot` and
`goreleaser check` run locally do not sign. Skip the signing step in a local
snapshot:

```sh
goreleaser release --snapshot --clean --skip=sign
```
