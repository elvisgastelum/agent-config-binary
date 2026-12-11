# Known differences

Lists the places where the Go CLI deliberately deviates from the goldens recorded
from the TypeScript CLI (`testdata/golden/base`). `internal/golden` replays a
scenario and fails on every difference that is not listed here.

## Format

Each `*.yaml` file in this directory holds a `differences` list. Every entry has
three required fields and no others:

- `path`: the key pattern to match (see below).
- `reason`: why Go output differs.
- `decision`: the plan decision that allows it, such as `parity`.

```yaml
differences:
  - path: brief-user-claude/01-apply/stdout
    reason: Go prints the managed block count in singular form
    decision: parity
```

An empty file or no file means no known differences. Unknown fields, empty
fields and invalid patterns are errors.

## Keys

A difference has a key:

- `<scenario>/<step>/<file>` for `stdout`, `stderr`, `exit_code`, `config.json`
  and `manifest.json`.
- `<scenario>/<step>/<HOME|PROJECT>/<relative path>` for tree entries. Directories
  have no trailing slash.

A difference is `differs`, `missing` (in the golden, not produced) or `extra`
(produced, not in the golden).

## Matching

A pattern is split on `/`. A `**` segment matches zero or more segments; every
other segment is matched with `path.Match` (`*`, `?`, `[...]`). For example
`brief-*/01-apply/HOME/**` covers every tree entry under HOME in those steps.
When several entries match a difference, the first one wins.

## Scope and stale entries

An entry is in scope for a replay when its first segment matches the scenario
name (`path.Match`, or `**`). An in-scope entry that matched no difference of
that replay is stale and fails the test: delete it. Entries for other scenarios
are ignored.

## OS-specific files

A file may start with a top-level `goos` list of `linux`, `darwin` or `windows`
(any other value is a load error). When the list is non-empty and the OS running
the tests is not in it, the file's entries are validated but not loaded, so they
neither match differences nor count as stale. A file without `goos` applies on
every OS.

Files with `goos: [windows]` (named `*-windows.yaml`) list how the Windows
goldens (`testdata/golden/windows`) differ from Go's output on Linux and macOS.
`TestWindowsGoldensJustified` loads them on Linux and macOS; on Windows
`TestReplayRealAgi` replays the Windows goldens with no differences list.

```yaml
goos: [windows]
differences:
  - path: commit-user-claude/*/HOME/.local/share/**
    reason: Missing on Windows
    decision: docs/windows.md
```
