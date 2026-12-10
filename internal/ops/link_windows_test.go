//go:build windows

package ops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/manifest"
)

// withoutSymlinkPrivilege makes createSymlink fail as on a runner without Developer Mode or
// administrator rights, until the test ends or the returned func is called.
func withoutSymlinkPrivilege(t *testing.T) (restore func()) {
	t.Helper()
	orig := createSymlink
	createSymlink = func(target, path string, _ bool) error {
		return &os.LinkError{Op: "symlink", Old: target, New: path, Err: errorPrivilegeNotHeld}
	}
	restore = func() { createSymlink = orig }
	t.Cleanup(restore)
	return restore
}

// localHome skips a test whose junctions need a temp folder on a drive letter volume.
func localHome(t *testing.T, home string) {
	t.Helper()
	if !isLocalAbs(home) {
		t.Skipf("temp folder %s is not on a local drive letter volume", home)
	}
}

func TestCreateJunction(t *testing.T) {
	dir := t.TempDir()
	localHome(t, dir)
	target := filepath.Join(dir, "target")
	put(t, filepath.Join(target, "f.txt"), "hello")
	link := filepath.Join(dir, "link")
	if err := createJunction(target, link); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Fatalf("readlink = %q %v, want %q", got, err, target)
	}
	if got := read(t, filepath.Join(link, "f.txt")); got != "hello" {
		t.Errorf("through the junction = %q", got)
	}
	st, err := os.Lstat(link)
	if err != nil || !isLink(link, st) {
		t.Fatalf("junction is not a link: %v %v", st, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "f.txt")); err != nil {
		t.Errorf("target damaged by removing the junction: %v", err)
	}
	if _, err := os.Lstat(link); err == nil {
		t.Error("junction kept")
	}
}

func TestRestoreLinkFallsBackToJunction(t *testing.T) {
	dir := t.TempDir()
	localHome(t, dir)
	withoutSymlinkPrivilege(t)
	target := filepath.Join(dir, "gone")
	link := filepath.Join(dir, "link")
	if err := restoreLink(target, link, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Errorf("readlink = %q %v, want %q", got, err, target)
	}
	if st, err := os.Lstat(link); err != nil || !isLink(link, st) {
		t.Errorf("not a link: %v %v", st, err)
	}
}

func TestRestoreLinkFileFailsWithHint(t *testing.T) {
	dir := t.TempDir()
	withoutSymlinkPrivilege(t)
	abs := filepath.Join(dir, "gone")
	for name, c := range map[string]struct {
		target string
		dir    bool
	}{
		"file":                    {abs, false},
		"relative directory link": {filepath.Join("..", "gone"), true},
	} {
		t.Run(name, func(t *testing.T) {
			link := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
			err := restoreLink(c.target, link, c.dir)
			if err == nil {
				t.Fatal("restoreLink succeeded")
			}
			if !errors.Is(err, errorPrivilegeNotHeld) {
				t.Errorf("err = %v, want code 1314", err)
			}
			for _, want := range []string{link, c.target, "enable Developer Mode or run as administrator"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err %q lacks %q", err, want)
				}
			}
			if _, err := os.Lstat(link); err == nil {
				t.Error("something was created at the link")
			}
		})
	}
}

