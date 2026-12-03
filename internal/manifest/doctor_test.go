package manifest

import (
	"testing"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

func TestInstalledVersionCheck(t *testing.T) {
	v := func(s string) *string { return &s }
	cur := []*Record{{Version: v("0.26.0")}, {Version: v("0.26.0")}}
	if c := InstalledVersionCheck(cur, "0.26.0"); !c.OK || c.Detail != "all at 0.26.0" || c.Name != "installed version" {
		t.Errorf("current: %+v", c)
	}
	if c := InstalledVersionCheck(nil, "0.26.0"); !c.OK {
		t.Errorf("none: %+v", c)
	}
	mixed := []*Record{{Version: v("0.26.0")}, {Version: v("0.14.0")}, {}, {Version: v("0.14.0")}}
	want := "3 installed by another version (0.14.0, unrecorded); run `agent-config install` to bring them to 0.26.0"
	if c := InstalledVersionCheck(mixed, "0.26.0"); c.OK || c.Detail != want {
		t.Errorf("mixed: %+v", c)
	}
	two := []*Record{{Version: v("0.14.0")}, {}}
	want = "2 installed by another version (0.14.0, unrecorded); run `agent-config install` to bring them to 0.27.0"
	if c := InstalledVersionCheck(two, "0.27.0"); c.OK || c.Detail != want {
		t.Errorf("two: %+v", c)
	}
}

func TestInstalledVersionCheckRawVersion(t *testing.T) {
	record := func(text string) *Record {
		obj, err := jsonc.ParseJSON("record", text)
		if err != nil {
			t.Fatal(err)
		}
		return decodeRecord(obj)
	}
	c := InstalledVersionCheck([]*Record{record(`{"kind":"json-set","version":5}`)}, "0.26.0")
	if c.OK || c.Detail != "1 installed by another version (5); run `agent-config install` to bring them to 0.26.0" {
		t.Errorf("raw number: %+v", c)
	}
	c = InstalledVersionCheck([]*Record{record(`{"version":null}`), record(`{}`)}, "0.26.0")
	if c.OK || c.Detail != "2 installed by another version (unrecorded); run `agent-config install` to bring them to 0.26.0" {
		t.Errorf("null and absent: %+v", c)
	}
}
