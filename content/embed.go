// Package content holds the Markdown templates behind every text the tool installs. Each
// item keeps its templates under content/<item>/*.md.tmpl; text used by more than one output
// lives in content/shared as fragments that contain only {{define}} blocks. Template and
// directory names never start with "_" or ".", so //go:embed picks all of them up.
package content

import "embed"

// FS holds every template, rooted at the content directory: "ladder/skill.md.tmpl",
// "shared/team.md.tmpl".
//
//go:embed *
var FS embed.FS
