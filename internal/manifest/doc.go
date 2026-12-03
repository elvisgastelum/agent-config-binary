// Package manifest is the installed-state file: the operation types agent-config plans, the
// records it saves for what it installed, and the backups taken before overwriting a file. A
// loaded record keeps member order, unknown fields and mistyped values, so saving a manifest
// written by another version changes nothing but what the caller edits.
package manifest
