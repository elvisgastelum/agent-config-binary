// Package releaseserver serves a GoReleaser snapshot dist/ directory over
// loopback HTTP in the GitHub Releases layout, so installer, package and
// self-update tests run against the build of the change itself instead of the
// last published release.
//
// It is test tooling only. It listens on a loopback IP literal, never on a
// public interface, and serves only the release assets it finds at the top
// level of the dist directory (see docs/release.md, "Local release server").
//
// One base URL stands in for both https://github.com and
// https://api.github.com. Under it, for every configured repository
// <owner>/<repo>:
//
//	GET /<owner>/<repo>/releases/download/<tag>/<asset>   asset bytes
//	GET /<owner>/<repo>/releases/latest/download/<asset>  asset bytes, if the release is not a pre-release
//	GET /repos/<owner>/<repo>/releases                    JSON list with the one release
//	GET /repos/<owner>/<repo>/releases/latest             JSON release; 404 for a pre-release, as on GitHub
//	GET /repos/<owner>/<repo>/releases/tags/<tag>         JSON release
//
// Everything else is a 404.
package releaseserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// EnvBaseURL is the environment variable consumers (install.sh, self-update)
// read in tests to replace both https://github.com and https://api.github.com.
// Production never sets it.
const EnvBaseURL = "AGI_RELEASE_BASE_URL"

// DefaultRepos are served when Options.Repos is empty: the stable repository
// and the pre-release repository (docs/release.md, "Where releases and tags land").
var DefaultRepos = []string{"elvisgastelum/agent-config", "elvisgastelum/agent-config-binary"}

// DefaultAddr binds an ephemeral port on the IPv4 loopback.
const DefaultAddr = "127.0.0.1:0"

// Fixed asset names (docs/release.md, "Release assets").
const (
	ChecksumsAsset   = "checksums.txt"
	SignatureAsset   = "checksums.txt.sigstore.json"
	AttestationAsset = "attestation.sigstore.json"
)

var archiveRE = regexp.MustCompile(`^agent-config_(.+)_(linux|darwin|windows)_(amd64|arm64)\.(tar\.gz|zip)$`)

var repoRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// Options configures Start.
type Options struct {
	// Dir is the GoReleaser dist directory. Required.
	Dir string
	// Addr is host:port to listen on; the host must be a loopback IP
	// literal. Empty means DefaultAddr.
	Addr string
	// Repos are the <owner>/<repo> names served. Empty means DefaultRepos.
	Repos []string
	// Tag overrides the release tag. Empty means "v" + the version read from
	// the archive names.
	Tag string
	// Stable marks the release as not a pre-release even when its version has
	// a pre-release part, so /releases/latest serves it. Snapshot versions
	// (0.30.0-0.snapshot+<commit>) are pre-releases otherwise.
	Stable bool
	// RejectAuth answers 401 to any request that carries an Authorization
	// header, as GitHub does for a bad token. The request is still recorded.
	RejectAuth bool
}

// Request is one request the server received.
type Request struct {
	Path          string
	Authorization string
}

// Asset is one served release file.
type Asset struct {
	Name string
	Size int64
	path string
}

// Release is what the server publishes, loaded from a dist directory.
type Release struct {
	Tag        string
	Version    string
	Prerelease bool
	Assets     []Asset
}

