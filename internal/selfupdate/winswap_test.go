package selfupdate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// absPath builds an absolute path for the host OS, so the fixtures parse as launcher targets on
// Windows and elsewhere.
func absPath(parts ...string) string {
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return root + filepath.Join(parts...)
}

var (
	tExe     = absPath("inst", "agi.exe")
	tNewBin  = absPath("inst", ".agi-update-1", "agi.exe")
	tTarget  = absPath("data", "bin", "agi.target")
	tDataBin = filepath.Dir(tTarget)
)

var errCrash = errors.New("crash")
var errInjected = errors.New("injected failure")

type fakeFile struct {
	data    string
	modTime time.Time
	inUse   bool
}

type fakeInfo struct {
	name string
	f    fakeFile
}

func (i fakeInfo) Name() string       { return filepath.Base(i.name) }
func (i fakeInfo) Size() int64        { return int64(len(i.f.data)) }
func (i fakeInfo) Mode() fs.FileMode  { return 0o755 }
func (i fakeInfo) ModTime() time.Time { return i.f.modTime }
func (i fakeInfo) IsDir() bool        { return false }
func (i fakeInfo) Sys() any           { return nil }

// fakeFS is swapFS with Windows semantics: an in-use file cannot be removed or replaced, but
// can be renamed.
type fakeFS struct {
	files   map[string]*fakeFile
	ops     []string
	n       int // mutating operations so far
	failAt  int // fail the Nth mutating operation with errInjected; 0 is never
	crashAt int // fail every operation from the Nth on with errCrash; 0 is never
	now     time.Time
	tmpSeq  int
}

func newFakeFS() *fakeFS {
	return &fakeFS{files: map[string]*fakeFile{}, now: time.Unix(1_700_000_000, 0)}
}

func (f *fakeFS) put(name, data string, inUse bool) {
	f.files[name] = &fakeFile{data: data, modTime: f.now, inUse: inUse}
}

func (f *fakeFS) data(name string) (string, bool) {
	ff, ok := f.files[name]
	if !ok {
		return "", false
	}
	return ff.data, true
}

// mutate records a mutating operation and returns the error to inject, if any.
func (f *fakeFS) mutate(op string) error {
	f.n++
	if f.crashAt != 0 && f.n >= f.crashAt {
		return errCrash
	}
	f.ops = append(f.ops, op)
	if f.failAt != 0 && f.n == f.failAt {
		return errInjected
	}
	return nil
}

func (f *fakeFS) crashed() bool { return f.crashAt != 0 && f.n >= f.crashAt }

func (f *fakeFS) Rename(oldpath, newpath string) error {
	if err := f.mutate("rename " + oldpath + " " + newpath); err != nil {
		return err
	}
	src, ok := f.files[oldpath]
	if !ok {
		return fs.ErrNotExist
	}
	if dst, ok := f.files[newpath]; ok && dst.inUse {
		return fs.ErrPermission
	}
	delete(f.files, oldpath)
	f.files[newpath] = src
	return nil
}

func (f *fakeFS) Remove(name string) error {
	if err := f.mutate("remove " + name); err != nil {
		return err
	}
	ff, ok := f.files[name]
	if !ok {
		return fs.ErrNotExist
	}
	if ff.inUse {
		return fs.ErrPermission
	}
	delete(f.files, name)
	return nil
}

func (f *fakeFS) Lstat(name string) (fs.FileInfo, error) {
	if f.crashed() {
		return nil, errCrash
	}
	ff, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return fakeInfo{name, *ff}, nil
}

func (f *fakeFS) ReadFile(name string) ([]byte, error) {
	if f.crashed() {
		return nil, errCrash
	}
	ff, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(ff.data), nil
}

