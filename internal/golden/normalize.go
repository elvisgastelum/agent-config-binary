package golden

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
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
		{"<STAMP>", "backup directory stamp (YYYY-MM-DDTHH-MM-SS-mmmZ)"},
		{"<TIMESTAMP>", "ISO 8601 timestamp"},
		{"<VERSION>", "TypeScript package version in version fields and 'at <version>' text"},
		{"<NODE_VERSION>", "node --version string"},
		{"<sha256>", "raw file digests replaced by digests of normalised content"},
	}
}

var (
	stampRe     = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z`)
	timestampRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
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
	s = stampRe.ReplaceAllString(s, "<STAMP>")
	s = timestampRe.ReplaceAllString(s, "<TIMESTAMP>")
	if n.versionJSON != nil {
		s = n.versionJSON.ReplaceAllString(s, `"version": "<VERSION>"`)
		s = n.versionAt.ReplaceAllString(s, "at <VERSION>")
	}
	if n.nodeVersion != "" {
		s = strings.ReplaceAll(s, n.nodeVersion, "<NODE_VERSION>")
	}
	return s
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