// Asset returns the asset with the given name.
func (r Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// Load reads the release from dir: every top-level regular file that is an
// archive named agent-config_<version>_<os>_<arch>.tar.gz|zip, checksums.txt,
// or one of the signature bundles. Subdirectories, symlinks and other files are
// ignored. It fails without checksums.txt, without archives, or when archives
// disagree on the version.
func Load(dir, tag string, stable bool) (Release, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Release{}, fmt.Errorf("read dist dir: %w", err)
	}
	var rel Release
	archives := 0
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		switch m := archiveRE.FindStringSubmatch(name); {
		case m != nil:
			if rel.Version != "" && rel.Version != m[1] {
				return Release{}, fmt.Errorf("archives disagree on the version: %q and %q", rel.Version, m[1])
			}
			rel.Version = m[1]
			archives++
		case name == ChecksumsAsset, name == SignatureAsset, name == AttestationAsset:
		default:
			continue
		}
		info, err := e.Info()
		if err != nil {
			return Release{}, fmt.Errorf("stat %s: %w", name, err)
		}
		rel.Assets = append(rel.Assets, Asset{Name: name, Size: info.Size(), path: filepath.Join(dir, name)})
	}
	if archives == 0 {
		return Release{}, fmt.Errorf("no agent-config_<version>_<os>_<arch> archives in %s", dir)
	}
	if _, ok := rel.Asset(ChecksumsAsset); !ok {
		return Release{}, fmt.Errorf("no %s in %s", ChecksumsAsset, dir)
	}
	rel.Tag = tag
	if rel.Tag == "" {
		rel.Tag = "v" + rel.Version
	}
	if strings.ContainsAny(rel.Tag, "/\\") || strings.TrimSpace(rel.Tag) != rel.Tag || rel.Tag == "." || rel.Tag == ".." {
		return Release{}, fmt.Errorf("invalid tag %q", rel.Tag)
	}
	core, _, _ := strings.Cut(rel.Version, "+")
	rel.Prerelease = strings.Contains(core, "-") && !stable
	slices.SortFunc(rel.Assets, func(a, b Asset) int { return strings.Compare(a.Name, b.Name) })
	return rel, nil
}

// Server is a running release server.
type Server struct {
	// URL is the base URL, http://127.0.0.1:<port>, with no trailing slash.
	// Set EnvBaseURL to it for the code under test.
	URL     string
	Release Release
	Repos   []string

	srv        *http.Server
	ln         net.Listener
	rejectAuth bool

	mu   sync.Mutex
	reqs []Request
}

// Start loads the release from opts.Dir and serves it on a loopback listener
// until Close.
func Start(opts Options) (*Server, error) {
	if opts.Dir == "" {
		return nil, errors.New("releaseserver: Dir is required")
	}
	addr := opts.Addr
	if addr == "" {
		addr = DefaultAddr
	}
	if err := checkLoopback(addr); err != nil {
		return nil, err
	}
	repos := opts.Repos
	if len(repos) == 0 {
		repos = DefaultRepos
	}
	seen := map[string]bool{}
	for _, r := range repos {
		if !repoRE.MatchString(r) {
			return nil, fmt.Errorf("releaseserver: invalid repo %q, want <owner>/<repo>", r)
		}
		if seen[r] {
			return nil, fmt.Errorf("releaseserver: repo %q given twice", r)
		}
		seen[r] = true
	}
	rel, err := Load(opts.Dir, opts.Tag, opts.Stable)
	if err != nil {
		return nil, fmt.Errorf("releaseserver: %w", err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("releaseserver: listen: %w", err)
	}
	s := &Server{
		URL:     "http://" + ln.Addr().String(),
		Release: rel,
		Repos:   slices.Clone(repos),
		ln:      ln,

		rejectAuth: opts.RejectAuth,
	}
	s.srv = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

// TB is the subset of testing.TB that StartT needs.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
	Cleanup(func())
}

// StartT starts a server for a test on an ephemeral loopback port, fails the
// test if it cannot, and closes it when the test ends.
func StartT(t TB, opts Options) *Server {
	t.Helper()
	s, err := Start(opts)
	if err != nil {
		t.Fatalf("start release server: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// Close stops the server and its listener.
func (s *Server) Close() error { return s.srv.Close() }

// Addr is the listener address.
func (s *Server) Addr() net.Addr { return s.ln.Addr() }

// DownloadURL is the browser download URL of an asset for one repo.
func (s *Server) DownloadURL(repo, asset string) string {
	return s.URL + "/" + repo + "/releases/download/" + url.PathEscape(s.Release.Tag) + "/" + url.PathEscape(asset)
}

func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("releaseserver: invalid addr %q: %w", addr, err)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return fmt.Errorf("releaseserver: addr %q must use a loopback IP literal such as 127.0.0.1 or ::1", addr)
	}
	return nil
}

// Requests returns a copy of every request received so far, in order.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reqs)
}

// Handler returns the HTTP handler; Start serves it.
func (s *Server) Handler() http.Handler {
	routes := s.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		s.mu.Lock()
		s.reqs = append(s.reqs, Request{Path: r.URL.Path, Authorization: auth})
		s.mu.Unlock()
		if s.rejectAuth && auth != "" {
			notAuthorizedJSON(w)
			return
		}
		routes.ServeHTTP(w, r)
	})
}

