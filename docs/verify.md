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
| Certificate identity for pre-releases and pre-merge builds | `https://github.com/elvisgastelum/agent-config-binary/.github/workflows/release.yml@refs/heads/main` |
| Certificate identity after the cutover merge (stable releases) | `https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main` |

Accept exactly these two identities, by exact match (no regexp), with that
issuer.

## Why the identity ends in @refs/heads/main

The workflow is manual-only (`workflow_dispatch`; Actions minutes are
exhausted, so this is a user decision). The certificate identity is the
workflow file at the ref the workflow ran from ("Use workflow from", or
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

Pre-releases live on `agent-config-binary`. For stable releases, use
`elvisgastelum/agent-config` in the repository and in the identity instead.
cosign v3 or later is needed (the bundle is written by cosign v3.1.5).

```sh
VERSION=0.30.0-alpha.1
gh release download "v$VERSION" -R elvisgastelum/agent-config-binary -p 'agent-config_*' -p 'checksums.txt*' -p 'attestation.sigstore.json'
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity https://github.com/elvisgastelum/agent-config-binary/.github/workflows/release.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --check --ignore-missing checksums.txt
gh attestation verify agent-config_${VERSION}_linux_amd64.tar.gz \
  --repo elvisgastelum/agent-config-binary \
  --cert-identity https://github.com/elvisgastelum/agent-config-binary/.github/workflows/release.yml@refs/heads/main \
  --cert-oidc-issuer https://token.actions.githubusercontent.com
# without the attestation API, with the bundle from the release
# (Sigstore's trust root is still fetched):
gh attestation verify agent-config_${VERSION}_linux_amd64.tar.gz \
  --bundle attestation.sigstore.json \
  --repo elvisgastelum/agent-config-binary \
  --cert-identity https://github.com/elvisgastelum/agent-config-binary/.github/workflows/release.yml@refs/heads/main
```

Order matters: verify the signature on `checksums.txt` first, then check the
archive's hash against it. On macOS, use `shasum -a 256 -c --ignore-missing
checksums.txt` in place of `sha256sum`.

## Signing runs only in the workflow

Signing needs the GitHub OIDC token, so `goreleaser release --snapshot` and
`goreleaser check` run locally do not sign. Skip the signing step in a local
snapshot:

```sh
goreleaser release --snapshot --clean --skip=sign
```
