package startup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// MarkerFile is the name of the start-up re-apply marker, stored in the state directory.
//
// # The marker contract
//
// The marker says "the start-up re-apply is done for version X". It is a JSON object followed
// by a newline, for example {"format":1,"version":"0.31.0"}, where version is the agi version
// whose start-up re-apply finished. Reapply writes it after every re-apply; self-update writes it
// through RequestReapply; any other writer uses WriteMarker.
//
// The reader (Reapply) re-applies the saved configuration when the running binary is newer
// than the marker's version. So:
//
//   - A package-manager upgrade needs no writer: the new binary is newer than the marker, or
//     than the version stamped on the manifest records when no marker exists yet.
//   - A writer that wants a re-apply on the next start writes an older version than the
//     running one. Deleting the marker is not enough: without a marker the baseline is the
//     highest version stamped on the manifest records, which a re-apply that changed
//     something has already raised to the running version.
//   - A writer that has just re-applied for the running version writes that version, which
//     suppresses the start-up re-apply.
//   - A re-apply that fails writes the version it started from (the old baseline), so the
//     running binary stays newer and the next start retries.
//   - A marker whose format is greater than MarkerFormat comes from a newer agi: it is left
//     alone and never acted on.
//   - A marker that cannot be read as JSON, or has no version, counts as absent and is
//     rewritten after the next re-apply.
const MarkerFile = "startup-reapply.json"

// MarkerFormat is the format of the marker this agi reads and writes.
const MarkerFormat = 1

// Marker is the content of the marker file.
type Marker struct {
	// Format is MarkerFormat.
	Format int `json:"format"`
	// Version is the agi version whose start-up re-apply finished.
	Version string `json:"version"`
}

// MarkerPath is where the marker lives: in the state directory.
func MarkerPath(p paths.Paths) string {
	return filepath.Join(p.StatePaths().Dir, MarkerFile)
}

// ReadMarker reads the marker. A missing file, a file that is not valid JSON and a marker
// without a version are all ok=false with no error (they count as absent and get rewritten);
// any other read error is returned.
func ReadMarker(p paths.Paths) (m Marker, ok bool, err error) {
	data, err := os.ReadFile(MarkerPath(p))
	if errors.Is(err, os.ErrNotExist) {
		return Marker{}, false, nil
	}
	if err != nil {
		return Marker{}, false, err
	}
	if err := json.Unmarshal(data, &m); err != nil || m.Version == "" {
		return Marker{}, false, nil
	}
	return m, true, nil
}

