package golden

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
)

// Rule documents one normalisation token.
type Rule struct {
	Token       string
	Description string
}

// Rules lists every token the normaliser can emit.
func Rules() []Rule {
	return []Rule{
		{"<HOME>", "sandbox HOME directory"},
		{"<PROJECT>", "sandbox project directory"},
		{"<BIN>", "sandbox PATH directory"},
		{"<TMP>", "sandbox root directory"},
		{"<TS>", "TypeScript checkout directory"},
		{"<NODE>", "real node binary path"},
		{"<STAMP>", "backup directory stamp (YYYY-MM-DDTHH-MM-SS-mmmZ); the first distinct stamp in a sandbox"},
		{"<STAMP-N>", "second and later groups of backup stamps in one sandbox; stamps registered by one command share a token"},
		{"<TIMESTAMP>", "ISO 8601 timestamp"},
		{"<VERSION>", "TypeScript package version in version fields and 'at <version>' text"},
		{"<NODE_VERSION>", "node --version string"},
		{"<GIT_BASH_PATH>", "the Git Bash path the Windows doctor check found (RIG-107)"},
		{"<SQLITE_RUNNER>", "the sqlite runner the Windows doctor check ran (RIG-107)"},
		{"<sha256>", "raw file digests replaced by digests of normalised content"},
	}
}

