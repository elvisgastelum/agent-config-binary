package brief_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const goldenBase = "../../../testdata/golden/base"

// treeEntry is one line of a tree.txt without its path: "dir", "symlink\t<target>" or "<mode>\t<sha256>".
type treeEntry struct {
	line string
	// file is the file's path on disk, "" for a directory or a symlink.
	file string
}

type tree map[string]treeEntry

// parseTree reads a recorded tree.txt; the entries have no files on disk.
func parseTree(t *testing.T, file string) tree {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := tree{}
	for _, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if l == "" {
			continue
		}
		key, rest, ok := strings.Cut(l, "\t")
		if !ok {
			t.Fatalf("%s: bad line %q", file, l)
		}
		out[key] = treeEntry{line: rest}
	}
	return out
}

// walkTree lists root in the tree.txt format under prefix ("HOME" or "PROJECT") and adds the
// result to out. The content of each file is not hashed: tests compare it with the blob.
func walkTree(t *testing.T, out tree, prefix, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		key := prefix + "/" + filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			out[key] = treeEntry{line: "symlink\t" + target}
		case d.IsDir():
			out[key+"/"] = treeEntry{line: "dir"}
		default:
			out[key] = treeEntry{line: fmt.Sprintf("%04o", info.Mode().Perm()), file: p}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (tr tree) keys() []string {
	keys := make([]string, 0, len(tr))
	for k := range tr {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
