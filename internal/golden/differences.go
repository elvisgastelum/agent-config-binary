package golden

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Entry is one listed difference: a known, decided deviation from the goldens.
type Entry struct {
	// Path is a key pattern such as "<scenario>/<step>/stdout"; "**" matches
	// zero or more segments.
	Path string `yaml:"path"`
	// Reason explains why Go output differs from the golden.
	Reason string `yaml:"reason"`
	// Decision names the plan decision that allows the difference.
	Decision string `yaml:"decision"`
	// File is the YAML file the entry was loaded from.
	File string `yaml:"-"`
}

// goos is the operating system LoadDifferences matches a file's goos list
// against; tests replace it.
var goos = runtime.GOOS

// knownGOOS are the values a differences file may list under goos.
var knownGOOS = []string{"linux", "darwin", "windows"}

// LoadDifferences reads every *.yaml file in dir. A missing or empty dir yields no entries.
// A file with a non-empty top-level goos list is validated on every OS but
// contributes entries only when the running OS is in the list.
func LoadDifferences(dir string) ([]Entry, error) {
	return loadDifferences(dir, func(list []string) bool {
		return len(list) == 0 || slices.Contains(list, goos)
	})
}

// WindowsDifferences reads dir and dir/windows like LoadDifferences but returns only the entries
// of files whose goos list is exactly [windows], whatever the running OS. They list how the
// Windows goldens differ from Go's output on Linux and macOS (TestWindowsGoldensJustified).
func WindowsDifferences(dir string) ([]Entry, error) {
	windowsOnly := func(list []string) bool { return slices.Equal(list, []string{"windows"}) }
	entries, err := loadDifferences(dir, windowsOnly)
	if err != nil {
		return nil, err
	}
	// dir/windows holds the entries only the Windows cross-check reads: LoadDifferences skips
	// subdirectories, so they never explain a difference against the TypeScript goldens. They
	// come first, so their step-specific paths (doctor, status --json) win over the broad
	// <scenario>/*/stdout entries of dir (first match wins).
	first, err := loadDifferences(filepath.Join(dir, "windows"), windowsOnly)
	if err != nil {
		return nil, err
	}
	return append(first, entries...), nil
}

// loadDifferences validates every *.yaml file in dir and returns the entries of the files whose
// goos list keep accepts.
func loadDifferences(dir string, keep func(goosList []string) bool) ([]Entry, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, f := range files {
		if f.IsDir() || filepath.Ext(f.Name()) != ".yaml" {
			continue
		}
		file := filepath.Join(dir, f.Name())
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		var doc struct {
			GOOS        []string `yaml:"goos"`
			Differences []Entry  `yaml:"differences"`
		}
		if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		for _, name := range doc.GOOS {
			if !slices.Contains(knownGOOS, name) {
				return nil, fmt.Errorf("%s: goos %q must be one of %s", file, name, strings.Join(knownGOOS, ", "))
			}
		}
		for i, e := range doc.Differences {
			e.File = file
			if err := e.validate(); err != nil {
				return nil, fmt.Errorf("%s: entry %d: %w", file, i+1, err)
			}
			if keep(doc.GOOS) {
				entries = append(entries, e)
			}
		}
	}
	return entries, nil
}

func (e Entry) validate() error {
	switch {
	case e.Path == "":
		return errors.New("path is empty")
	case e.Reason == "":
		return fmt.Errorf("%q: reason is empty", e.Path)
	case e.Decision == "":
		return fmt.Errorf("%q: decision is empty", e.Path)
	}
	for _, seg := range strings.Split(e.Path, "/") {
		if seg == "" {
			return fmt.Errorf("%q: empty path segment", e.Path)
		}
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("%q: invalid pattern: %w", e.Path, err)
		}
	}
	return nil
}

// MatchPath reports whether key matches pattern. Both are split on "/"; a "**"
// segment matches zero or more segments and the others use path.Match.
func MatchPath(pattern, key string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(key, "/"))
}

func matchSegments(pat, key []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(key); i++ {
				if matchSegments(pat[1:], key[i:]) {
					return true
				}
			}
			return false
		}
		if len(key) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], key[0]); err != nil || !ok {
			return false
		}
		pat, key = pat[1:], key[1:]
	}
	return len(key) == 0
}

// inScope reports whether the first segment of the entry path matches scenario.
func (e Entry) inScope(scenario string) bool {
	first, _, _ := strings.Cut(e.Path, "/")
	if first == "**" {
		return true
	}
	ok, err := path.Match(first, scenario)
	return err == nil && ok
}