var (
	stampRe     = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z`)
	timestampRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
	// The Windows doctor checks (RIG-107) print the machine's Git Bash path and sqlite runner:
	// "found, C:\Program Files\Git\usr\bin\bash.exe" and "`python3 -m sqlite3` runs SELECT 1".
	gitBashPathRe  = regexp.MustCompile(`found, (?:[A-Za-z]:|/)[^\n"]*`)
	sqliteRunnerRe = regexp.MustCompile("`(?:sqlite3|python3 -m sqlite3|python -m sqlite3|py -3 -m sqlite3)` runs SELECT 1")
)

// Normalizer rewrites recorded text into environment-independent form.
// It is built per scenario and accumulates the sha map as files are seen.
type Normalizer struct {
	paths       *strings.Replacer
	versionJSON *regexp.Regexp
	versionAt   *regexp.Regexp
	nodeVersion string
	shas        map[string]string
	shaRepl     *strings.Replacer
	stamps      map[string]string
	stampGroups int
}

// WindowsPathForms returns the extra spellings a Windows program may print for the
// absolute path p, in order and without duplicates or p itself: the forward-slash form,
// the JSON-escaped form (every backslash doubled), and the backup volume forms (drive
// letter without the colon, then the rest, with slashes, with backslashes and JSON-escaped). A path
// without an "X:" drive prefix gets only the slash and JSON forms. Both \ and / are
// separators whatever the host OS, so this is testable anywhere.
func WindowsPathForms(p string) []string {
	if p == "" {
		return nil
	}
	back := strings.ReplaceAll(p, "/", `\`)
	fwd := strings.ReplaceAll(p, `\`, "/")
	cands := []string{fwd, strings.ReplaceAll(back, `\`, `\\`)}
	if len(p) >= 2 && p[1] == ':' && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') {
		rest := strings.TrimLeft(fwd[2:], "/")
		vol := string(p[0])
		if rest != "" {
			back := strings.ReplaceAll(rest, "/", `\`)
			// The backslash volume form also appears JSON-escaped, in the manifest and in
			// --json output (backups\\<stamp>\\C\\Users\\...).
			cands = append(cands, vol+"/"+rest, vol+`\`+back, vol+`\\`+strings.ReplaceAll(back, `\`, `\\`))
		} else {
			cands = append(cands, vol)
		}
	}
	var out []string
	for _, c := range cands {
		if c != p && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// NewNormalizer builds a normaliser for one sandbox root. An empty tsVersion
// disables the <VERSION> rules.
func NewNormalizer(root, tsDir, nodeBin, tsVersion, nodeVersion string) *Normalizer {
	type needle struct{ s, token string }
	var needles []needle
	seen := map[string]bool{}
	add := func(p, token string) {
		if p == "" {
			return
		}
		forms := []string{p}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			forms = append(forms, real)
		}
		if runtime.GOOS == "windows" {
			for _, f := range forms {
				forms = append(forms, WindowsPathForms(f)...)
			}
		}
		for _, f := range forms {
			for _, n := range []string{f, strings.TrimPrefix(f, "/")} {
				if n != "" && n != "/" && !seen[n] {
					seen[n] = true
					needles = append(needles, needle{n, token})
				}
			}
		}
	}
	add(filepath.Join(root, "home"), "<HOME>")
	add(filepath.Join(root, "project"), "<PROJECT>")
	add(filepath.Join(root, "bin"), "<BIN>")
	add(root, "<TMP>")
	add(tsDir, "<TS>")
	add(nodeBin, "<NODE>")
	sort.SliceStable(needles, func(i, j int) bool {
		if len(needles[i].s) != len(needles[j].s) {
			return len(needles[i].s) > len(needles[j].s)
		}
		return needles[i].s < needles[j].s
	})
	pairs := make([]string, 0, len(needles)*2)
	for _, n := range needles {
		pairs = append(pairs, n.s, n.token)
	}
	norm := &Normalizer{
		paths:       strings.NewReplacer(pairs...),
		nodeVersion: nodeVersion,
		shas:        map[string]string{},
		stamps:      map[string]string{},
	}
	if tsVersion != "" {
		q := regexp.QuoteMeta(tsVersion)
		norm.versionJSON = regexp.MustCompile(`"version":\s*"` + q + `"`)
		norm.versionAt = regexp.MustCompile(`\bat v?` + q + `\b`)
	}
	return norm
}

// base applies rules 1-4.
func (n *Normalizer) base(s string) string {
	s = n.paths.Replace(s)
	s = stampRe.ReplaceAllStringFunc(s, n.stampToken)
	s = timestampRe.ReplaceAllString(s, "<TIMESTAMP>")
	s = gitBashPathRe.ReplaceAllString(s, "found, <GIT_BASH_PATH>")
	s = sqliteRunnerRe.ReplaceAllString(s, "`<SQLITE_RUNNER>` runs SELECT 1")
	if n.versionJSON != nil {
		s = n.versionJSON.ReplaceAllString(s, `"version": "<VERSION>"`)
		s = n.versionAt.ReplaceAllString(s, "at <VERSION>")
	}
	if n.nodeVersion != "" {
		s = strings.ReplaceAll(s, n.nodeVersion, "<NODE_VERSION>")
	}
	return s
}

// nextStampToken returns <STAMP> for the first group of stamps and <STAMP-N> after it.
func (n *Normalizer) nextStampToken() string {
	n.stampGroups++
	if n.stampGroups == 1 {
		return "<STAMP>"
	}
	return fmt.Sprintf("<STAMP-%d>", n.stampGroups)
}

// stampToken maps a backup stamp to its token; an unregistered stamp starts its own group.
func (n *Normalizer) stampToken(stamp string) string {
	if tok, ok := n.stamps[stamp]; ok {
		return tok
	}
	tok := n.nextStampToken()
	n.stamps[stamp] = tok
	return tok
}

// LearnStamps registers every unseen backup stamp found in texts (one step, so one CLI
// command) under one shared token: the TS CLI stamps each backed-up file with its own clock
// reading, so one command can land in one or several stamp directories.
func (n *Normalizer) LearnStamps(texts ...string) {
	var found []string
	for _, t := range texts {
		for _, st := range stampRe.FindAllString(t, -1) {
			if _, ok := n.stamps[st]; !ok {
				found = append(found, st)
			}
		}
	}
	if len(found) == 0 {
		return
	}
	tok := n.nextStampToken()
	for _, st := range found {
		n.stamps[st] = tok
	}
}

// StampFor returns the lexically smallest real stamp registered under token, such as
// "<STAMP-2>"; false when nothing is registered under it.
func (n *Normalizer) StampFor(token string) (string, bool) {
	best, found := "", false
	for st, tok := range n.stamps {
		if tok == token && (!found || st < best) {
			best, found = st, true
		}
	}
	return best, found
}

// Text applies every rule, including the accumulated sha map.
func (n *Normalizer) Text(s string) string {
	s = n.base(s)
	if n.shaRepl != nil {
		s = n.shaRepl.Replace(s)
	}
	return s
}

// Learn records rawSHA -> sha of the base-normalised content for a file.
func (n *Normalizer) Learn(raw []byte) {
	rawSum := sha256Hex(raw)
	normSum := sha256Hex([]byte(n.base(string(raw))))
	if rawSum == normSum {
		return
	}
	n.shas[rawSum] = normSum
	keys := make([]string, 0, len(n.shas))
	for k := range n.shas {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys)*2)
	for _, k := range keys {
		pairs = append(pairs, k, n.shas[k])
	}
	n.shaRepl = strings.NewReplacer(pairs...)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