func TestUninstallRetriesFailedLink(t *testing.T) {
	e, home := newEngine(t)
	skills := filepath.Join(home, ".codex", "skills")
	put(t, filepath.Join(skills, "keep.txt"), "x")
	link := filepath.Join(skills, "kaneo.md")
	gone := filepath.Join(home, "gone")
	if err := os.Symlink(gone, link); err != nil {
		t.Fatal(err)
	}
	apply(t, e, fileOp(link, "x\n"))
	if rec := records(t, e)[0]; len(rec.ReplacedLinks) != 1 || rec.ReplacedLinks[0].Target != gone {
		t.Fatalf("replacedLinks = %+v", rec.ReplacedLinks)
	}

	restore := withoutSymlinkPrivilege(t)
	res, err := e.Uninstall(func(*manifest.Record) bool { return true }, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !strings.Contains(res[0].Note, link) || !strings.Contains(res[0].Note, gone) ||
		!strings.Contains(res[0].Note, "enable Developer Mode or run as administrator") {
		t.Fatalf("res = %+v", res)
	}
	if recs := records(t, e); len(recs) != 1 || recs[0].Path != link {
		t.Fatalf("record not kept for a retry: %+v", recs)
	} else if len(recs[0].ReplacedLinks) != 1 || recs[0].ReplacedLinks[0].Path != link || recs[0].ReplacedLinks[0].Target != gone {
		t.Fatalf("kept replacedLinks = %+v, want only the failed link", recs[0].ReplacedLinks)
	}
	if _, err := os.Lstat(link); err == nil {
		t.Fatal("link made without the privilege")
	}

	restore()
	res, err = e.Uninstall(func(*manifest.Record) bool { return true }, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if strings.Contains(r.Note, "something else is there now") {
			t.Errorf("retry note = %q", r.Note)
		}
	}
	if got, err := os.Readlink(link); err != nil || got != gone {
		t.Errorf("link not restored: %q %v", got, err)
	}
	if recs := records(t, e); len(recs) != 0 {
		t.Errorf("manifest = %+v", recs)
	}
}

func TestUninstallRestoresDirLinkAsJunction(t *testing.T) {
	e, home := newEngine(t)
	localHome(t, home)
	skills := filepath.Join(home, ".codex", "skills")
	put(t, filepath.Join(skills, "keep.txt"), "x")
	link := filepath.Join(skills, "kaneo")
	gone := filepath.Join(home, "gone")
	if err := createSymlink(gone, link, true); err != nil {
		t.Fatal(err)
	}
	apply(t, e, fileOp(filepath.Join(link, "SKILL.md"), "x\n"))
	if st, err := os.Lstat(link); err != nil || !st.IsDir() || isLink(link, st) {
		t.Fatalf("link not replaced by a folder: %v %v", st, err)
	}

	withoutSymlinkPrivilege(t)
	res, err := e.Uninstall(func(*manifest.Record) bool { return true }, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Note != "" {
		t.Errorf("res = %+v", res)
	}
	if got, err := os.Readlink(link); err != nil || got != gone {
		t.Errorf("junction not restored: %q %v", got, err)
	}
	if st, err := os.Lstat(link); err != nil || !isLink(link, st) {
		t.Errorf("not a link: %v %v", st, err)
	}
	if recs := records(t, e); len(recs) != 0 {
		t.Errorf("manifest = %+v", recs)
	}
}

func TestRollbackOnJunctionAndDirLink(t *testing.T) {
	for name, make := range map[string]func(target, link string) error{
		"junction":       createJunction,
		"directory link": func(target, link string) error { return createSymlink(target, link, true) },
	} {
		t.Run(name, func(t *testing.T) {
			e, home := failingEngine(t)
			localHome(t, home)
			skills := filepath.Join(home, ".codex", "skills")
			put(t, filepath.Join(skills, "keep.txt"), "x")
			link := filepath.Join(skills, "kaneo")
			gone := filepath.Join(home, "gone")
			if err := make(gone, link); err != nil {
				t.Fatal(err)
			}
			op := fileOp(filepath.Join(link, "deep", "FAIL.md"), "x\n")
			res, err := e.ApplyPlan([]Planned{{Op: op, Action: ActionCreate}})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Errors) != 1 || len(res.Applied) != 0 {
				t.Fatalf("res = %+v", res)
			}
			st, err := os.Lstat(link)
			if err != nil || !isLink(link, st) {
				t.Fatalf("link not put back: %v %v", st, err)
			}
			if got, err := os.Readlink(link); err != nil || got != gone {
				t.Errorf("readlink = %q %v, want %q", got, err, gone)
			}
			if recs := records(t, e); len(recs) != 0 {
				t.Errorf("manifest = %+v", recs)
			}
		})
	}
}

func TestRollbackReportsLinkItCannotRestore(t *testing.T) {
	e, home := failingEngine(t)
	skills := filepath.Join(home, ".codex", "skills")
	put(t, filepath.Join(skills, "keep.txt"), "x")
	link := filepath.Join(skills, "kaneo")
	// A relative target, so the junction fallback does not apply.
	target := "gone-dir"
	if err := createSymlink(target, link, true); err != nil {
		t.Skipf("cannot make a directory link here: %v", err)
	}
	withoutSymlinkPrivilege(t)
	p := Planned{Op: fileOp(filepath.Join(link, "FAIL.md"), "x\n"), Action: ActionCreate}
	_, err := e.ApplyOp(p, nil, nil)
	if err == nil {
		t.Fatal("ApplyOp succeeded")
	}
	if !errors.Is(err, errorPrivilegeNotHeld) {
		t.Errorf("err = %v, want code 1314", err)
	}
	for _, want := range []string{"ENOSPC", link, target, "enable Developer Mode or run as administrator"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err %q lacks %q", err, want)
		}
	}
	if _, err := os.Lstat(link); err == nil {
		t.Error("something was left at the link path")
	}
	if recs := records(t, e); len(recs) != 0 {
		t.Errorf("manifest = %+v", recs)
	}
}

func TestUninstallRestoresBackupOnWindows(t *testing.T) {
	e, home := newEngine(t)
	localHome(t, home)
	path := filepath.Join(home, "skill", "SKILL.md")
	put(t, path, "theirs\n")
	apply(t, e, fileOp(path, "ours\n"))
	recs := records(t, e)
	if len(recs) != 1 || recs[0].Backup == nil {
		t.Fatalf("records = %+v", recs)
	}
	rel, err := manifest.BackupRel(path)
	if err != nil {
		t.Fatal(err)
	}
	backup := *recs[0].Backup
	if !strings.Contains(backup, `\backups\`) || !strings.Contains(backup, `\`+rel[:1]+`\`) || !strings.HasSuffix(backup, `\`+rel) {
		t.Errorf("backup = %s, want ...\\backups\\<stamp>\\%s", backup, rel)
	}
	if got := read(t, backup); got != "theirs\n" {
		t.Errorf("backup content = %q", got)
	}
	if _, err := e.Uninstall(func(*manifest.Record) bool { return true }, false); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != "theirs\n" {
		t.Errorf("restored = %q", got)
	}
	if recs := records(t, e); len(recs) != 0 {
		t.Errorf("manifest = %+v", recs)
	}
}
