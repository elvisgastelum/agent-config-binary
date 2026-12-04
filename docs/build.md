# Build

`go build ./cmd/agi` gives a dev build whose `agi --version` prints `0.30.0-dev`.

Release builds inject the version with:

```sh
go build -ldflags "-X github.com/elvisgastelum/agent-config/internal/version.Version=X.Y.Z" ./cmd/agi
```