func (f *fakeFS) CopyFile(src, dst string) error {
	if err := f.mutate("copy " + src + " " + dst); err != nil {
		if errors.Is(err, errCrash) {
			// Power loss mid-copy leaves a truncated destination.
			if s, ok := f.files[src]; ok {
				if _, taken := f.files[dst]; !taken {
					f.put(dst, s.data[:len(s.data)/2], false)
				}
			}
		}
		return err
	}
	s, ok := f.files[src]
	if !ok {
		return fs.ErrNotExist
	}
	if _, ok := f.files[dst]; ok {
		return fs.ErrExist
	}
	f.put(dst, s.data, false)
	return nil
}

func (f *fakeFS) WriteTemp(dir, pattern string, data []byte) (string, error) {
	if err := f.mutate("writetemp " + dir); err != nil {
		return "", err
	}
	f.tmpSeq++
	name := filepath.Join(dir, strings.Replace(pattern, "*", fmt.Sprint(f.tmpSeq), 1))
	f.put(name, string(data), false)
	return name, nil
}

func (f *fakeFS) Glob(pattern string) ([]string, error) {
	var out []string
	for name := range f.files {
		if ok, err := filepath.Match(pattern, name); err == nil && ok {
			out = append(out, name)
		}
	}
	return out, nil
}

func (f *fakeFS) CreateExcl(name string) error {
	if err := f.mutate("create " + name); err != nil {
		return err
	}
	if _, ok := f.files[name]; ok {
		return fs.ErrExist
	}
	f.put(name, "", false)
	return nil
}

// swapSetup is an installed old exe (running), a new binary and a target naming the exe.
func swapSetup() *fakeFS {
	f := newFakeFS()
	f.put(tExe, "old", true)
	f.put(tNewBin, "new", false)
	f.put(tTarget, hookcmd.ShimTargetContent(tExe), false)
	return f
}

func (f *fakeFS) targetNames() string {
	data, ok := f.data(tTarget)
	if !ok {
		return ""
	}
	named, err := hookcmd.ParseShimTarget([]byte(data))
	if err != nil {
		return "?" + data
	}
	return named
}

func (f *fakeFS) tempLeft() []string {
	var left []string
	for name := range f.files {
		if strings.HasPrefix(filepath.Base(name), ".agi.target-") {
			left = append(left, name)
		}
	}
	return left
}

// checkInvariant asserts that the target names an existing complete binary and that the old or
// new binary is reachable at exe or backup.
func checkInvariant(t *testing.T, f *fakeFS, when string) {
	t.Helper()
	if named := f.targetNames(); named != "" {
		d, ok := f.data(named)
		if !ok || (d != "old" && d != "new") {
			t.Fatalf("%s: target names %q, which is %q (exists %v)", when, named, d, ok)
		}
	}
	reachable := false
	for _, p := range []string{tExe, tExe + ".old", tExe + ".new", tNewBin} {
		if d, ok := f.data(p); ok && (d == "old" || d == "new") {
			reachable = true
		}
	}
	if !reachable {
		t.Fatalf("%s: no binary is reachable", when)
	}
}

func TestWindowsSwapHappyPath(t *testing.T) {
	f := swapSetup()
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.data(tExe); d != "new" {
		t.Fatalf("exe = %q", d)
	}
	if ff := f.files[tExe+".old"]; ff == nil || ff.data != "old" || !ff.inUse {
		t.Fatalf("backup = %+v", ff)
	}
	if _, ok := f.data(tExe + ".new"); ok {
		t.Fatal("staged binary left behind")
	}
	if got := f.targetNames(); got != tExe {
		t.Fatalf("target names %q", got)
	}
	if data, _ := f.data(tTarget); data != hookcmd.ShimTargetContent(tExe) {
		t.Fatalf("target content %q", data)
	}
	want := []string{
		"rename " + tNewBin + " " + tExe + ".new",
		"writetemp " + tDataBin,
		"rename " + filepath.Join(tDataBin, ".agi.target-1") + " " + tTarget,
		"rename " + tExe + " " + tExe + ".old",
		"copy " + tExe + ".new " + tExe + ".copy",
		"rename " + tExe + ".copy " + tExe,
		"writetemp " + tDataBin,
		"rename " + filepath.Join(tDataBin, ".agi.target-2") + " " + tTarget,
		"remove " + tExe + ".new",
	}
	if strings.Join(f.ops, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ops:\n%s\nwant:\n%s", strings.Join(f.ops, "\n"), strings.Join(want, "\n"))
	}
}

