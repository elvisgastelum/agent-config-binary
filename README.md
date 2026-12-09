# agent-config-binary

agent-config (`agi`) rewritten in Go, with strict parity to the TypeScript 0.26.x CLI in
[elvisgastelum/agent-config](https://github.com/elvisgastelum/agent-config).

This repository is temporary: once the TypeScript repository is deprecated, the
`agent-config` name moves to the Go version. The Go module path is already
`github.com/elvisgastelum/agent-config`, so that rename needs no import rewrite.

Work is tracked in the Kaneo project RIG. Plan knowledge lives as text under `.plans`;
SQLite files are never committed.

## Install

`agi doctor` prints this install line and link:

```sh
curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
```

https://github.com/elvisgastelum/agent-config#install

Until the cutover (RIG-76) that line installs the TypeScript CLI, which needs Node.

### From a git clone

The Go `agi` is built and installed from a clone with `make install`. It needs Go (the
version in `go.mod`) and `make`:

```sh
git clone https://github.com/elvisgastelum/agent-config-binary
cd agent-config-binary
git checkout <tag or main>
make install
```

The version comes from the git tag, so a clone needs its tags (`git fetch --tags`). See
[Build](docs/build.md) for the details and [Release](docs/release.md) for the release flow.
GitHub release publishing is parked until GitHub Actions minutes return.

## Docs

- [Build](docs/build.md)
- [CI](docs/ci.md)
- [Golden recorder](docs/golden.md)
- [Install](docs/install.md)
- [Release](docs/release.md)
