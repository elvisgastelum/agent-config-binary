package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var semverTag = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func parseSemver(tag string) (maj, min, patch int, ok bool) {
	m := semverTag.FindStringSubmatch(tag)
	if m == nil {
		return 0, 0, 0, false
	}
	maj, _ = strconv.Atoi(m[1])
	min, _ = strconv.Atoi(m[2])
	patch, _ = strconv.Atoi(m[3])
	return maj, min, patch, true
}

// NewerPatch returns the highest tag with the same major.minor as tsRef and a higher patch.
func NewerPatch(tsRef string, tags []string) (string, bool) {
	maj, min, patch, ok := parseSemver(tsRef)
	if !ok {
		return "", false
	}
	best, found := "", false
	for _, t := range tags {
		tm, tn, tp, ok := parseSemver(t)
		if !ok || tm != maj || tn != min || tp <= patch {
			continue
		}
		patch, best, found = tp, t, true
	}
	return best, found
}

// HasTag reports whether tag v<version> exists.
func HasTag(version string, tags []string) bool {
	for _, t := range tags {
		if t == "v"+version {
			return true
		}
	}
	return false
}

// parseTags turns `git ls-remote --tags` output into tag names.
func parseTags(out string) []string {
	seen := map[string]bool{}
	var tags []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[1], "refs/tags/") {
			continue
		}
		t := strings.TrimSuffix(strings.TrimPrefix(f[1], "refs/tags/"), "^{}")
		if !seen[t] {
			seen[t] = true
			tags = append(tags, t)
		}
	}
	return tags
}

// PinCheck verifies TS_REF is still the newest patch and main's version is tagged.
func PinCheck(repo, ref string) (string, error) {
	if err := ValidateRef(ref); err != nil {
		return "", err
	}
	out, err := git("ls-remote", "--tags", repo)
	if err != nil {
		return "", err
	}
	tags := parseTags(out)
	if newer, ok := NewerPatch(ref, tags); ok {
		return "", fmt.Errorf("agent-config has %s, newer than TS_REF %s: record its golden case and move TS_REF", newer, ref)
	}
	tmp, err := os.MkdirTemp("", "agi-golden-pin-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	dir := filepath.Join(tmp, "main")
	if _, err := git("-c", "advice.detachedHead=false", "clone", "--quiet", "--depth", "1", "--branch", "main", repo, dir); err != nil {
		return "", err
	}
	version, err := readPackageVersion(dir)
	if err != nil {
		return "", err
	}
	if !HasTag(version, tags) {
		return "", fmt.Errorf("package.json on agent-config main is %s but tag v%s does not exist: push the tag", version, version)
	}
	maj, min, _, _ := parseSemver(ref)
	return fmt.Sprintf("ok: TS_REF %s, newest %d.%d.x tag %s, main package.json %s tagged", ref, maj, min, ref, version), nil
}
