package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/elvisgastelum/agent-config/internal/version"
)

// Release sources (docs/release.md, "Where releases and tags land").
const (
	// Repo hosts every Go release, stable and pre-release (0.30.0 and later),
	// beside the TypeScript v0.26.x releases, which the listing ignores.
	Repo = "elvisgastelum/agent-config"
	// StableRepo hosts the stable Go releases.
	StableRepo = Repo
	// PreRepo hosts the Go pre-releases: GitHub pre-releases on Repo.
	PreRepo = Repo
	// LegacyPreRepo hosted the Go pre-releases before the cutover. It is
	// archived but stays readable, so the pre channel still lists it: an
	// install made from it keeps updating, and until the first pre-release
	// lands on Repo its pre-releases are still the newest. Its tags and
	// releases are never moved.
	LegacyPreRepo = "elvisgastelum/agent-config-binary"
)

// Channels a receipt install follows.
const (
	ChannelStable = "stable"
	ChannelPre    = "pre"
)

// EnvBaseURL replaces both https://github.com and https://api.github.com, for
// tests against tools/releaseserver only; install.sh reads the same variable
// with the same rules.
const EnvBaseURL = "AGI_RELEASE_BASE_URL"

// Download limits: generous for real releases, small enough that a hostile
// server cannot fill the disk or memory.
const (
	maxListingSize  = 16 << 20
	maxSmallAsset   = 4 << 20
	maxArchiveSize  = 256 << 20
	maxBinarySize   = 256 << 20
	httpTimeout     = 10 * time.Minute
	listingPageSize = 100
)

const githubWeb = "https://github.com"

var baseCharsRE = regexp.MustCompile(`^[A-Za-z0-9:/._\[\]-]+$`)

// source is where releases are listed and downloaded from.
type source struct {
	web, api string
	client   *http.Client
	// insecureLoopback is true when the base is a loopback http:// test server.
	insecureLoopback bool
}

// newSource builds the source from base (empty: GitHub). The base must be
// https:// or a loopback http:// URL with a port, as in install.sh.
func newSource(base string, client *http.Client) (*source, error) {
	s := &source{web: githubWeb, api: "https://api.github.com"}
	if base != "" {
		base = strings.TrimRight(base, "/")
		if !baseCharsRE.MatchString(base) {
			return nil, fmt.Errorf("%s has unexpected characters", EnvBaseURL)
		}
		switch {
		case strings.HasPrefix(base, "https://"):
		case strings.HasPrefix(base, "http://127.0.0.1:"), strings.HasPrefix(base, "http://localhost:"),
			strings.HasPrefix(base, "http://[::1]:"):
			s.insecureLoopback = true
		default:
			return nil, fmt.Errorf("%s must be https:// or a loopback http:// URL with a port", EnvBaseURL)
		}
		s.web, s.api = base, base
	}
	if client == nil {
		client = &http.Client{Timeout: httpTimeout}
	}
	// Never follow a redirect off https, except between loopback test URLs.
	c := *client
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme == "https" || (s.insecureLoopback && isLoopbackHTTP(req.URL)) {
			return nil
		}
		return fmt.Errorf("refusing a redirect to %s", req.URL.Redacted())
	}
	s.client = &c
	return s, nil
}

func isLoopbackHTTP(u *url.URL) bool {
	if u.Scheme != "http" {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// get fetches url and returns at most limit bytes, failing on any non-200.
func (s *source) get(ctx context.Context, rawURL string, limit int64, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "agi/"+version.Version)
	if strings.HasPrefix(rawURL, s.api+"/repos/") {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", rawURL, resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("GET %s: %w", rawURL, err)
	}
	if n > limit {
		return fmt.Errorf("GET %s: larger than %d bytes", rawURL, limit)
	}
	return nil
}

func (s *source) getBytes(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	var b strings.Builder
	if err := s.get(ctx, rawURL, limit, &b); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// getFile downloads rawURL to path, created new (never overwriting).
func (s *source) getFile(ctx context.Context, rawURL, path string, limit int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	gerr := s.get(ctx, rawURL, limit, f)
	cerr := f.Close()
	return errors.Join(gerr, cerr)
}

// downloadURL is the release asset URL of tag v<ver> in repo.
func (s *source) downloadURL(repo, ver, asset string) string {
	return s.web + "/" + repo + "/releases/download/v" + ver + "/" + asset
}

// versions lists the release versions of repo (tags v<semver>, drafts left
// out) that are Go-era (at least version.FirstGoVersion), keeping
// pre-releases only when withPre is set.
func (s *source) versions(ctx context.Context, repo string, withPre bool) ([]string, error) {
	data, err := s.getBytes(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=%d", s.api, repo, listingPageSize), maxListingSize)
	if err != nil {
		return nil, fmt.Errorf("could not list the releases of %s: %w", repo, err)
	}
	var list []struct {
		TagName string `json:"tag_name"`
		Draft   bool   `json:"draft"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("could not list the releases of %s: %w", repo, err)
	}
	first, _ := version.Parse(version.FirstGoVersion)
	var out []string
	for _, r := range list {
		if r.Draft || !strings.HasPrefix(r.TagName, "v") {
			continue
		}
		v := strings.TrimPrefix(r.TagName, "v")
		sv, err := version.Parse(v)
		if err != nil || sv.String() != v {
			continue
		}
		if version.Compare(sv, first) < 0 {
			continue
		}
		// As install.sh: a pre-release is a version with a pre-release part.
		if !withPre && len(sv.Pre) > 0 {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

// newest returns the highest semver in vs, or "".
func newest(vs []string) string {
	best := ""
	for _, v := range vs {
		if best == "" || version.IsNewer(v, best) {
			best = v
		}
	}
	return best
}

// errNoStable is the stable channel with no Go stable release yet.
var errNoStable = errors.New("no stable agi release exists yet in " + StableRepo + "; run agi self-update --pre to follow the newest pre-release")

// resolve picks the release a channel follows, as install.sh does: stable is
// the newest stable release on Repo; pre is the newest release on Repo,
// pre-releases included, or the newest LegacyPreRepo release when that one
// is newer (a tie stays on Repo).
func (s *source) resolve(ctx context.Context, channel string) (ver, repo string, err error) {
	vs, err := s.versions(ctx, Repo, channel == ChannelPre)
	if err != nil {
		return "", "", err
	}
	best := newest(vs)
	if channel == ChannelStable {
		if best == "" {
			return "", "", errNoStable
		}
		return best, Repo, nil
	}
	legacy, err := s.versions(ctx, LegacyPreRepo, true)
	if err != nil {
		return "", "", err
	}
	if l := newest(legacy); l != "" && (best == "" || version.IsNewer(l, best)) {
		return l, LegacyPreRepo, nil
	}
	if best == "" {
		return "", "", fmt.Errorf("no agi release found in %s or %s", Repo, LegacyPreRepo)
	}
	return best, Repo, nil
}
