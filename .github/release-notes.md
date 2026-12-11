<!-- Template: the release editor fills this in for each GitHub release. Replace every <placeholder> and delete lines that do not apply. -->
# agi <version>

## Highlights

- <what changed for users>

## Upgrading

From the TypeScript CLI, run one command per OS.

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

Windows (PowerShell):

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1)))
```

Breaking change: every machine runs the upgrade once; the TypeScript manifest and hook records are rewritten and 0.26 cannot read them back. Teammates upgrade `agi` before re-applying a repo. See [docs/upgrading.md](../docs/upgrading.md).

## Channels

- Stable releases: Homebrew cask, AUR (`agent-config-bin`) and Scoop.
- Pre-releases: only with `install.sh --pre` or `install.ps1 -Pre`.

## Known limits

- Windows take-over gaps (RIG-113): see docs/windows.md#known-limits
- <other open limits in this release>

## Intentional differences

See [docs/intentional-differences.md](../docs/intentional-differences.md).

## Verify downloads

Every release has `checksums.txt`, `checksums.txt.sigstore.json` and `attestation.sigstore.json` next to the archives.

```sh
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity <certificate identity> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --check --ignore-missing checksums.txt
gh attestation verify <archive> --repo <owner>/<repo> \
  --cert-identity <certificate identity> \
  --cert-oidc-issuer https://token.actions.githubusercontent.com
```

Verify the signature on `checksums.txt` first, then check the archive's hash against it. On macOS, use `shasum -a 256 -c --ignore-missing checksums.txt` in place of `sha256sum`.

The certificate identity is in [docs/verify.md](../docs/verify.md); `install.sh --require-signature` checks it for you. See [docs/release.md](../docs/release.md).
