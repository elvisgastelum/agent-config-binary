// Package ops applies planned edits idempotently and records them in the manifest, so
// everything written can be undone. Each op records what it replaced (a backup file, or the
// previous frontmatter value); uninstall restores that only while the target still holds
// what agent-config wrote, and leaves anything changed since alone.
//
// Each op kind is handled by an unexported kindHandler registered in handlers; file, block
// and frontmatter live here, and further kinds register themselves the same way.
package ops
