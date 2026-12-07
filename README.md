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

Until the cutover (RIG-76) that line installs the TypeScript CLI, which needs Node. The Go
`agi` is built from source for now: see [Build](docs/build.md).

## Docs

- [Build](docs/build.md)
- [Golden recorder](docs/golden.md)
