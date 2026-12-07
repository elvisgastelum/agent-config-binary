// Package handofftest holds test helpers for the TypeScript hand-off: it materialises the
// install a golden tree recorded from the TypeScript 0.26 CLI and snapshots directories to
// compare before and after a take-over.
package handofftest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// version stands in for <VERSION> in a TypeScript tree: a 0.26 release.
const version = "0.26.0"

var stampRe = regexp.MustCompile(`<STAMP(?:-(\d+))?>`)

type entry struct {
	kind, mode, sha, target string
}

// Materialise writes the golden tree.txt of stepDir into home and project, with file contents
// from blobsDir, replacing <HOME>, <PROJECT>, <VERSION> and <STAMP-n> as the CLI tests do.
func Materialise(t testing.TB, home, project, stepDir, blobsDir string) {
	t.Helper()
	denormalise := func(s string) string {
		s = strings.NewReplacer("<HOME>", home, "<PROJECT>", project, "<VERSION>", version).Replace(s)
		return stampRe.ReplaceAllStringFunc(s, func(tok string) string {
			n := "1"
			if m := stampRe.FindStringSubmatch(tok); m[1] != "" {
				n = m[1]
			}
			return fmt.Sprintf("2000-01-01T00-00-00-%03sZ", n)
		})
	}
	hostPath := func(key string) string {
		key = denormalise(key)
		switch {
		case strings.HasPrefix(key, "HOME/"):
			return filepath.Join(home, key[len("HOME/"):])
		case strings.HasPrefix(key, "PROJECT/"):
			return filepath.Join(project, key[len("PROJECT/"):])
		}
		t.Fatalf("bad tree key %q", key)
		return ""
	}
	tree := parseTree(t, filepath.Join(stepDir, "tree.txt"))
	keys := make([]string, 0, len(tree))
	for k := range tree {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e, p := tree[k], hostPath(k)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		switch e.kind {
		case "dir":
			err = os.MkdirAll(p, 0o755)
		case "symlink":
			err = os.Symlink(denormalise(e.target), p)
		default:
			mode := os.FileMode(0o644)
			if e.mode == "0755" {
				mode = 0o755
			}
			blob, rerr := os.ReadFile(filepath.Join(blobsDir, e.sha))
			if rerr != nil {
				t.Fatal(rerr)
			}
			if err = os.WriteFile(p, []byte(denormalise(string(blob))), mode); err == nil {
				err = os.Chmod(p, mode)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func parseTree(t testing.TB, file string) map[string]entry {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]entry{}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		switch {
		case len(f) == 2 && f[1] == "dir":
			out[strings.TrimSuffix(f[0], "/")] = entry{kind: "dir"}
		case len(f) == 3 && f[1] == "symlink":
			out[f[0]] = entry{kind: "symlink", target: f[2]}
		case len(f) == 3:
			out[f[0]] = entry{kind: "file", mode: f[1], sha: f[2]}
		default:
			t.Fatalf("%s: bad line %q", file, line)
		}
	}
	return out
}

// Tree maps every directory, file and symlink under dirs (the dirs themselves included) by
// absolute path to "dir", "link:<target>" or "<mode>:<content>", for before and after
// comparisons. A dir that does not exist is skipped.
func Tree(t testing.TB, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range dirs {
		if _, err := os.Lstat(root); err != nil {
			continue
		}
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Lstat(p)
			if err != nil {
				return err
			}
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				target, err := os.Readlink(p)
				if err != nil {
					return err
				}
				out[p] = "link:" + target
			case info.IsDir():
				out[p] = "dir"
			default:
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				out[p] = info.Mode().String() + ":" + string(data)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}
