package aur_test

import (
	"bytes"
	"context"
	_ "embed"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/tests/packages/internal/tshandoff"
	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

// The repository reads no environment outside internal/paths, so the hand-off
// test is opted in and configured with test flags instead.
//
// runHandoff opts in to the hand-off test: it clones the TypeScript CLI and runs
// its real installer in an Arch container, so a plain `go test ./...` never runs it.
var runHandoff = flag.Bool("handoff", false, "run finish-upgrade from the installed AUR package over a real TypeScript agent-config install (clones the TypeScript repo, pulls an image)")

var tsRef = flag.String("ts-ref", tshandoff.DefaultRef, "TypeScript agent-config git ref to install")

var tsRepo = flag.String("ts-repo", tshandoff.DefaultRepo, "TypeScript agent-config repository (URL or local path)")

// handoffScript runs as root in the container: it installs the package and runs
// finish-upgrade over TypeScript installs in two users' homes.
//
//go:embed handoff.sh
var handoffScript string

func TestAURHandoff(t *testing.T) {
	if !*runHandoff {
		t.Skip("pass -handoff to run finish-upgrade from the installed AUR package over a real TypeScript agent-config install")
	}
	rt, ok := containerRuntime()
	if !ok {
		t.Fatal("-handoff is set but neither docker nor podman works (`<runtime> info` failed)")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("-handoff is set but git is not on PATH: %v", err)
	}
	pkgbuild := readPKGBUILD(t)
	srv := releaseserver.StartT(t, releaseserver.Options{Dir: distDir()})

	dir := t.TempDir()
	rewritten := useServerTag(pointPKGBUILDAtServer(pkgbuild, srv.URL), srv.Release.Tag)
	if err := os.WriteFile(filepath.Join(dir, "PKGBUILD"), []byte(rewritten), 0o644); err != nil {
		t.Fatalf("write PKGBUILD: %v", err)
	}
	// The PKGBUILD names install=agent-config.install, which makepkg reads beside it.
	installFile, err := os.ReadFile(filepath.Join("..", "..", "..", "packaging", "aur", "agent-config.install"))
	if err != nil {
		t.Fatalf("read agent-config.install: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent-config.install"), installFile, 0o644); err != nil {
		t.Fatalf("write agent-config.install: %v", err)
	}
	clone := tshandoff.Clone(t, *tsRepo, *tsRef)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	// The Arch image is x86_64 only, so always run it as linux/amd64 (the
	// x86_64 archive). --network host lets the container reach the release
	// server, which listens on the host's loopback only.
	cmd := exec.CommandContext(ctx, rt, "run", "--rm", "--network", "host", "--platform", "linux/amd64",
		"-v", dir+":/pkg:ro", "-v", clone+":/ts:ro",
		"-e", "TS_REF="+*tsRef, "-e", "WANT_VERSION="+srv.Release.Version,
		*containerImage, "bash", "-c", handoffScript)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err = cmd.Run()
	out := buf.String()
	t.Logf("container output:\n%s", out)
	if err != nil {
		t.Fatalf("%s run %s: %v", rt, *containerImage, err)
	}

	if !strings.Contains(out, "AUR_HANDOFF_OK") {
		t.Errorf("container output lacks AUR_HANDOFF_OK")
	}
	// The script runs the path the pacman message names (or /usr/bin/agi), so
	// the message is checked here against the package's agi.
	tshandoff.CheckMessage(t, between(out, "PACMAN_OUT_BEGIN", "PACMAN_OUT_END"), "/usr/bin/agi")
}

// between returns the text between the first begin marker line and the next end marker.
func between(out, begin, end string) string {
	_, rest, ok := strings.Cut(out, begin)
	if !ok {
		return ""
	}
	text, _, _ := strings.Cut(rest, end)
	return text
}