// WriteMarker records that the start-up re-apply is done for version v. It creates the state
// directory and replaces the file atomically.
func WriteMarker(p paths.Paths, v string) error {
	dir := p.StatePaths().Dir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(Marker{Format: MarkerFormat, Version: v})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, MarkerFile+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(append(data, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o644)
	}
	if err == nil {
		err = os.Rename(name, MarkerPath(p))
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

// goEra reports the highest record version of a manifest of the Go era: at least one record,
// and every record carries a version that parses and is not from the TypeScript era.
func goEra(m *manifest.Manifest) (highest string, ok bool) {
	if m == nil || len(m.Records) == 0 {
		return "", false
	}
	var top version.Semver
	for i, r := range m.Records {
		if r.Version == nil || version.IsTSEra(*r.Version) {
			return "", false
		}
		v, err := version.Parse(*r.Version)
		if err != nil {
			return "", false
		}
		if i == 0 || version.Compare(v, top) > 0 {
			top = v
			highest = *r.Version
		}
	}
	return highest, true
}

// Reapply re-applies the saved configuration once after the binary became newer than the
// version that last applied it (a package-manager upgrade, which cannot run a re-apply
// itself). It tells what it changed on w and writes the marker when it is done.
//
// Every check that decides to skip comes before anything touches the disk and returns nil:
// a binary version that is not semver, a manifest that is missing, unreadable or not entirely
// from the Go era, a binary that is not newer than the baseline, a TypeScript install not yet
// taken over (finish-upgrade stays opt-in), and an empty configuration (which would plan every
// install as a removal). The baseline is the marker's version, else the highest version
// stamped on the manifest records. An apply that failed returns an error and pins the marker
// to that baseline, so the next start tries again.
func Reapply(a *app.App, w io.Writer) error {
	p := a.Paths()
	bin := a.Version()
	if _, err := version.Parse(bin); err != nil {
		return nil
	}
	m, err := manifest.Load(p.StatePaths().Manifest)
	if err != nil {
		return nil
	}
	highest, ok := goEra(m)
	if !ok {
		return nil
	}
	baseline := highest
	marker, found, err := ReadMarker(p)
	if err != nil {
		return err
	}
	if found {
		if marker.Format > MarkerFormat {
			return nil
		}
		if _, err := version.Parse(marker.Version); err == nil {
			baseline = marker.Version
		}
	}
	if !version.IsNewer(bin, baseline) {
		return nil
	}
	if detect.FindTSInstall(p).Found() {
		return nil
	}
	cfg, err := a.LoadConfig()
	if err != nil {
		return err
	}
	if len(cfg.Catalog) == 0 {
		return nil
	}
	plan, err := a.BuildPlan(cfg, nil)
	if err != nil {
		return err
	}
	if len(plan.Changes()) == 0 {
		// Nothing to change: leave the configuration file alone and only record the version.
		return WriteMarker(p, bin)
	}
	res, err := a.Apply(cfg, plan)
	if err != nil {
		return keepBaseline(p, baseline, err)
	}
	for _, n := range res.Notes {
		_, _ = fmt.Fprintf(w, "agent-config: %s\n", n)
	}
	if len(res.Errors) > 0 {
		var msgs []string
		for _, e := range res.Errors {
			msgs = append(msgs, fmt.Sprintf("%s (%s): %s", e.Op.Label, a.Tildify(e.Op.Path), e.Err))
		}
		return keepBaseline(p, baseline, errors.New(strings.Join(msgs, "; ")))
	}
	seen := map[string]bool{}
	var scopes []string
	user := false
	for _, pl := range res.Changes() {
		// An item key without a project (the hook shim) belongs to the user scope.
		project := ""
		if strings.Contains(pl.Op.Item, "@") {
			_, project = catalog.ParseEntryKey(pl.Op.Item)
		}
		switch {
		case project == "" || !filepath.IsAbs(project):
			user = true
		case !seen[project]:
			seen[project] = true
			scopes = append(scopes, a.Tildify(project))
		}
	}
	slices.Sort(scopes)
	if user {
		scopes = append([]string{"user scope"}, scopes...)
	}
	if len(scopes) > 0 {
		_, _ = fmt.Fprintf(w, "agent-config: re-applied the configuration for %s after an upgrade: %s\n", bin, strings.Join(scopes, ", "))
	}
	return WriteMarker(p, bin)
}

// keepBaseline returns err after pinning the marker to the baseline the failed re-apply started
// from. A partial apply stamps the running version on the records it wrote, so without a
// marker the next start would take that as its baseline and never retry; with the old baseline
// pinned, the running binary stays newer and the next start re-applies again.
func keepBaseline(p paths.Paths, baseline string, err error) error {
	if werr := WriteMarker(p, baseline); werr != nil {
		return errors.Join(err, werr)
	}
	return err
}

// RequestReapply makes the next start of version to re-apply the saved configuration once.
// Self-update calls it after replacing the binary at version from with version to: the old
// binary cannot re-apply the new binary's content itself, so it leaves a marker that is older
// than to (writing to would suppress the re-apply).
//
// Every skip returns (false, nil) before touching the disk: a version that does not parse or a
// to that is not newer than from (a same-version reinstall or a downgrade), a manifest that is
// missing, unreadable or not entirely from the Go era, a TypeScript install not yet taken
// over, a marker from a newer format (left alone), and a baseline (the marker's version, else
// the highest manifest record version) that to does not pass: another agi copy at to or later
// already applied, and re-applying with to would roll its content back. The marker gets from,
// or the baseline when that is lower (for example one a failed re-apply pinned).
func RequestReapply(p paths.Paths, from, to string) (wrote bool, err error) {
	if _, err := version.Parse(from); err != nil {
		return false, nil
	}
	if _, err := version.Parse(to); err != nil {
		return false, nil
	}
	if !version.IsNewer(to, from) {
		return false, nil
	}
	m, err := manifest.Load(p.StatePaths().Manifest)
	if err != nil {
		return false, nil
	}
	baseline, ok := goEra(m)
	if !ok {
		return false, nil
	}
	if detect.FindTSInstall(p).Found() {
		return false, nil
	}
	marker, found, err := ReadMarker(p)
	if err != nil {
		return false, err
	}
	if found {
		if marker.Format > MarkerFormat {
			return false, nil
		}
		if _, err := version.Parse(marker.Version); err == nil {
			baseline = marker.Version
		}
	}
	if !version.IsNewer(to, baseline) {
		return false, nil
	}
	target := from
	if version.IsNewer(from, baseline) {
		target = baseline
	}
	if err := WriteMarker(p, target); err != nil {
		return false, err
	}
	return true, nil
}