func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	for _, repo := range s.Repos {
		mux.HandleFunc("GET /"+repo+"/releases/download/{tag}/{asset}", func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("tag") != s.Release.Tag {
				http.NotFound(w, r)
				return
			}
			s.serveAsset(w, r, r.PathValue("asset"))
		})
		mux.HandleFunc("GET /"+repo+"/releases/latest/download/{asset}", func(w http.ResponseWriter, r *http.Request) {
			if s.Release.Prerelease {
				http.NotFound(w, r)
				return
			}
			s.serveAsset(w, r, r.PathValue("asset"))
		})
		mux.HandleFunc("GET /repos/"+repo+"/releases", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, []releaseJSON{s.releaseJSON(repo)})
		})
		mux.HandleFunc("GET /repos/"+repo+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
			if s.Release.Prerelease {
				notFoundJSON(w)
				return
			}
			writeJSON(w, s.releaseJSON(repo))
		})
		mux.HandleFunc("GET /repos/"+repo+"/releases/tags/{tag}", func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("tag") != s.Release.Tag {
				notFoundJSON(w)
				return
			}
			writeJSON(w, s.releaseJSON(repo))
		})
	}
	return mux
}

// serveAsset serves only names from the loaded asset list, so a request can
// never reach any other file, and only while that name is still a regular file
// (not swapped for a symlink after Load).
func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	a, ok := s.Release.Asset(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	linfo, err := os.Lstat(a.path)
	if err != nil || !linfo.Mode().IsRegular() {
		http.Error(w, "asset unavailable", http.StatusInternalServerError)
		return
	}
	f, err := os.Open(a.path)
	if err != nil {
		http.Error(w, "asset unavailable", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(linfo, info) {
		http.Error(w, "asset unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename="+a.Name)
	http.ServeContent(w, r, a.Name, info.ModTime(), f)
}

type assetJSON struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	ContentType        string `json:"content_type"`
	State              string `json:"state"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type releaseJSON struct {
	TagName    string      `json:"tag_name"`
	Name       string      `json:"name"`
	Draft      bool        `json:"draft"`
	Prerelease bool        `json:"prerelease"`
	HTMLURL    string      `json:"html_url"`
	Assets     []assetJSON `json:"assets"`
}

func (s *Server) releaseJSON(repo string) releaseJSON {
	out := releaseJSON{
		TagName:    s.Release.Tag,
		Name:       s.Release.Tag,
		Prerelease: s.Release.Prerelease,
		HTMLURL:    s.URL + "/" + repo + "/releases/tag/" + url.PathEscape(s.Release.Tag),
		Assets:     []assetJSON{},
	}
	for _, a := range s.Release.Assets {
		out.Assets = append(out.Assets, assetJSON{
			Name:               a.Name,
			Size:               a.Size,
			ContentType:        "application/octet-stream",
			State:              "uploaded",
			BrowserDownloadURL: s.DownloadURL(repo, a.Name),
		})
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func notFoundJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"message":"Not Found"}` + "\n"))
}

func notAuthorizedJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"message":"Bad credentials"}` + "\n"))
}
