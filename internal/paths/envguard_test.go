package paths

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// forbidden lists the selectors that read the process environment or the home directory.
var forbidden = map[string]map[string]bool{
	"os": {
		"Getenv": true, "LookupEnv": true, "ExpandEnv": true, "Environ": true,
		"UserHomeDir": true, "UserConfigDir": true, "UserCacheDir": true,
	},
	"syscall": {"Getenv": true, "Environ": true},
	"os/user": {"Current": true, "Lookup": true, "LookupId": true},
}

// findEnvReads parses src and returns "file:line: pkg.Name" for each forbidden selector,
// resolving import aliases. A dot-import of a guarded package is reported at its import line.
func findEnvReads(fset *token.FileSet, filename string, src any) ([]string, error) {
	f, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		return nil, err
	}
	var hits []string
	local := map[string]string{} // local name -> import path
	for _, imp := range f.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil || forbidden[importPath] == nil {
			continue
		}
		if imp.Name != nil && imp.Name.Name == "." {
			hits = append(hits, fmt.Sprintf("%s: dot-import of guarded package %s is forbidden", fset.Position(imp.Pos()), importPath))
			continue
		}
		name := path.Base(importPath)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		local[name] = importPath
	}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if importPath, ok := local[id.Name]; ok && id.Obj == nil && forbidden[importPath][sel.Sel.Name] {
			hits = append(hits, fmt.Sprintf("%s: %s.%s", fset.Position(sel.Pos()), importPath, sel.Sel.Name))
		}
		return true
	})
	return hits, nil
}

func TestFindEnvReads(t *testing.T) {
	bad := "package x\n\nimport o \"os\"\n\nfunc f() string { return o.Getenv(\"HOME\") }\n"
	hits, err := findEnvReads(token.NewFileSet(), "bad.go", bad)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !strings.HasPrefix(hits[0], "bad.go:5:") || !strings.HasSuffix(hits[0], "os.Getenv") {
		t.Errorf("bad source hits = %v", hits)
	}

	sys := "package x\n\nimport \"syscall\"\n\nfunc f() { syscall.Getenv(\"A\") }\n"
	if hits, _ := findEnvReads(token.NewFileSet(), "sys.go", sys); len(hits) != 1 {
		t.Errorf("syscall hits = %v", hits)
	}

	dot := "package x\n\nimport . \"os\"\n\nfunc f() string { return Getenv(\"HOME\") }\n"
	if hits, _ := findEnvReads(token.NewFileSet(), "dot.go", dot); len(hits) != 1 || !strings.HasPrefix(hits[0], "dot.go:3:") || !strings.Contains(hits[0], "dot-import") {
		t.Errorf("dot-import hits = %v", hits)
	}

	user := "package x\n\nimport \"os/user\"\n\nfunc f() { user.Current() }\n"
	if hits, _ := findEnvReads(token.NewFileSet(), "user.go", user); len(hits) != 1 || !strings.HasSuffix(hits[0], "os/user.Current") {
		t.Errorf("os/user hits = %v", hits)
	}

	alias := "package x\n\nimport u \"os/user\"\n\nfunc f() { u.Lookup(\"x\") }\n"
	if hits, _ := findEnvReads(token.NewFileSet(), "alias.go", alias); len(hits) != 1 || !strings.HasSuffix(hits[0], "os/user.Lookup") {
		t.Errorf("aliased os/user hits = %v", hits)
	}

	environ := "package x\n\nimport \"syscall\"\n\nfunc f() { syscall.Environ() }\n"
	if hits, _ := findEnvReads(token.NewFileSet(), "environ.go", environ); len(hits) != 1 || !strings.HasSuffix(hits[0], "syscall.Environ") {
		t.Errorf("syscall.Environ hits = %v", hits)
	}

	clean := "package x\n\nimport \"os\"\n\nfunc f() error { return os.Remove(\"x\") }\n"
	if hits, err := findEnvReads(token.NewFileSet(), "clean.go", clean); err != nil || len(hits) != 0 {
		t.Errorf("clean source hits = %v, err = %v", hits, err)
	}
}

func TestNoEnvReadsOutsidePaths(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := dir
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatal("go.mod not found above " + dir)
		}
		root = parent
	}
	pathsDir := filepath.Join(root, "internal", "paths")
	// The Windows hook launcher imports only the standard library (it cannot use this
	// package) and reads AGI_HOOK_SHIM and passes its environment to agi.
	shimDir := filepath.Join(root, "cmd", "agi-hook-shim")
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path == pathsDir || path == shimDir || name == "testdata" || (path != root && strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		hits, err := findEnvReads(fset, path, nil)
		if err != nil {
			return err
		}
		for _, h := range hits {
			t.Errorf("environment read outside internal/paths: %s", h)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
