package manifest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func loadFixture(t *testing.T) *Manifest {
	t.Helper()
	m, err := Load(filepath.Join("testdata", "manifest-0.26.json"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRoundTripMatchesTypeScript(t *testing.T) {
	saved := readFile(t, "testdata/manifest-0.26.saved.json")
	m := loadFixture(t)
	if got := Encode(m); got != saved {
		t.Fatalf("Encode differs from the TypeScript output:\n%s", got)
	}
	out := filepath.Join(t.TempDir(), "state", "manifest.json")
	if err := Save(out, m); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, out); got != saved {
		t.Fatalf("Save wrote different bytes:\n%s", got)
	}
	again, err := Load(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := Encode(again); got != saved {
		t.Fatalf("second round trip changed the manifest:\n%s", got)
	}
}

func TestUnknownAndMistypedFieldsSurvive(t *testing.T) {
	m := loadFixture(t)
	saved := Encode(m)
	for _, want := range []string{`"futureField"`, `"sha": 42`} {
		if !strings.Contains(saved, want) {
			t.Errorf("missing %s", want)
		}
	}
	if m.Records[7].Sha != nil {
		t.Error("sha 42 should stay raw")
	}
}

func TestItemTagging(t *testing.T) {
	m := loadFixture(t)
	if m.Records[6].Item != nil {
		t.Error("explicit null item must not be tagged")
	}
	if got := m.Records[0].Item; got == nil || *got != LadderItem {
		t.Errorf("item-less record not tagged: %v", got)
	}
	if got := m.Records[0].order[len(m.Records[0].order)-1]; got != "item" {
		t.Errorf("item appended at %q", got)
	}

	path := filepath.Join(t.TempDir(), "m.json")
	text := `{"records":[{"kind":"block","component":"catalog"},{"component":5},"ab",[1],7,true]}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.Records[0].Item != nil {
		t.Error("catalog record must not be tagged")
	}
	for _, i := range []int{1, 2, 3, 4, 5} {
		if m.Records[i].Item == nil {
			t.Errorf("record %d not tagged", i)
		}
	}
	got := Encode(m)
	for _, want := range []string{`"component": 5`, `"0": "a"`, `"1": "b"`, `"0": 1`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
}

func TestEditingLoadedRecords(t *testing.T) {
	m := loadFixture(t)
	v := "0.26.0"
	m.Records[1].Version = &v // present: keeps its position
	m.Records[3].Version = nil
	m.Records[4].Version = &v // absent: appended at the end
	got := Encode(m)
	if !strings.Contains(got, "\"trailingNewline\": true,\n      \"version\": \"0.26.0\"\n") {
		t.Errorf("version moved:\n%s", got)
	}
	if strings.Contains(got, `"0.14.0"`) {
		t.Error("cleared version still written")
	}
	if !strings.Contains(got, "\"item\": \"model-ladder@user\",\n      \"version\": \"0.26.0\"\n    },\n    {\n      \"kind\": \"json-hook\"") {
		t.Errorf("version not appended after the tagged item:\n%s", got)
	}
}

func TestNewRecordCanonicalOrder(t *testing.T) {
	sha, ver := "s", "1"
	r := &Record{
		Kind: KindFile, Runtime: tiers.Pi, Component: "c", Path: "/p", Label: "l",
		Version: &ver, Sha: &sha, CreatedDirs: []string{},
	}
	got := Encode(&Manifest{Records: []*Record{r}})
	want := "{\n  \"version\": 1,\n  \"records\": [\n    {\n      \"kind\": \"file\",\n      \"runtime\": \"pi\",\n" +
		"      \"component\": \"c\",\n      \"path\": \"/p\",\n      \"label\": \"l\",\n      \"sha\": \"s\",\n" +
		"      \"createdDirs\": [],\n      \"version\": \"1\"\n    }\n  ]\n}\n"
	if got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestSetOrder(t *testing.T) {
	sha, ver, back := "s", "1", "b"
	r := &Record{
		Kind: KindFile, Runtime: tiers.Pi, Component: "c", Path: "/p", Label: "l",
		Sha: &sha, Backup: &back, Version: &ver, CreatedDirs: []string{},
	}
	// Listed keys that are unset (item) are skipped; set fields not listed (backup) follow.
	r.SetOrder("kind", "runtime", "component", "path", "label", "item", "createdDirs", "sha", "version")
	got := Encode(&Manifest{Records: []*Record{r}})
	want := "{\n  \"version\": 1,\n  \"records\": [\n    {\n      \"kind\": \"file\",\n      \"runtime\": \"pi\",\n" +
		"      \"component\": \"c\",\n      \"path\": \"/p\",\n      \"label\": \"l\",\n" +
		"      \"createdDirs\": [],\n      \"sha\": \"s\",\n      \"version\": \"1\",\n      \"backup\": \"b\"\n    }\n  ]\n}\n"
	if got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestOpAndRecordKeys(t *testing.T) {
	root, errs := jsonc.Parse(readFile(t, "testdata/keys.json"), nil)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	str := func(v *jsonc.Value) string { return v.Str }
	strs := func(v *jsonc.Value) []string {
		out := []string{}
		for _, it := range v.Items {
			out = append(out, it.Str)
		}
		return out
	}
	ops, _ := root.Get("ops")
	opKeys, _ := root.Get("opKeys")
	for i, o := range ops.Items {
		var op Op
		for _, m := range o.Members {
			switch m.Key {
			case "kind":
				op.Kind = Kind(str(m.Value))
			case "runtime":
				op.Runtime = tiers.Runtime(str(m.Value))
			case "component":
				op.Component = str(m.Value)
			case "path":
				op.Path = str(m.Value)
			case "label":
				op.Label = str(m.Value)
			case "content":
				op.Content = str(m.Value)
			case "markers":
				op.Markers = Markers{}
				for _, p := range m.Value.Items {
					op.Markers = append(op.Markers, [2]string{p.Items[0].Str, p.Items[1].Str})
				}
			case "pointer":
				op.Pointer = strs(m.Value)
			case "value":
				if op.Kind == KindFrontmatter {
					op.FrontmatterValue = str(m.Value)
				} else {
					op.Value = m.Value
				}
			case "event":
				op.Event = str(m.Value)
			case "matcher":
				op.Matcher = str(m.Value)
			case "command":
				op.Command = str(m.Value)
			case "key":
				op.Key = str(m.Value)
			}
		}
		if got := OpKey(op); got != opKeys.Items[i].Str {
			t.Errorf("op %d: %q, want %q", i, got, opKeys.Items[i].Str)
		}
	}
	recordKeys, _ := root.Get("recordKeys")
	m := loadFixture(t)
	if len(m.Records) != len(recordKeys.Items) {
		t.Fatalf("%d records, %d keys", len(m.Records), len(recordKeys.Items))
	}
	for i, r := range m.Records {
		if got := RecordKey(r); got != recordKeys.Items[i].Str {
			t.Errorf("record %d: %q, want %q", i, got, recordKeys.Items[i].Str)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	write := func(text string) string {
		p := filepath.Join(dir, "m.json")
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for name, p := range map[string]string{"missing": filepath.Join(dir, "none.json"), "empty": write("")} {
		m, err := Load(p)
		if err != nil || m.Records == nil || len(m.Records) != 0 {
			t.Errorf("%s: %v %v", name, m, err)
		}
	}
	for name, text := range map[string]string{
		"invalid":        "{",
		"trailing comma": `{"records":[],}`,
		"comment":        "// x\n{\"records\":[]}",
		"null":           "null",
		"null record":    `{"records":[null]}`,
		"whitespace":     "  ",
	} {
		if _, err := Load(write(text)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	for _, text := range []string{`{"records": 5}`, `[]`, `5`} {
		m, err := Load(write(text))
		if err != nil || len(m.Records) != 0 {
			t.Errorf("%s: %v %v", text, m, err)
		}
	}
}

func TestLoadNormalizes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m.json")
	text := `{"records":[{"kind":"json-set","value":{"b":1e999,"10":1.0,"2":2,"01":3,"a":[1e2]}}]}`
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	got := jsonc.Marshal(m.Records[0].Value)
	if want := `{"2":2,"10":1,"b":null,"01":3,"a":[100]}`; got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestSaveKeepsModeAndSymlink(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "m.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Save(file, &Manifest{}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(file); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}

	target := filepath.Join(dir, "real", "m.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := Save(link, &Manifest{}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link replaced: %v %v", st, err)
	}
	if got := readFile(t, target); got != Encode(&Manifest{}) {
		t.Errorf("target = %q", got)
	}
	if st, _ := os.Stat(target); runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Errorf("target mode %v", st.Mode())
	}
}

func TestEncodeNormalizesValues(t *testing.T) {
	value, err := jsonc.ParseJSON("value", `{"b":1.50,"1":1e2}`)
	if err != nil {
		t.Fatal(err)
	}
	r := &Record{Value: value, Prev: &Prev{Present: true, Value: jsonc.NewNumber("14.0")}}
	got := jsonc.Marshal(r.toValue())
	if want := `"value":{"1":100,"b":1.5}`; !strings.Contains(got, want) {
		t.Errorf("value: %s does not contain %s", got, want)
	}
	if want := `"prev":{"present":true,"value":14}`; !strings.Contains(got, want) {
		t.Errorf("prev: %s does not contain %s", got, want)
	}
	if want := `{"b":1.50,"1":1e2}`; jsonc.Marshal(value) != want {
		t.Errorf("encoding mutated the caller's value: %s", jsonc.Marshal(value))
	}
}

func TestLoadOverflowingNumberRecord(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m.json")
	if err := os.WriteFile(p, []byte(`{"records":[1e400]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Records) != 1 || m.Records[0].Item == nil || *m.Records[0].Item != LadderItem {
		t.Fatalf("records: %+v", m.Records)
	}
	if got := jsonc.Marshal(m.Records[0].toValue()); got != `{"item":"`+LadderItem+`"}` {
		t.Errorf("encoded %s", got)
	}
}

func TestSaveCreatesParentDir(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "new", "sub")
	file := filepath.Join(parent, "m.json")
	if err := Save(file, &Manifest{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, file); got != Encode(&Manifest{}) {
		t.Errorf("file = %q", got)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".agent-config-tmp") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

func TestSaveReplacesDanglingLink(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	link := filepath.Join(dir, "m.json")
	if err := os.Symlink(missing, link); err != nil {
		t.Fatal(err)
	}
	if err := Save(link, &Manifest{}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		t.Errorf("link not replaced by a regular file: %v %v", st, err)
	}
	if got := readFile(t, link); got != Encode(&Manifest{}) {
		t.Errorf("file = %q", got)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("dangling target was created: %v", err)
	}
}

func TestRecordArgsRoundTrip(t *testing.T) {
	cmd, item := "agi", LadderItem
	r := &Record{
		Kind: KindJSONHook, Runtime: tiers.Claude, Component: "c", Path: "/p", Label: "l",
		Item: &item, Command: &cmd, Args: []string{"hook", "guard"},
	}
	got := Encode(&Manifest{Records: []*Record{r}})
	if !strings.Contains(got, "\"command\": \"agi\",\n      \"args\": [\n        \"hook\",\n        \"guard\"\n      ]") {
		t.Fatalf("args not written after command:\n%s", got)
	}
	out := filepath.Join(t.TempDir(), "manifest.json")
	if err := Save(out, &Manifest{Records: []*Record{r}}); err != nil {
		t.Fatal(err)
	}
	again, err := Load(out)
	if err != nil {
		t.Fatal(err)
	}
	if a := again.Records[0].Args; len(a) != 2 || a[0] != "hook" || a[1] != "guard" {
		t.Fatalf("args = %v", a)
	}
	if Encode(again) != got {
		t.Error("second round trip changed the manifest")
	}
	r.Args = nil
	if strings.Contains(Encode(&Manifest{Records: []*Record{r}}), "args") {
		t.Error("nil args written")
	}
}
