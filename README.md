# agent-config-binary

agent-config (`agi`) rewritten in Go, with strict parity to the TypeScript 0.26.x CLI in
[elvisgastelum/agent-config](https://github.com/elvisgastelum/agent-config).

This repository is temporary: once the TypeScript repository is deprecated, the
`agent-config` name moves to the Go version. The Go module path is already
`github.com/elvisgastelum/agent-config`, so that rename needs no import rewrite.

Work is tracked in the Kaneo project RIG. Plan knowledge lives as text under `.plans`;
SQLite files are never committed. To reach Kaneo from an agent in a clone, run
`cp .mcp.json.example .mcp.json` (`.mcp.json` is ignored by git).

## Install

`agi doctor` prints this install line and link:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

https://github.com/elvisgastelum/agent-config#install

Until the cutover (RIG-76) that line installs the TypeScript CLI, which needs Node.

### From a git clone

The Go `agi` is built and installed from a clone with `make install`. It needs Go (the
version in `go.mod`), `git` and `make`:

```sh
git clone https://github.com/elvisgastelum/agent-config-binary
cd agent-config-binary
git checkout <tag or main>
make install
```

The version comes from the git tag, so a clone needs its tags (`git fetch --tags`). See
[Build](docs/build.md) for the details and [Release](docs/release.md) for the release flow.
There is no stable release yet, so for now install a pre-release with
`install.sh --pre`, or with `git clone` + `make install`.

| Platform | `git clone` + `make install` | Homebrew cask | `install.sh` |
| --- | --- | --- | --- |
| Linux | yes | no | yes, once releases are published |
| macOS | yes | yes, once a stable release is published | yes, once releases are published |
| Windows | yes, from Git Bash; `.exe` naming and PATH unverified (RIG-62) | no | no |

Building from source needs Go (1.27+, from `go.mod`), `git` and `make`.

## Upgrading from the TypeScript CLI

One manual command per machine. Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

Windows:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1)))
```

It installs `agi` and, when it finds a TypeScript 0.26 install, runs `agi finish-upgrade --yes` itself.

`agi` refuses a layout older than 0.26. Update TypeScript first, then run the Go installer:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/v0.26.0/install.sh | AGENT_CONFIG_REF=v0.26.0 bash
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

Breaking change: every machine runs the upgrade once, and 0.26 cannot read the rewritten records. Teammates upgrade `agi` before re-applying a repo, because project hooks call `agi`. Homebrew, AUR and Scoop get stable releases only; opt in to pre-releases with `install.sh --pre` or `install.ps1 -Pre`. See [Upgrading](docs/upgrading.md).

## Docs

- [Build](docs/build.md)
- [CI](docs/ci.md)
- [Golden recorder](docs/golden.md)
- [Install](docs/install.md)
- [Intentional differences](docs/intentional-differences.md)
- [Release](docs/release.md)
- [Upgrading](docs/upgrading.md)