func TestWindowsSwapRemovesLeftoverStaged(t *testing.T) {
	f := swapSetup()
	f.put(tExe+".new", "junk", false)
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.data(tExe); d != "new" {
		t.Fatalf("exe = %q", d)
	}
	f = swapSetup()
	f.put(tExe+".new", "junk", true)
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget); err == nil {
		t.Fatal("want an error when the leftover cannot be removed")
	}
	if d, _ := f.data(tExe); d != "old" {
		t.Fatalf("exe = %q", d)
	}
}

// opCount runs a full swap and returns how many mutating operations it takes.
func opCount(t *testing.T) int {
	t.Helper()
	f := swapSetup()
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	return f.n
}

func TestWindowsSwapCrashAtEveryStep(t *testing.T) {
	total := opCount(t)
	for k := 1; k <= total; k++ {
		t.Run(fmt.Sprintf("crash-%d", k), func(t *testing.T) {
			f := swapSetup()
			f.crashAt = k
			err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget)
			if err == nil && k < total {
				// Only the last, best-effort removal may be lost silently.
				t.Fatal("swap ignored the crash")
			}
			f.crashAt = 0
			checkInvariant(t, f, "after crash")
			// The process died: nothing runs any more, and the lock is stale.
			for _, ff := range f.files {
				ff.inUse = false
			}
			f.put(tExe+".updating", "", false)
			f.files[tExe+".updating"].modTime = f.now
			if err := cleanupAfterUpdate(f, tExe, tTarget, f.now.Add(11*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if d, ok := f.data(tExe); !ok || (d != "old" && d != "new") {
				t.Fatalf("exe = %q (exists %v)", d, ok)
			}
			if got := f.targetNames(); got != tExe {
				t.Fatalf("target names %q", got)
			}
			for _, gone := range []string{tExe + ".old", tExe + ".new", tExe + ".copy", tExe + ".updating"} {
				if _, ok := f.data(gone); ok {
					t.Fatalf("%s left behind", gone)
				}
			}
		})
	}
}

func TestWindowsSwapMidSwapLaunch(t *testing.T) {
	total := opCount(t)
	for k := 1; k <= total+1; k++ {
		f := swapSetup()
		f.crashAt = k
		_ = windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget)
		named := f.targetNames()
		if d, ok := f.data(named); !ok || (d != "old" && d != "new") {
			t.Fatalf("step %d: launcher runs %q = %q (exists %v)", k, named, d, ok)
		}
	}
}

func TestWindowsSwapFailureInjection(t *testing.T) {
	total := opCount(t)
	for k := 1; k <= total; k++ {
		t.Run(fmt.Sprintf("fail-%d", k), func(t *testing.T) {
			f := swapSetup()
			f.failAt = k
			err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget)
			if k == total {
				// Removing the staged copy is best effort.
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("want an error")
			}
			if d, _ := f.data(tExe); d != "old" {
				t.Fatalf("exe = %q", d)
			}
			if got := f.targetNames(); got != tExe {
				t.Fatalf("target names %q", got)
			}
			if _, ok := f.data(tExe + ".new"); ok {
				t.Fatal("staged binary left behind")
			}
			if _, ok := f.data(tExe + ".old"); ok {
				t.Fatal("backup left behind")
			}
			if _, ok := f.data(tExe + ".copy"); ok {
				t.Fatal("copy left behind")
			}
			if len(f.tempLeft()) != 0 {
				t.Fatalf("temp files left: %v", f.tempLeft())
			}
		})
	}
}

