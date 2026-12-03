package jsonc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

func readOpt(t *testing.T, p string) (string, bool) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

func pathOf(t *testing.T, v *Value) []any {
	var out []any
	if v == nil {
		return out
	}
	for _, it := range v.Items {
		switch it.Kind {
		case String:
			out = append(out, it.Str)
		case Number:
			var n int
			if _, err := fmt.Sscanf(it.Num, "%d", &n); err != nil {
				t.Fatal(err)
			}
			out = append(out, n)
		default:
			t.Fatalf("bad path element %v", it)
		}
	}
	return out
}

func runFixture(t *testing.T, input, other string, c *Value) (string, error) {
	field := func(k string) *Value { v, _ := c.Get(k); return v }
	op := field("op").Str
	path := pathOf(t, field("path"))
	switch op {
	case "set":
		return SetJSON(input, path, field("value"))
	case "remove":
		return SetJSON(input, path, nil)
	case "append":
		return AppendToArray(input, path, field("value"))
	case "removeIndex":
		idx, err := strconv.Atoi(field("index").Num)
		if err != nil {
			t.Fatalf("bad index %q: %v", field("index").Num, err)
		}
		return RemoveFromArray(input, path, idx), nil
	case "prune":
		strs := make([]string, len(path))
		for i, p := range path {
			strs[i] = p.(string)
		}
		keep, err := strconv.Atoi(field("keepDepth").Num)
		if err != nil {
			t.Fatalf("bad keepDepth %q: %v", field("keepDepth").Num, err)
		}
		return PruneParents(input, strs, keep)
	case "deepEqual":
		a, err := ParseJSON("a", input)
		if err != nil {
			return "", err
		}
		b, err := ParseJSON("b", other)
		if err != nil {
			return "", err
		}
		return fmt.Sprint(DeepEqual(a, b)), nil
	case "canonical":
		v, err := ParseJSON("x", input)
		if err != nil {
			return "", err
		}
		return CanonicalJSON(v), nil
	}
	t.Fatalf("unknown op %q", op)
	return "", nil
}

func TestFixtures(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "jsonc")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`^\d+-`)
	n := 0
	for _, e := range entries {
		if !e.IsDir() || !re.MatchString(e.Name()) {
			continue
		}
		n++
		dir := filepath.Join(root, e.Name())
		t.Run(e.Name(), func(t *testing.T) {
			input, _ := readOpt(t, filepath.Join(dir, "input.txt"))
			other, _ := readOpt(t, filepath.Join(dir, "other.txt"))
			cj, _ := readOpt(t, filepath.Join(dir, "case.json"))
			c, errs := Parse(cj, nil)
			if len(errs) > 0 || c == nil {
				t.Fatal("bad case.json")
			}
			got, err := runFixture(t, input, other, c)
			if want, ok := readOpt(t, filepath.Join(dir, "error.txt")); ok {
				if err == nil {
					t.Fatalf("want error %q, got output %q", want, got)
				}
				if err.Error() != want {
					t.Fatalf("error mismatch:\n got %q\nwant %q", err.Error(), want)
				}
				return
			}
			want, ok := readOpt(t, filepath.Join(dir, "expected.txt"))
			if !ok {
				t.Fatal("neither expected.txt nor error.txt exists")
			}
			if err != nil {
				t.Fatalf("unexpected error %q (want %q)", err.Error(), want)
			}
			if got != want {
				t.Fatalf("mismatch:\n got %q\nwant %q", got, want)
			}
		})
	}
	if n < 40 {
		t.Fatalf("only %d fixtures", n)
	}
}
