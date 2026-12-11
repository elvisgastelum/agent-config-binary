# Installing agi

`install.sh` installs `agi` from GitHub releases on Linux and macOS. The same
script is the path `agi` uses to self-update (RIG-51). `install.sh` does not
support Windows; on Windows use `install.ps1` (see
[Windows (install.ps1)](#windows-installps1)), install with Scoop once a stable
release is published, or build from a clone (see the matrix and
[windows.md](windows.md)).

| Platform | `git clone` + `make install` | Homebrew cask | AUR | Scoop | `install.sh` / `install.ps1` |
| --- | --- | --- | --- | --- | --- |
| Linux | yes | no | yes on Arch Linux, once a stable release is published (`yay -S agent-config-bin`) | no | yes, once releases are published |
| macOS | yes | yes, once a stable release is published | no | no | yes, once releases are published |
| Windows | yes, from Git Bash: `agi.exe` plus hard-linked `.exe` aliases, no hook launcher and no `PATH` change (RIG-62) | no | no | yes, once a stable release is published | yes, `install.ps1` (RIG-67) |

Building from source needs Go (1.27+, from `go.mod`), `git` and `make`.

The script needs `sh`, `curl` or `wget`, `tar`, `awk`, `mktemp` and `sha256sum`
or `shasum`. It never uses `sudo`.

## Usage

Install the newest stable release:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

Install the newest release, pre-releases included:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh -s -- --pre
```

Run `install.sh --help` for the options. To see what would happen without
changing anything, add `--dry-run`.

## Windows (install.ps1)

`install.ps1` is the Windows installer. It runs on Windows PowerShell 5.1 and
PowerShell 7+, needs no admin rights and never uses `Invoke-Expression`. It
installs the `windows_amd64` or `windows_arm64` zip of a release with the same
version selection, checksum and signature checks as `install.sh`. Every message
goes to stderr and starts with `install.ps1: `.

Download the script, read it, then run it:

```powershell
irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1 -OutFile $env:TEMP\install.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File $env:TEMP\install.ps1
```

To run it in one line, with pre-releases included:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1))) -Pre
```

Run `install.ps1 -Help` for the options. To see what would happen without
changing anything, add `-DryRun`.

| Parameter | Meaning |
| --- | --- |
| `-Pre` | Pick the newest release, pre-releases included. |
| `-Version <ver>` | Install this version. Default from `AGI_VERSION`. |
| `-BinDir <dir>` | The install directory. Default from `AGENT_CONFIG_BIN_DIR`, else `%USERPROFILE%\.local\bin`. It must be an absolute path; spaces are allowed. |
| `-RequireSignature` | Fail unless `cosign` (v3+) or a signed-in `gh` verifies the signature. |
| `-DryRun` | Print what would happen and change nothing. |
| `-Uninstall` | Remove what `install.ps1` installed. |
| `-Help` | Print the usage and exit 0. |

The release selection, `AGI_RELEASE_BASE_URL` (test only), `GH_TOKEN` and
`GITHUB_TOKEN` work as for `install.sh`.

What gets installed:

- `<bin dir>\agi.exe` and `<bin dir>\agi.receipt.json`. `install.ps1` and
  Scoop install no `agent-config` or `model-ladder` aliases (only `make install`
  from Git Bash does, as hard links): a symlink needs Developer Mode or an
  administrator, and a copy would go stale when `agi self-update` replaces
  `agi.exe`. `install.ps1` takes over a TypeScript install made under Git Bash
  first, see [Taking over a TypeScript install](#installps1-on-windows).
- The hook launcher `<data dir>\bin\agi.exe`, a copy of `agi-hook-shim.exe` from
  the zip, and `<data dir>\bin\agi.target`, one line with the full path of
  `<bin dir>\agi.exe`. The data dir is `%XDG_DATA_HOME%\agent-config` when
  `XDG_DATA_HOME` is set, else `%USERPROFILE%\.local\share\agent-config`. The bin
  dir must not be the launcher dir. The last channel to install (`install.ps1` or
  Scoop) owns `agi.target`: each one rewrites it to name its own `agi.exe`.
- A running `agi.exe` cannot be overwritten on Windows. The script first takes
  the `agi.exe.updating` lock that `agi self-update` uses (an `agi` started
  mid-swap then skips its start-up clean-up; a lock older than 10 minutes is taken
  over, a fresher one stops the install), then stages
  both binaries as `.new` files, renames the old ones to `.old` and puts the new
  ones in place. If the old `agi.exe` is still running, `agi.exe.old` stays and
  `agi` removes it at its next start. When a binary is locked and cannot be
  renamed (after retrying for 3 seconds), the script rolls back, changes
  nothing and asks you to close agi and run the installer again; the receipt,
  `agi.target` and `PATH` are written only after both binaries are in place.
- The architecture is the native one of the machine, so an emulated x64 shell on
  ARM64 gets the `windows_arm64` build.

The script checks the SHA-256 of the zip against `checksums.txt` on every run,
and the signature as `install.sh` does. It runs the downloaded `agi.exe
--version` only after the checksum matched, and requires the version it
selected. Nothing is installed when a check fails.

It adds the bin dir to your user `PATH` (the registry value `Path` under
`HKCU\Environment`, keeping its type) unless an equal entry is already there,
and tells Windows about the change. Open a new terminal to use `agi`.

The receipt has the same fields as below, with `method` set to `install.ps1`,
and `asset` naming the zip.

`install.ps1 -Uninstall` needs a receipt in the bin dir whose `method` is
`install.ps1`, else it refuses and removes nothing. It removes `agi.exe`, its
`.old` and `.new` leftovers and the receipt, removes the bin dir from the user
`PATH`, and removes the hook launcher and `agi.target` only when `agi.target`
names that `agi.exe`. Another channel may own the launcher; otherwise the script
leaves it and says so. It keeps the directories and every other file. With
`-DryRun` it lists what it would remove.

## From a git clone

There is no stable release yet, so for now the stable channel has nothing to
install: use `--pre` above, or install with `git clone` + `make install`. The
clone needs Go (the version in `go.mod`), `git` and `make`:

```sh
git clone https://github.com/elvisgastelum/agent-config
cd agent-config
git checkout <tag or main>
make install
```

This puts `agi` in `~/.local/bin` and links `agent-config` and `model-ladder` to
it. The details, including the other `make` targets, the variables and how the
version is derived, are in [build.md](build.md#make).

`make install` writes no receipt, so `agi` treats the binary as an unknown-channel
install for self-update, unless an earlier `install.sh` install left a receipt in the
same directory: `make install` and `make uninstall` leave that receipt as it is. To update, run `git pull && make install`. Once releases
publish again, `install.sh` stays the path for installing from releases.

## Scoop (Windows)

Once a stable release is published, Scoop installs the Windows zip from the
`elvisgastelum/scoop-bucket` bucket:

```powershell
scoop bucket add elvisgastelum https://github.com/elvisgastelum/scoop-bucket
scoop install elvisgastelum/agent-config
```

It shims `agi.exe` and `agi-hook-shim.exe` and sets up the same hook launcher
as `install.ps1`: `<data dir>\bin\agi.exe` and `agi.target` beside it, here naming
`...\scoop\apps\agent-config\current\agi.exe` ([windows.md](windows.md#scoop)).
The last channel to install owns `agi.target`. Update with `scoop update agent-config`;
`agi self-update` detects Scoop and prints that command. The `agent-config` and
`model-ladder` aliases are not shimmed. See [release.md](release.md#scoop).

To uninstall, run `agi uninstall` first, then `scoop uninstall agent-config`.
Scoop's uninstall leaves the launcher and `agi.target`, now naming a removed
`agi.exe`, so hook and status line entries that `agi uninstall` did not remove
fail closed: the launcher exits 2 and guarded tool calls are blocked.

## Options

| Option | Meaning |
| --- | --- |
| `--pre` | Install the newest release, pre-releases included. |
| `--version <v>` | Install exactly this version. Also `--version=<v>` or `AGI_VERSION`. |
| `--bin-dir <dir>` | Install into `<dir>`. Also `--bin-dir=<dir>` or `AGENT_CONFIG_BIN_DIR`. Default: `$HOME/.local/bin`. |
| `--require-signature` | Fail unless cosign or `gh` verifies the signature. |
| `--dry-run` | Show what would be installed; change nothing. |
| `--json` | Print one JSON document to stdout. Progress goes to stderr. |
| `--uninstall` | Remove `agi`, its aliases and the install receipt. |
| `-h`, `--help` | Show the help text. |

The install directory must be an absolute path. It must not contain whitespace
or any of `*`, `?` and `[`. A trailing `/` is dropped.

`AGI_RELEASE_BASE_URL` is for tests only. It replaces `https://github.com` and
`https://api.github.com` with a base URL. The value must be an `https://` URL
or a loopback `http://` URL with a port, such as `http://127.0.0.1:<port>`.
Production never sets it. See [release.md](release.md).

## Release selection

- Stable (default): the newest release tag in `elvisgastelum/agent-config`
  that is not a pre-release and is at least 0.30.0. Older tags are the
  TypeScript CLI and are never installed. If no stable release exists yet, the
  script exits non-zero and names `--pre` in its message.
- `--pre`: the newest release in `elvisgastelum/agent-config`, pre-releases
  included, unless the newest release in the archived
  `elvisgastelum/agent-config-binary` (pre-cutover pre-releases) is strictly
  newer. A tie stays on `agent-config`.
- Pinned version (`--version` or `AGI_VERSION`): a version with a pre-release
  part, such as `0.31.0-rc.1`, sets the channel to `pre` and comes from
  `elvisgastelum/agent-config` when listed there, else from the archived
  `elvisgastelum/agent-config-binary` (pre-cutover pre-releases). Any other
  version comes from `elvisgastelum/agent-config`. A leading `v` is allowed. A
  version below 0.30.0 is refused.

The release listing comes from the GitHub API, which limits anonymous requests
per IP address; shared CI runners often hit that limit (HTTP 403). When
`GH_TOKEN` (or else `GITHUB_TOKEN`) is set, the script sends it as a bearer
token on the release listing requests to `https://api.github.com` only, which
raises the limit. It never sends the token with a download, follows no redirect
with it, never sends it to `AGI_RELEASE_BASE_URL`, and never prints it. If
GitHub rejects the token (HTTP 401), the script warns and lists the releases
anonymously. A pinned version lists nothing, so it needs no token.

## Verification

Every download is checked in this order:

1. The signature is checked first, when a tool is available:
   - cosign v3 or later verifies the signed `checksums.txt` with
     `cosign verify-blob`. The bundle is `checksums.txt.sigstore.json`. An
     older cosign is not used; a warning says it is not v3 or later.
   - Otherwise `gh attestation verify` checks the archive, only when `gh` is
     signed in. The bundle is `attestation.sigstore.json`. A `gh` that is not
     signed in is not used; a warning says so, and a missing login is not
     treated as a bad signature.
   - Otherwise the script prints a warning. Only the checksum is checked.
2. The SHA-256 checksum is always checked after that. `checksums.txt` must
   list the archive exactly once, and the archive must match that entry. The
   entry is two fields, a 64-character hex hash (either case) and the archive
   name, which may carry a leading `*` binary marker. A duplicate line, a line
   with CRLF endings or a malformed line makes the entry invalid.

The certificate identities and the OIDC issuer are the ones listed in
[verify.md](verify.md). The identity follows the repository the release
came from: the `agent-config` workflow for releases on `agent-config`, and the
`agent-config-binary` workflow for its pre-cutover pre-releases.

`--require-signature` turns the warning into a failure. A signature that fails
to verify is always a failure.

When the download uses `wget` because `curl` is missing, the script warns that
`wget` cannot refuse a redirect to plain `http`. Install cosign or `gh`, or
pass `--require-signature`, for a signed download.

Any failed check aborts the install. Nothing is installed, and the temporary
directory `${TMPDIR:-/tmp}/agi-install.*` is removed.

## What gets installed

- `agi` is written to the install directory. It is staged in that directory
  and moved into place with an atomic rename. An existing regular `agi` file
  is replaced.
- An existing `agi` symlink, such as a TypeScript `agent-config` install, is
  replaced by the rename, not followed: the link's old target is not changed.
  A warning says "replacing the symlink" and points to `agi finish-upgrade`.
  When install.sh finds a TypeScript install it takes it over first, see
  [Taking over a TypeScript install](#taking-over-a-typescript-install).
- The receipt is written right after `agi` and before the aliases, so
  `--uninstall` can always clean up.
- `agent-config` and `model-ladder` are symlinks to `agi`.
- An alias path is replaced only when it is missing or is already a symlink to
  `agi`. Any other file at that path is left in place, and a warning says so.
  After a TypeScript install, `agi finish-upgrade` takes over; install.sh
  runs it itself.
- If `agi` or `agi.receipt.json` exists and is neither a regular file nor a
  symlink (for example a directory, or a symlink to one), the install stops
  before it changes anything. Remove it or pass another `--bin-dir`.
- The script never uses `sudo`. If the install directory is not writable, it
  stops.
- If the install directory is not on `PATH`, the script prints the line to add
  to your shell profile.

## Taking over a TypeScript install

`install.sh` takes over an existing TypeScript agent-config install itself. It
finds the install in this order:

1. through an `agent-config` wrapper on `PATH`, using the
   `AGENT_CONFIG_HOME` and `AGENT_CONFIG_BIN_DIR` the wrapper exports,
2. else through `AGENT_CONFIG_HOME` and `AGENT_CONFIG_BIN_DIR`,
3. else `~/.local/share/agent-config` and `~/.local/bin`.

Without `--bin-dir` or `AGENT_CONFIG_BIN_DIR`, it installs into the TypeScript
bin directory. With one, that directory wins.

The Go hook shim finds `agi` only through `PATH` and a fixed list of
directories (`~/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`,
`/home/linuxbrew/.linuxbrew/bin`, `/usr/bin`), so when the bin directory is in
neither, the script stops before it changes anything (`--dry-run` only warns).

The script stages `agi` in the bin directory, then backs up the wrappers and runs the downloaded `agi`'s `finish-upgrade --yes` from its
temporary directory, with stdin from `/dev/null`. It links `agi`,
`agent-config` and `model-ladder` only after that succeeded.

- If `finish-upgrade` fails, the script deletes the downloaded `agi`, puts back
  any wrapper that went missing and exits 1. The TypeScript install keeps
  working.
- If `finish-upgrade` took over the hooks but could not remove the checkout or
  the wrappers, the script installs `agi` anyway, because the hooks need it,
  and exits 1. It asks you to run the printed commands and `install.sh` again.
- If the final rename of the staged `agi` fails after the hand-off, the script
  keeps the staged file and says so: run `mv -f '<stage>' '<bin dir>/agi'`.

`--json` adds `"handoff": <TypeScript home>` to the install document. See
[handoff.md](handoff.md) for what `finish-upgrade` does.

### install.ps1 on Windows

`install.ps1` takes over a TypeScript install made with the TypeScript
`install.sh` under Git Bash. It skips the detection for `-Uninstall` and runs it
on Windows only. It finds the install in this order:

1. an `agent-config` or `model-ladder` wrapper (the `#!/bin/sh` script the
   TypeScript `install.sh` writes: it exports `AGENT_CONFIG_HOME`, mentions
   `dist/cli.mjs`, is not a link and is at most 64 KiB) in a `PATH` directory,
   else in `%USERPROFILE%\.local\bin`. The Git Bash paths the wrapper exports
   (`/c/Users/...`) are read as Windows paths (`C:\Users\...`). Its
   `AGENT_CONFIG_BIN_DIR`, else the wrapper's directory, is the TypeScript bin
   directory,
2. else the default checkout `%USERPROFILE%\.local\share\agent-config` with bin
   directory `%USERPROFILE%\.local\bin`.

The install is found when the checkout has `dist\cli.mjs`. Unlike `install.sh`,
the script does not read `AGENT_CONFIG_HOME` or `AGENT_CONFIG_BIN_DIR` from the
environment, and `agi`'s own detection does not either. Without `-BinDir` or
`AGENT_CONFIG_BIN_DIR`, it installs into the TypeScript bin directory.

There is no `PATH` check like the one in `install.sh`: the Windows hooks run
the launcher, which reads `agi.target`, not `PATH`. `-DryRun` logs that it would
run `agi finish-upgrade`.

The script stages `agi.exe` and the launcher as `.new` files, backs up the
`agi`, `agent-config` and `model-ladder` entries of the TypeScript bin directory
and of the install directory, and runs the downloaded `agi.exe`'s
`finish-upgrade --yes` from its temporary directory, with the TypeScript bin
directory moved to the front of `PATH`. Then it swaps the binaries and writes the receipt and
`agi.target`.

- If `finish-upgrade` fails, the script removes the staged files, puts back any
  wrapper that went missing and exits 1. The TypeScript install keeps working.
- If `finish-upgrade` took over the hooks but could not remove the checkout or
  the wrappers, the script installs `agi` anyway, because the hooks need it,
  and exits 1. It asks you to run the printed commands and `install.ps1` again.
- If the swap or the write of the receipt or `agi.target` fails after the
  hand-off, the error says the TypeScript install was already taken over and
  asks you to run `install.ps1` again.

There are still no `agent-config` or `model-ladder` aliases on Windows.

## Receipt

The install writes `agi.receipt.json` next to `agi`, after `agi` and before
the aliases. The file looks like this:

```json
{
  "schema": 1,
  "method": "install.sh",
  "channel": "stable",
  "version": "0.30.0",
  "repo": "elvisgastelum/agent-config",
  "asset": "agent-config_0.30.0_linux_amd64.tar.gz",
  "sha256": "<64 hex characters>",
  "signature": "cosign",
  "installed_at": "2026-01-01T00:00:00Z"
}
```

| Field | Meaning |
| --- | --- |
| `schema` | Receipt format version. Always `1`. |
| `method` | `install.sh`, or `install.ps1` on Windows. `--uninstall` (`-Uninstall` for `install.ps1`) only removes a receipt written by its own script. `agi self-update` replaces only binaries whose receipt says `install.sh` or `install.ps1`. |
| `channel` | `stable` or `pre`. `agi self-update --pre` or `--stable` switches it. |
| `version` | The installed version, without a leading `v`. |
| `repo` | The release repository the archive came from. |
| `asset` | The archive name. |
| `sha256` | The SHA-256 of the downloaded archive. |
| `signature` | `cosign`, `gh` or `none`, for the check that ran; `sigstore` after `agi self-update`, which verifies the bundle natively (internal/verify). |
| `installed_at` | The install time in UTC, as `YYYY-MM-DDTHH:MM:SSZ`. |

## JSON output

With `--json`, stdout carries only the JSON document. Each document is printed
with its keys in the order shown.

Install:

```json
{
  "ok": true,
  "action": "install",
  "dry_run": false,
  "version": "0.30.0",
  "channel": "stable",
  "repo": "elvisgastelum/agent-config",
  "asset": "agent-config_0.30.0_linux_amd64.tar.gz",
  "bin_dir": "/home/user/.local/bin",
  "binary": "/home/user/.local/bin/agi",
  "aliases": ["/home/user/.local/bin/agent-config", "/home/user/.local/bin/model-ladder"],
  "receipt": "/home/user/.local/bin/agi.receipt.json",
  "signature": "cosign"
}
```

`aliases` lists only the links that were created. An alias that was left in
place is not listed.

Dry run:

```json
{
  "ok": true,
  "action": "install",
  "dry_run": true,
  "version": "0.30.0",
  "channel": "stable",
  "repo": "elvisgastelum/agent-config",
  "asset": "agent-config_0.30.0_linux_amd64.tar.gz",
  "bin_dir": "/home/user/.local/bin"
}
```

Uninstall:

```json
{
  "ok": true,
  "action": "uninstall",
  "dry_run": false,
  "removed": ["/home/user/.local/bin/agent-config", "/home/user/.local/bin/model-ladder", "/home/user/.local/bin/agi", "/home/user/.local/bin/agi.receipt.json"]
}
```

With `--dry-run`, `dry_run` is `true` and nothing is removed. `removed` still
lists the paths that would be removed.

Error:

```json
{
  "ok": false,
  "error": "<message>"
}
```

An error also prints `install.sh: error: <message>` to stderr and exits with
status 1. The message names the failed check. A failed check always leaves
nothing installed.

## Uninstall

`install.sh --uninstall` needs the receipt in the install directory. If the
receipt is missing, or it was not written by `install.sh`, the script refuses
and removes nothing.

With a valid receipt, the script removes:

- `agent-config` and `model-ladder`, only when they are symlinks to `agi`,
- `agi`, when it is a regular file,
- `agi.receipt.json`.

Use `--bin-dir` or `AGENT_CONFIG_BIN_DIR` to point at the same directory that
the install used. Add `--dry-run` to see the list first.

## Tests

The install tests are a Go harness in `tests/install/`. It runs `install.sh`
against `tools/releaseserver`, a loopback release server, serving synthetic
GoReleaser-shaped dists whose `agi` is a small shell script. The harness sets
`AGI_RELEASE_BASE_URL` to that server.

`.github/workflows/install.yml` runs the harness on every pull request, in its
`snapshot-linux` job on the self-hosted homelab runner, and also installs the
real snapshot of the pull request through both channels, each into its own bin
directory and `HOME`, checking that `agi --version` prints the snapshot
version. The `snapshot-macos` job does the same install on GitHub-hosted
`macos-latest`, also on every pull request. `install.sh --pre` installs the GoReleaser snapshot
(`0.30.0-0.snapshot+<commit>`) from the release server. Because the stable
channel skips pre-release versions, plain `install.sh` installs a rebuild of the
same commit versioned `0.30.0+snapshot.<commit>`, served by a second release
server started with `-stable`. Started by hand
(`gh workflow run install.yml -f source=snapshot`), it runs both snapshot jobs.
The `published-pre` source runs only by hand
(`gh workflow run install.yml -f source=published-pre`): it installs the newest
published pre-release on `ubuntu-latest` and `macos-latest` and checks the
signature with `--require-signature`.

The `snapshot-windows` job tests `install.ps1` on GitHub-hosted `windows-latest`,
also on every pull request. It builds the snapshot and the stable rebuild the
same way, lints `install.ps1` and `tests/install-windows/` with PSScriptAnalyzer,
and runs `tests/install-windows/unit.ps1` (pure functions: versions, URLs,
checksums, receipt, PATH helpers) and `tests/install-windows/e2e.ps1`, each under
PowerShell 7 and Windows PowerShell 5.1. `e2e.ps1` starts the release servers and
installs the snapshot through both channels, checks the receipt, the hook
launcher, the user `PATH`, the checksum and `-RequireSignature` failures, the
one-line `[scriptblock]::Create` form and the uninstall cases. `unit.ps1` also
covers the take-over helpers: `ConvertFrom-AgiShellPath`, `Read-AgiTsWrapper`,
`Test-AgiHandoffPartial`, the wrapper backup and restore, and `Find-AgiTsInstall`
(on Windows only).

The `takeover-windows` job of `.github/workflows/handoff.yml` runs on
GitHub-hosted `windows-latest` with `pwsh`, on pull requests and by hand. It
builds the snapshot and the release server and runs
`tests/install-windows/handoff.ps1`, once under PowerShell 7 and once under
Windows PowerShell 5.1. The script installs TypeScript
agent-config at `TS_REF` with its `install.sh` under Git Bash into a temporary
profile (`USERPROFILE`, and `HOME` for Git Bash), then installs `model-ladder`,
`commit`, `statusline` and `planning` at user scope. It checks four cases:

1. With `settings.json` read-only, `finish-upgrade` fails: `install.ps1 -Pre`
   exits 1, settings, `.mjs` hooks and wrappers are unchanged, there is no
   `agi.exe`, receipt or `agi.target`, and the TypeScript CLI still runs.
2. `install.ps1 -Pre` takes the install over: the hooks run `agi.exe`, no `.mjs`
   is left, the checkout's `dist\cli.mjs` and `.git` and the wrappers are gone,
   and `agi.exe`, the launcher, `agi.target` and an `install.ps1` receipt exist.
   `agi --version` works, `agi doctor` no longer sees a TypeScript install and a
   second `finish-upgrade --dry-run` succeeds.
3. A reinstall finds nothing to take over.
4. `-Uninstall` removes `agi.exe` and `agi.target`.

The script restores the user `PATH` registry value. `TestPRWorkflowRunners` in
`tools/release/config_test.go` pins the job to `windows-latest` and requires it
to run `handoff.ps1`.

`.github/workflows/handoff.yml` runs on every pull request on GitHub-hosted
`ubuntu-latest` and `macos-latest`. It builds the snapshot and installs
TypeScript agent-config with the TypeScript `install.sh` at `TS_REF` (every
item at user scope plus one project scope). It then takes that install over
with the Go `install.sh` one-liner from the snapshot, once with the default
folders and once with custom `AGENT_CONFIG_HOME` and `AGENT_CONFIG_BIN_DIR`,
and checks the swapped hooks, the removed checkout and wrappers and
`agi doctor`. `agi uninstall --yes` follows (the pre-install files come back
and the files the user edited are kept). A forced `finish-upgrade` failure
after the hook swap (a read-only hooks folder) must leave the `.mjs` hooks and
the TypeScript CLI working. Locally, after
`goreleaser release --snapshot --clean --skip=sign`, run
`go test ./tests/install/handoff/ -v -count=1 -handoff` (Node 22.13+, `git`
and network access, or `-ts-repo <local clone>`).

`.github/workflows/cutover.yml` runs on every pull request on GitHub-hosted
`ubuntu-latest` and `macos-latest` and rehearses the cutover merge with
`scripts/cutover/merge-rehearsal.sh`. The script clones TypeScript
agent-config read-only, merges its `main` with this repository
(`git merge --allow-unrelated-histories`), removes every Node file and pushes
the result without `--tags` to a local bare remote only, never to GitHub. It
checks that the remote lists only `v0.26.x` tags until `v0.30.0` is tagged on
the merged `main`, and that the `v0.30.0` tree holds no Node files except the
three `tools/golden/hookrec/*.mjs` hook recorders, allowed until the cutover
(the script prints a NOTE while they are; `STRICT=1` allows none). It also drops
the TypeScript-only `assets/statusline.sh`. A TypeScript 0.26 install that follows
`main` then runs `agent-config self-update --yes` and must report "the previous
version is still installed and working" and keep running. Finally the
`v0.26.0` `install.sh`, taken from the merged copy, installs TypeScript 0.26.0
with `AGENT_CONFIG_REF=v0.26.0`, and the Go `install.sh` one-liner takes it
over. Locally, start the release server on a snapshot (as above) and run the
script with `AGI_RELEASE_BASE_URL` set; without it the takeover step is
skipped. `TS_REPO`, `GO_REF` and `KEEP_WORK=1` adjust the run.
