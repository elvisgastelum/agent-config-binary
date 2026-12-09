# Build

`go build ./cmd/agi` gives a dev build whose `agi --version` prints `0.30.0-dev`.

Release builds inject the version with:

```sh
go build -ldflags "-X github.com/elvisgastelum/agent-config/internal/version.Version=X.Y.Z" ./cmd/agi
```

## make

The root `Makefile` builds and installs the same binary. It needs Go (the version
in `go.mod`) and `make`. Targets:

| Target | Does |
| --- | --- |
| `build` | Writes the binary to `OUT` (`./agi`). |
| `install` | Builds, then installs `agi` into `BINDIR`. Also creates `agent-config` and `model-ladder` symlinks to it. An existing file at either alias path that is not a symlink to `agi` is left alone, with a warning. |
| `uninstall` | Removes `agi` and those symlinks from `BINDIR`. |
| `test` | Runs `go vet ./...` and `go test ./...`. |
| `clean` | Removes the build output. |

Variables, set on the command line (`make install PREFIX=/usr/local`):

| Variable | Default | Meaning |
| --- | --- | --- |
| `PREFIX` | `$(HOME)/.local` | Install root. `agi` lands in `$(PREFIX)/bin/agi`. |
| `BINDIR` | `$(PREFIX)/bin` | Directory for `agi` and its aliases. |
| `DESTDIR` | empty | Staging root in front of the install paths, for packagers. |
| `OUT` | `agi` | Build output path. |
| `GO` | `go` | Go command. |
| `VERSION` | from git tags | Version injected into the binary. Set `VERSION=1.2.3` to override, or `VERSION=` to force the dev version. |

The version follows GoReleaser's `{{ .Version }}`, read from git tags:

| Git state | `agi --version` |
| --- | --- |
| HEAD exactly on the clean tag `v0.30.0-alpha.1` | `0.30.0-alpha.1` |
| Commits after that tag | `0.30.0-alpha.1+3.gabc1234`: commits since the tag, then the short commit. `.dirty` is appended with uncommitted changes. |
| No tag in the history, such as a shallow clone or a tarball | `0.30.0-dev`. Run `git fetch --tags` to get the real version. |

The flags match [`.goreleaser.yaml`](../.goreleaser.yaml): `CGO_ENABLED=0`,
`-trimpath`, `-s -w`, and `-X internal/version.Version`.

Examples:

```sh
make install PREFIX=/usr/local      # the install step may need sudo
make uninstall PREFIX=/usr/local
make install PREFIX=$(mktemp -d)    # try an install somewhere disposable
make install VERSION=1.2.3          # set the version by hand
```

`make install` writes no install receipt (`install.sh` does), so `agi` treats the
binary as an unknown-channel install for self-update, unless an earlier `install.sh`
install left a receipt in the same directory: `make install` and `make uninstall`
leave that receipt as it is. To update, run `git pull && make install`.

A test covers the Makefile: `go test ./tests/make/`.
