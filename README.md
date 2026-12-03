# agent-config-binary

agent-config (`agi`) rewritten in Go, with strict parity to the TypeScript 0.26.x CLI in
[elvisgastelum/agent-config](https://github.com/elvisgastelum/agent-config).

This repository is temporary: once the TypeScript repository is deprecated, the
`agent-config` name moves to the Go version. The Go module path is already
`github.com/elvisgastelum/agent-config`, so that rename needs no import rewrite.

Work is tracked in the Kaneo project RIG. Plan knowledge lives as text under `.plans`;
SQLite files are never committed.

## Build

`go build ./cmd/agi` gives a dev build whose `agi --version` prints `0.30.0-dev`.

Release builds inject the version with:

```sh
go build -ldflags "-X github.com/elvisgastelum/agent-config/internal/version.Version=X.Y.Z" ./cmd/agi
```
