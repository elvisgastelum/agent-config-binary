package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var refPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// ValidateRef accepts only release tags of the form vX.Y.Z.
func ValidateRef(ref string) error {
	if !refPattern.MatchString(ref) {
		return fmt.Errorf("TS_REF %q is not a release tag (vX.Y.Z); branches and commit hashes are refused because install.sh clones with git clone --branch", ref)
	}
	return nil
}

// ReadTSRef reads the first non-empty line of <root>/tools/golden/TS_REF and validates it.
func ReadTSRef(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "tools", "golden", "TS_REF"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line, ValidateRef(line)
		}
	}
	return "", errors.New("TS_REF is empty")
}

// git runs git with the given arguments and returns trimmed stdout.
func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	// cmd.Env stays nil: git inherits the environment (SSH agent, credentials) without
	// this package reading it; env reads belong to internal/paths.
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// peeledCommit extracts the commit a tag peels to from `git ls-remote` output:
// the refs/tags/<ref>^{} line when present (annotated tag), else the plain line.
func peeledCommit(lsRemote, ref string) (string, error) {
	plain, peeled := "", ""
	for _, line := range strings.Split(lsRemote, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		switch f[1] {
		case "refs/tags/" + ref:
			plain = f[0]
		case "refs/tags/" + ref + "^{}":
			peeled = f[0]
		}
	}
	if peeled != "" {
		return peeled, nil
	}
	if plain != "" {
		return plain, nil
	}
	return "", fmt.Errorf("tag not found: %s", ref)
}

// Checkout returns a checkout of the pinned tag and its package version.
// Without tsDir the tag is cloned into workDir/ts; with tsDir the existing
// checkout must be exactly the tag and clean.
func Checkout(repo, tsDir, ref, workDir string) (string, string, error) {
	if err := ValidateRef(ref); err != nil {
		return "", "", err
	}
	dir := tsDir
	if tsDir != "" {
		tag, err := git("-C", tsDir, "rev-parse", "refs/tags/"+ref+"^{commit}")
		if err != nil {
			return "", "", err
		}
		head, err := git("-C", tsDir, "rev-parse", "HEAD")
		if err != nil {
			return "", "", err
		}
		if tag != head {
			return "", "", fmt.Errorf("%s: HEAD %s is not tag %s (%s)", tsDir, head, ref, tag)
		}
		status, err := git("-C", tsDir, "status", "--porcelain")
		if err != nil {
			return "", "", err
		}
		if status != "" {
			return "", "", fmt.Errorf("%s has uncommitted changes", tsDir)
		}
	} else {
		out, err := git("ls-remote", "--tags", repo, "refs/tags/"+ref, "refs/tags/"+ref+"^{}")
		if err != nil {
			return "", "", err
		}
		want, err := peeledCommit(out, ref)
		if err != nil {
			return "", "", err
		}
		dir = filepath.Join(workDir, "ts")
		if _, err := git("-c", "advice.detachedHead=false", "clone", "--quiet", "--depth", "1", "--branch", ref, repo, dir); err != nil {
			return "", "", err
		}
		head, err := git("-C", dir, "rev-parse", "HEAD")
		if err != nil {
			return "", "", err
		}
		if head != want {
			return "", "", fmt.Errorf("cloned HEAD %s does not match tag %s commit %s", head, ref, want)
		}
	}
	version, err := readPackageVersion(dir)
	if err != nil {
		return "", "", err
	}
	if version != strings.TrimPrefix(ref, "v") {
		return "", "", fmt.Errorf("package.json version %s does not match TS_REF %s", version, ref)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "cli.mjs")); err != nil {
		return "", "", fmt.Errorf("dist/cli.mjs missing in %s: %w", dir, err)
	}
	return dir, version, nil
}

// readPackageVersion reads the "version" field of dir/package.json.
func readPackageVersion(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return "", err
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return "", fmt.Errorf("package.json: %w", err)
	}
	return pkg.Version, nil
}