func TestWindowsSwapNoTarget(t *testing.T) {
	f := swapSetup()
	delete(f.files, tTarget)
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.data(tTarget); ok {
		t.Fatal("target was written")
	}
	if d, _ := f.data(tExe); d != "new" {
		t.Fatalf("exe = %q", d)
	}
}

func TestWindowsSwapOldBinaryLocked(t *testing.T) {
	f := swapSetup()
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	later := f.now.Add(time.Minute)
	if err := cleanupAfterUpdate(f, tExe, tTarget, later); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.data(tExe + ".old"); !ok {
		t.Fatal("backup of a running binary was removed")
	}
	f.files[tExe+".old"].inUse = false
	if err := cleanupAfterUpdate(f, tExe, tTarget, later); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.data(tExe + ".old"); ok {
		t.Fatal("backup left behind")
	}
}

func TestUpdateLock(t *testing.T) {
	lock := tExe + ".updating"
	f := newFakeFS()
	release, err := acquireUpdateLock(f, lock, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireUpdateLock(f, lock, f.now.Add(time.Minute)); err == nil || !strings.Contains(err.Error(), lock) {
		t.Fatalf("fresh lock: err = %v", err)
	}
	release2, err := acquireUpdateLock(f, lock, f.now.Add(11*time.Minute))
	if err != nil {
		t.Fatalf("stale lock: %v", err)
	}
	_ = release
	release2()
	if _, ok := f.data(lock); ok {
		t.Fatal("lock not released")
	}
}

func TestCleanupLocks(t *testing.T) {
	lock := tExe + ".updating"
	f := swapSetup()
	f.files[tExe].inUse = false
	f.put(tExe+".old", "old", false)
	f.put(lock, "", false)
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(f.ops) != 0 {
		t.Fatalf("fresh lock: ops %v", f.ops)
	}
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now.Add(11*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.data(lock); ok {
		t.Fatal("stale lock left")
	}
	if _, ok := f.data(tExe + ".old"); ok {
		t.Fatal("backup left")
	}
}

func TestCleanupFastPath(t *testing.T) {
	f := swapSetup()
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now); err != nil {
		t.Fatal(err)
	}
	if len(f.ops) != 0 {
		t.Fatalf("ops %v", f.ops)
	}
}

func TestTargetRules(t *testing.T) {
	cases := []struct {
		name     string
		target   *string
		wantEdit bool
	}{
		{"missing", nil, false},
		{"other agi", ptr(hookcmd.ShimTargetContent(absPath("other", "agi.exe"))), false},
		{"unparsable", ptr("not absolute\n"), false},
		{"different case", ptr(hookcmd.ShimTargetContent(absPath("INST", "Agi.exe"))), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := swapSetup()
			delete(f.files, tTarget)
			prev := ""
			if c.target != nil {
				f.put(tTarget, *c.target, false)
				prev = *c.target
			}
			resolved := resolveTarget(f, tTarget, tExe, tExe+".new", tExe+".old")
			if err := windowsSwap(f, tExe, tNewBin, tExe+".old", resolved); err != nil {
				t.Fatal(err)
			}
			got, ok := f.data(tTarget)
			switch {
			case c.wantEdit:
				if got != hookcmd.ShimTargetContent(tExe) {
					t.Fatalf("target = %q", got)
				}
			case c.target == nil:
				if ok {
					t.Fatal("missing target was created")
				}
			default:
				if got != prev {
					t.Fatalf("target changed to %q", got)
				}
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestWriteTargetIsAtomic(t *testing.T) {
	f := swapSetup()
	before, _ := f.data(tTarget)
	f.failAt = 2 // the rename of the temp file
	if err := writeTarget(f, tTarget, absPath("inst", "other.exe")); err == nil {
		t.Fatal("want an error")
	}
	if got, _ := f.data(tTarget); got != before {
		t.Fatalf("target = %q, want %q", got, before)
	}
	if left := f.tempLeft(); len(left) != 0 {
		t.Fatalf("temp left: %v", left)
	}
}

func TestWindowsRestore(t *testing.T) {
	f := swapSetup()
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	f.files[tExe+".old"].inUse = false
	f.ops = nil
	if err := windowsRestore(f, tExe, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.data(tExe); d != "old" {
		t.Fatalf("exe = %q", d)
	}
	if got := f.targetNames(); got != tExe {
		t.Fatalf("target names %q", got)
	}
	if _, ok := f.data(tExe + ".old"); ok {
		t.Fatal("backup left")
	}
	wantFirst := "writetemp " + tDataBin
	if f.ops[0] != wantFirst {
		t.Fatalf("ops %v", f.ops)
	}
}

func TestWindowsRestoreExeInUse(t *testing.T) {
	f := swapSetup()
	if err := windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	f.files[tExe].inUse = true
	if err := windowsRestore(f, tExe, tExe+".old", tTarget); err == nil {
		t.Fatal("want an error")
	}
	if got := f.targetNames(); got != tExe+".old" {
		t.Fatalf("target names %q", got)
	}
	if d, ok := f.data(tExe + ".old"); !ok || d != "old" {
		t.Fatal("backup lost")
	}
}

func TestCleanupAfterUpdateOffWindows(t *testing.T) {
	if err := CleanupAfterUpdate(paths.New(map[string]string{}, paths.Posix(), nil)); err != nil {
		t.Fatal(err)
	}
}

func TestTrimUpdateSuffix(t *testing.T) {
	cases := map[string]string{
		`C:\x\agi.exe.new`: `C:\x\agi.exe`,
		`C:\x\agi.exe.OLD`: `C:\x\agi.exe`,
		`C:\x\agi.exe`:     `C:\x\agi.exe`,
		`.new`:             `.new`,
	}
	keys := make([]string, 0, len(cases))
	for k := range cases {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, in := range keys {
		if got := trimUpdateSuffix(in); got != cases[in] {
			t.Errorf("trimUpdateSuffix(%q) = %q, want %q", in, got, cases[in])
		}
	}
}

func TestCleanupRemovesTargetTemps(t *testing.T) {
	f := swapSetup()
	f.files[tExe].inUse = false
	f.put(tExe+".old", "old", false)
	tmp := filepath.Join(tDataBin, ".agi.target-77")
	f.put(tmp, "junk", false)
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now); err != nil {
		t.Fatal(err)
	}
	if left := f.tempLeft(); len(left) != 0 {
		t.Fatalf("temp left: %v", left)
	}
	if _, ok := f.data(tTarget); !ok {
		t.Fatal("target removed")
	}
	// The fast path leaves everything alone.
	f.put(tmp, "junk", false)
	delete(f.files, tExe+".old")
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.data(tmp); !ok {
		t.Fatal("fast path removed a temp file")
	}
}

func TestCleanupAfterCrashDuringCopy(t *testing.T) {
	f := swapSetup()
	// Find the copy among the operations of a full swap.
	probe := swapSetup()
	if err := windowsSwap(probe, tExe, tNewBin, tExe+".old", tTarget); err != nil {
		t.Fatal(err)
	}
	k := 0
	for i, op := range probe.ops {
		if strings.HasPrefix(op, "copy ") {
			k = i + 1
		}
	}
	if k == 0 {
		t.Fatal("no copy op")
	}
	f.crashAt = k
	_ = windowsSwap(f, tExe, tNewBin, tExe+".old", tTarget)
	f.crashAt = 0
	if d, ok := f.data(tExe + ".copy"); !ok || d == "new" {
		t.Fatalf("want a truncated copy, got %q (exists %v)", d, ok)
	}
	if _, ok := f.data(tExe); ok {
		t.Fatal("exe exists mid-swap")
	}
	for _, ff := range f.files {
		ff.inUse = false
	}
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.data(tExe); d != "old" && d != "new" {
		t.Fatalf("exe = %q", d)
	}
	if got := f.targetNames(); got != tExe {
		t.Fatalf("target names %q", got)
	}
	for _, gone := range []string{tExe + ".old", tExe + ".new", tExe + ".copy"} {
		if _, ok := f.data(gone); ok {
			t.Fatalf("%s left behind", gone)
		}
	}
}

func TestTransientWindowsError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&os.LinkError{Op: "rename", Err: syscall.Errno(32)}, true},
		{&os.LinkError{Op: "rename", Err: syscall.Errno(33)}, true},
		{&os.LinkError{Op: "rename", Err: syscall.Errno(5)}, true},
		{&os.LinkError{Op: "rename", Err: syscall.Errno(2)}, false},
		{errors.New("other"), false},
	} {
		if got := transientWindowsError(tc.err); got != tc.want {
			t.Errorf("transientWindowsError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestRetryTransient(t *testing.T) {
	sharing := &os.LinkError{Op: "rename", Err: syscall.Errno(32)}
	other := &os.LinkError{Op: "rename", Err: syscall.Errno(2)}
	for _, tc := range []struct {
		name      string
		errs      []error // the result of each attempt; past the end, the last one repeats
		wantCalls int     // 0: until the bound
		wantErr   error
		wantGive  bool
	}{
		{name: "first try", errs: []error{nil}, wantCalls: 1},
		{name: "succeeds on the third", errs: []error{sharing, sharing, nil}, wantCalls: 3},
		{name: "other error at once", errs: []error{other}, wantCalls: 1, wantErr: other},
		{name: "other error after a sharing one", errs: []error{sharing, other}, wantCalls: 2, wantErr: other},
		{name: "gives up after the bound", errs: []error{sharing}, wantErr: sharing, wantGive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := time.Unix(0, 0)
			var slept time.Duration
			calls := 0
			err := retryTransient(func() error {
				calls++
				return tc.errs[min(calls, len(tc.errs))-1]
			}, func() time.Time { return clock }, func(d time.Duration) {
				if d < 10*time.Millisecond || d > 50*time.Millisecond {
					t.Errorf("sleep %s outside 10-50ms", d)
				}
				slept += d
				clock = clock.Add(d)
			})
			if tc.wantErr == nil && err != nil {
				t.Fatalf("err = %v", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantCalls != 0 && calls != tc.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tc.wantCalls)
			}
			if tc.wantGive {
				if slept > transientRetry || slept < transientRetry-50*time.Millisecond {
					t.Errorf("slept %s, want about %s", slept, transientRetry)
				}
				if !strings.Contains(err.Error(), "security scanner or another process") {
					t.Errorf("err = %v, want the scanner hint", err)
				}
			} else if tc.wantErr != nil && strings.Contains(err.Error(), "security scanner") {
				t.Errorf("err = %v carries the scanner hint without giving up", err)
			}
		})
	}
}

func interruptedRestore() *fakeFS {
	f := newFakeFS()
	f.put(tExe, "new", false)
	f.put(tExe+".old", "old", false)
	f.put(tTarget, hookcmd.ShimTargetContent(tExe+".old"), false)
	return f
}

func TestCleanupFinishesInterruptedRestore(t *testing.T) {
	f := interruptedRestore()
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.data(tExe); d != "old" {
		t.Fatalf("exe = %q", d)
	}
	if got := f.targetNames(); got != tExe {
		t.Fatalf("target names %q", got)
	}
	if _, ok := f.data(tExe + ".old"); ok {
		t.Fatal("backup left behind")
	}
}

func TestCleanupInterruptedRestoreExeInUse(t *testing.T) {
	f := interruptedRestore()
	f.files[tExe].inUse = true
	if err := cleanupAfterUpdate(f, tExe, tTarget, f.now); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.data(tExe); d != "new" {
		t.Fatalf("exe = %q", d)
	}
	if d, ok := f.data(tExe + ".old"); !ok || d != "old" {
		t.Fatal("backup changed")
	}
	if got := f.targetNames(); got != tExe+".old" {
		t.Fatalf("target names %q", got)
	}
}
