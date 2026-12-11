package selfupdate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestSourceIgnoresTypeScriptAndDraftReleases(t *testing.T) {
	const listing = `[
	{"tag_name":"v0.26.3","draft":false},
	{"tag_name":"v0.26.4-beta.1","draft":false},
	{"tag_name":"v0.40.0","draft":true},
	{"tag_name":"v0.30.0","draft":false},
	{"tag_name":"v0.31.0-rc.1","draft":false}
]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/" + Repo + "/releases":
			_, _ = w.Write([]byte(listing))
		case "/repos/" + LegacyPreRepo + "/releases":
			_, _ = w.Write([]byte("[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	s, err := newSource(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	got, err := s.versions(ctx, Repo, true)
	if err != nil || !reflect.DeepEqual(got, []string{"0.30.0", "0.31.0-rc.1"}) {
		t.Fatalf("versions = %v, %v", got, err)
	}
	for channel, want := range map[string]string{ChannelStable: "0.30.0", ChannelPre: "0.31.0-rc.1"} {
		ver, repo, err := s.resolve(ctx, channel)
		if err != nil || ver != want || repo != Repo {
			t.Errorf("resolve(%s) = %q, %q, %v; want %q from %s", channel, ver, repo, err, want, Repo)
		}
	}
}
