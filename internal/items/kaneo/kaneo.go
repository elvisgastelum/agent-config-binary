// Package kaneo is the kaneo catalog item: the work-tracking skill, its always-on rules, the
// kaneo MCP server and the cheap kaneo-scribe agent that saves tickets. It ports catalog.ts
// (the item, its ops and the MCP server op) and kaneo.ts of the 0.26.0 CLI; the multi-line
// texts render from content/kaneo.
package kaneo

import (
	"encoding/hex"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func init() { catalog.Register(Item()) }

// mcpServer is the name of the Kaneo MCP server in every runtime's config (kaneo.ts KANEO_MCP).
const mcpServer = "kaneo"

// Epic marks (kaneo.ts EPIC_LABEL, EPIC_LABEL_COLOR, EPIC_LINE).
const (
	epicLabel      = "epic"
	epicLabelColor = "#8B5CF6"
	epicLine       = "Epic:"
)

// ScribeDescription is the scribe's description (kaneo.ts SCRIBE_DESCRIPTION).
const ScribeDescription = "Kaneo ticket clerk on a cheap model. Creates, updates, labels, relates and comments Kaneo tasks exactly as specified, or summarizes the board, and replies with identifiers and task IDs. Never plans or estimates."

// legacyBlock is the block that the standalone kaneo-work-tracking-skill installer wrote;
// replaced in place (catalog.ts KANEO_LEGACY_BLOCK).
var legacyBlock = [2]string{
	"<!-- BEGIN kaneo-work-tracking-skill: managed by install.sh, edits inside this block are overwritten -->",
	"<!-- END kaneo-work-tracking-skill -->",
}

var urlSchemeDefault = map[string]string{"http": "80", "https": "443"}

var dashboardOrAPI = regexp.MustCompile(`/(dashboard|api)(/.*)?$`)

var trailingSlashes = regexp.MustCompile(`/+$`)

// BaseURL is the Kaneo web base URL, from what the user typed or an MCP endpoint; false when
// the input is not an http or https URL. A pasted dashboard or MCP link keeps only the part
// before /dashboard or /api, so a Kaneo served under a sub-path still works; query and
// fragment never belong to the base (kaneo.ts kaneoBaseUrl).
//
// It follows the WHATWG URL parser for http and https the way JavaScript's new URL does: dot
// segments resolve, backslashes separate path segments, missing or extra slashes after the
// scheme are ignored, the port is decimal and a default port is dropped, and an IPv4 host in
// any numeric form (127.1, 0x7f.1) becomes dotted decimal. Non-ASCII (internationalized) hosts
// are refused rather than converted to punycode, as that needs golang.org/x/net/idna.
func BaseURL(raw string) (string, bool) {
	trimmed := strings.TrimFunc(strings.TrimFunc(raw, isJSSpace), func(r rune) bool { return r <= 0x20 })
	s := strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(trimmed)
	colon := strings.IndexByte(s, ':')
	if colon < 1 || !isSchemeName(s[:colon]) {
		return "", false
	}
	scheme := strings.ToLower(s[:colon])
	if scheme != "https" && scheme != "http" {
		return "", false
	}
	rest := strings.TrimLeft(s[colon+1:], "/\\")
	end := strings.IndexAny(rest, "/\\?#")
	authority, tail := rest, ""
	if end >= 0 {
		authority, tail = rest[:end], rest[end:]
	}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	hostPart, port := authority, ""
	if i := strings.LastIndexByte(authority, ':'); i >= 0 && !strings.HasSuffix(authority, "]") {
		hostPart, port = authority[:i], authority[i+1:]
	}
	host, ok := parseHost(hostPart)
	if !ok {
		return "", false
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n > 65535 || strings.Trim(port, "0123456789") != "" {
			return "", false
		}
		if p := strconv.Itoa(n); p != urlSchemeDefault[scheme] {
			host += ":" + p
		}
	}
	p := trailingSlashes.ReplaceAllString(dashboardOrAPI.ReplaceAllString(parsePath(tail), ""), "")
	return scheme + "://" + host + p, true
}

func isSchemeName(s string) bool {
	for i, r := range s {
		alpha := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		other := r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'
		if !alpha && (i == 0 || !other) {
			return false
		}
	}
	return s != ""
}

// parseHost is the WHATWG host parser for special schemes, without IDNA.
func parseHost(h string) (string, bool) {
	if strings.HasPrefix(h, "[") {
		if !strings.HasSuffix(h, "]") {
			return "", false
		}
		addr, err := netip.ParseAddr(h[1 : len(h)-1])
		if err != nil || !addr.Is6() || addr.Zone() != "" {
			return "", false
		}
		if addr.Is4In6() {
			// WHATWG writes the embedded IPv4 as two hex groups, not dotted decimal.
			b := addr.As16()
			s := addr.String()
			return "[" + s[:strings.LastIndexByte(s, ':')+1] + strconv.FormatUint(uint64(b[12])<<8|uint64(b[13]), 16) + ":" +
				strconv.FormatUint(uint64(b[14])<<8|uint64(b[15]), 16) + "]", true
		}
		return "[" + addr.String() + "]", true
	}
	if strings.Contains(h, "%") {
		d, err := url.PathUnescape(h)
		if err != nil {
			return "", false
		}
		h = d
	}
	h = strings.ToLower(h)
	for i := 0; i < len(h); i++ {
		if h[i] >= 0x80 {
			return "", false
		}
	}
	if h == "" || strings.ContainsAny(h, " #%/:<>?@[\\]^|\x7f") || strings.IndexFunc(h, func(r rune) bool { return r < 0x20 }) >= 0 {
		return "", false
	}
	parts := strings.Split(h, ".")
	last := parts[len(parts)-1]
	if last == "" && len(parts) > 1 {
		last = parts[len(parts)-2]
	}
	if last != "" && strings.Trim(last, "0123456789") == "" || isHexNumber(last) {
		return parseIPv4(parts)
	}
	return h, true
}

func isHexNumber(s string) bool {
	return len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') && strings.Trim(s[2:], "0123456789abcdefABCDEF") == ""
}

// parseIPv4 is the WHATWG IPv4 parser: 1-4 parts, the last one filling the remaining bytes.
func parseIPv4(parts []string) (string, bool) {
	if parts[len(parts)-1] == "" && len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 4 {
		return "", false
	}
	nums := make([]uint64, len(parts))
	for i, part := range parts {
		base, digits := 10, part
		switch {
		case isHexNumber(part) || part == "0x" || part == "0X":
			base, digits = 16, part[2:]
		case len(part) > 1 && part[0] == '0':
			base, digits = 8, part[1:]
		}
		if part == "" {
			return "", false
		}
		n := uint64(0)
		if digits != "" {
			var err error
			if n, err = strconv.ParseUint(digits, base, 64); err != nil {
				return "", false
			}
		}
		nums[i] = n
	}
	for _, n := range nums[:len(nums)-1] {
		if n > 255 {
			return "", false
		}
	}
	last := nums[len(nums)-1]
	if last >= uint64(1)<<(8*(5-len(nums))) {
		return "", false
	}
	ip := last
	for i, n := range nums[:len(nums)-1] {
		ip += n << (8 * (3 - i))
	}
	return strconv.FormatUint(ip>>24, 10) + "." + strconv.FormatUint(ip>>16&255, 10) + "." +
		strconv.FormatUint(ip>>8&255, 10) + "." + strconv.FormatUint(ip&255, 10), true
}

// parsePath resolves the path of a special-scheme URL (tail starts at the path, query or
// fragment) the way WHATWG does, percent-encoding with its path set.
func parsePath(tail string) string {
	if end := strings.IndexAny(tail, "?#"); end >= 0 {
		tail = tail[:end]
	}
	if tail == "" {
		return "/"
	}
	var out []string
	in := strings.Split(strings.NewReplacer("\\", "/").Replace(tail[1:]), "/")
	for i, seg := range in {
		isLast := i == len(in)-1
		switch lower := strings.ToLower(seg); lower {
		case "..", ".%2e", "%2e.", "%2e%2e":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			if isLast {
				out = append(out, "")
			}
		case ".", "%2e":
			if isLast {
				out = append(out, "")
			}
		default:
			out = append(out, encodePathSegment(seg))
		}
	}
	return "/" + strings.Join(out, "/")
}

// encodePathSegment percent-encodes the WHATWG path set: C0 controls, DEL, space, ", #, <, >,
// ?, backtick, {, }, ^ and every non-ASCII byte.
func encodePathSegment(seg string) string {
	var b strings.Builder
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if c < 0x21 || c > 0x7e || strings.IndexByte("\"#<>?`{}^", c) >= 0 {
			b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// isJSSpace reports whether r is white space or a line terminator to JavaScript's trim.
func isJSSpace(r rune) bool {
	switch r {
	case 0x85:
		return false
	case 0xFEFF:
		return true
	}
	return strings.TrimSpace(string(r)) == ""
}

var loopback = regexp.MustCompile(`^(localhost|127\.\d+\.\d+\.\d+|\[::1\])$`)

// URLWarning warns about a base URL that would send Kaneo MCP traffic, and its credentials,
// unencrypted; "" means none (kaneo.ts kaneoUrlWarning).
func URLWarning(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if strings.EqualFold(u.Scheme, "http") && !loopback.MatchString(host) {
		return base + " is not https: Kaneo MCP traffic, including any credentials, is sent unencrypted"
	}
	return ""
}

// MCPURL is the Kaneo MCP endpoint of a base URL (kaneo.ts kaneoMcpUrl).
func MCPURL(base string) string { return base + "/api/mcp" }

var toolNames = []string{
	"whoami",
	"list_workspaces",
	"list_projects",
	"get_project",
	"list_project_columns",
	"list_tasks",
	"get_task",
	"search",
	"create_task",
	"update_task",
	"update_task_status",
	"move_task",
	"update_task_assignee",
	"update_task_due_date",
	"list_workspace_labels",
	"create_label",
	"attach_label_to_task",
	"detach_label_from_task",
	"get_task_relations",
	"create_task_relation",
	"delete_task_relation",
	"list_task_comments",
	"create_task_comment",
	"list_workspace_members",
}

// Tools returns the Kaneo MCP tools the scribe may call, as Claude Code lists them by name
// (kaneo.ts KANEO_TOOLS). It returns a fresh slice on each call.
func Tools() []string {
	out := make([]string, len(toolNames))
	for i, t := range toolNames {
		out[i] = "mcp__" + mcpServer + "__" + t
	}
	return out
}

type skillData struct {
	Skill, ReadFast, Scribe, ScribeModel                 string
	EpicTitlePrefix, EpicLabel, EpicLabelColor, EpicLine string
	TouchesLine, WaveRule                                string
}

// SkillMarkdown returns the work-tracking skill for a runtime (kaneo.ts kaneoSkillMarkdown).
func SkillMarkdown(runtime tiers.Runtime, scribeModel string) string {
	return content.MustRender("kaneo/skill.md.tmpl", skillData{
		Skill: content.KaneoSkill, ReadFast: content.Call(runtime, "ladder-read-fast"),
		Scribe: content.Call(runtime, content.Scribe), ScribeModel: scribeModel,
		EpicTitlePrefix: content.EpicTitlePrefix, EpicLabel: epicLabel, EpicLabelColor: epicLabelColor,
		EpicLine: epicLine, TouchesLine: content.TouchesLine, WaveRule: content.WaveRule,
	}) + "\n"
}

type blockData struct{ MCP, Skill, Scribe string }

// InstructionsBlock returns the always-on block; runtimes that share one file (a project's
// AGENTS.md) are all named (kaneo.ts kaneoInstructionsBlock).
func InstructionsBlock(runtimes []tiers.Runtime) string {
	var scribe string
	if len(runtimes) == 1 {
		scribe = content.Call(runtimes[0], content.Scribe)
	} else {
		parts := make([]string, len(runtimes))
		for i, r := range runtimes {
			parts[i] = tiers.RuntimeLabels[r] + ": " + content.Call(r, content.Scribe)
		}
		scribe = "the `" + content.Scribe + "` agent (" + strings.Join(parts, "; ") + ")"
	}
	return content.MustRender("kaneo/block.md.tmpl", blockData{MCP: mcpServer, Skill: content.KaneoSkill, Scribe: scribe})
}

// ScribeBody returns the scribe's prompt (kaneo.ts SCRIBE_BODY).
func ScribeBody() string {
	return content.MustRender("kaneo/scribe.md.tmpl", blockData{MCP: mcpServer}) + "\n"
}

// Outputs lists every text the kaneo item renders from content/kaneo.
func Outputs() []content.Output {
	return []content.Output{
		{Kind: content.KindSkill, Name: content.KaneoSkill, Template: "kaneo/skill.md.tmpl"},
		{Kind: content.KindBlock, Name: content.KaneoItem, Template: "kaneo/block.md.tmpl"},
		{Kind: content.KindAgent, Name: content.Scribe, Template: "kaneo/scribe.md.tmpl"},
	}
}

// scribeAgent is the kaneo-scribe agent (catalog.ts SCRIBE_AGENT). Pi keeps MCP tools
// undeclared (codemode exposure); tool_search loads only those, so the scribe reaches Kaneo
// without read, edit, bash or codemode (whose scripts can run bash).
func scribeAgent() catalog.Agent {
	return catalog.Agent{
		Name:         content.Scribe,
		Description:  ScribeDescription,
		Body:         ScribeBody(),
		ClaudeTools:  Tools(),
		OpencodeDeny: []string{"edit", "bash", "task"},
		CodexSandbox: "read-only",
		PiTools:      []string{"tool_search"},
	}
}

// opencodeConfigPath is opencode.jsonc when the directory has one, else opencode.json
// (runtimes.ts opencodeConfigPath).
func opencodeConfigPath(dir string) string {
	jsonc := filepath.Join(dir, "opencode.jsonc")
	if _, err := os.Stat(jsonc); err == nil {
		return jsonc
	}
	return filepath.Join(dir, "opencode.json")
}

// mcpOp is the op that adds the kaneo MCP server to a runtime's config (catalog.ts kaneoMcpOp).
func mcpOp(p paths.Paths, runtime tiers.Runtime, project, mcpURL string) manifest.Op {
	op := manifest.Op{Runtime: runtime, Component: "catalog", Label: "kaneo MCP server " + mcpURL}
	str := jsonc.NewString
	switch runtime {
	case tiers.Claude:
		op.Kind = manifest.KindJSONSet
		op.Path = p.ClaudeJSONPath()
		if project != "" {
			op.Path = filepath.Join(project, ".mcp.json")
		}
		op.Pointer = []string{"mcpServers", mcpServer}
		op.Value = jsonc.NewObject(jsonc.Member{Key: "type", Value: str("http")}, jsonc.Member{Key: "url", Value: str(mcpURL)})
	case tiers.OpenCode:
		dir := p.OpencodeDir()
		if project != "" {
			dir = project
		}
		op.Kind = manifest.KindJSONSet
		op.Path = opencodeConfigPath(dir)
		op.Pointer = []string{"mcp", mcpServer}
		op.Value = jsonc.NewObject(
			jsonc.Member{Key: "enabled", Value: jsonc.NewBool(true)},
			jsonc.Member{Key: "type", Value: str("remote")},
			jsonc.Member{Key: "url", Value: str(mcpURL)},
		)
	case tiers.Codex:
		table := "[mcp_servers." + mcpServer + "]"
		dir := p.CodexDir()
		if project != "" {
			dir = filepath.Join(project, ".codex")
		}
		op.Kind = manifest.KindBlock
		op.Path = filepath.Join(dir, "config.toml")
		op.Content = table + "\nurl = " + jsonc.Marshal(str(mcpURL))
		op.Markers = manifest.Markers{catalog.BlockMarkers(content.KaneoItem, true)}
		op.Conflict = table
	case tiers.Pi:
		op.Kind = manifest.KindJSONSet
		op.Path = filepath.Join(p.PiDir(), "mcp.json")
		if project != "" {
			op.Path = filepath.Join(project, ".pi", "mcp.json")
		}
		op.Pointer = []string{"mcpServers", mcpServer}
		op.Value = jsonc.NewObject(jsonc.Member{Key: "url", Value: str(mcpURL)})
	}
	return op
}

// readJSON parses a config file, or nil when it is missing or holds no value; a syntax error
// keeps the partial tree (jsonc-parser tolerates errors).
func readJSON(path string) *jsonc.Value {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, errs := jsonc.Parse(string(text), &jsonc.ParseOptions{AllowTrailingComma: true})
	_ = errs // like jsonc-parser, keep the partial tree a syntax error leaves behind
	return v
}

// discover returns the URL already configured on this machine, from the first of Claude Code,
// OpenCode and Pi that has the kaneo server (catalog.ts discover).
func discover(p paths.Paths) map[string]string {
	for _, f := range []struct {
		path    string
		pointer []string
	}{
		{p.ClaudeJSONPath(), []string{"mcpServers", mcpServer, "url"}},
		{opencodeConfigPath(p.OpencodeDir()), []string{"mcp", mcpServer, "url"}},
		{filepath.Join(p.PiDir(), "mcp.json"), []string{"mcpServers", mcpServer, "url"}},
	} {
		root := readJSON(f.path)
		if root == nil {
			continue
		}
		if v, ok := jsonc.GetAt(root, f.pointer); ok && v.Kind == jsonc.String {
			if base, ok := BaseURL(v.Str); ok && base != "" {
				return map[string]string{"url": base}
			}
			return map[string]string{}
		}
	}
	return map[string]string{}
}

// Item is the kaneo catalog item (catalog.ts kaneo).
func Item() catalog.Item {
	return catalog.Item{
		ID:          content.KaneoItem,
		Title:       "Kaneo work tracking",
		Description: "kaneo-work-tracking skill, always-on rules, the kaneo MCP server and a cheap kaneo-scribe agent that saves tickets",
		Settings: []catalog.Setting{{
			Key:         "url",
			Flag:        "url",
			Message:     "Kaneo base URL",
			Placeholder: "https://kaneo.example.com",
			Normalize:   BaseURL,
			Warning:     URLWarning,
		}},
		Discover: discover,
		Ops:      ops,
	}
}

func ops(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
	tm := ctx.Config.Tiers[runtime]
	where := catalog.LayoutFor(ctx.Paths, runtime, entry.Project)
	model := catalog.ModelName(runtime, tm, "", "")
	scribePath, scribeContent := catalog.RenderAgent(runtime, where.Agents, tm, scribeAgent())
	// Runtimes that share this file (AGENTS.md in a project) get one block naming them all, so
	// its text does not depend on which runtime planned it.
	var sharing []tiers.Runtime
	for _, r := range entry.Runtimes {
		if catalog.LayoutFor(ctx.Paths, r, entry.Project).Instructions == where.Instructions {
			sharing = append(sharing, r)
		}
	}
	list := []manifest.Op{
		{
			Kind:      manifest.KindFile,
			Runtime:   runtime,
			Component: "catalog",
			Path:      filepath.Join(where.Skills, content.KaneoSkill, "SKILL.md"),
			Content:   catalog.Compose(ctx, content.KaneoItem, entry.Project, runtime, SkillMarkdown(runtime, model)),
			Label:     "kaneo skill " + content.KaneoSkill,
		},
		{
			Kind:      manifest.KindFile,
			Runtime:   runtime,
			Component: "catalog",
			Path:      scribePath,
			Content:   scribeContent,
			Label:     "kaneo agent " + content.Scribe + " (" + model + ")",
		},
		{
			Kind:      manifest.KindBlock,
			Runtime:   runtime,
			Component: "catalog",
			Path:      where.Instructions,
			Content:   InstructionsBlock(sharing),
			Markers:   manifest.Markers{catalog.BlockMarkers(content.KaneoItem, false), legacyBlock},
			Label:     "kaneo instructions block",
		},
	}
	if base, _ := entry.Settings.Get("url"); base != "" {
		list = append(list, mcpOp(ctx.Paths, runtime, entry.Project, MCPURL(base)))
	}
	return list
}
