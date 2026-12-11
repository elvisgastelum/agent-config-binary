package aur_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

// The repository reads no environment outside internal/paths, so the container
// test is opted in and configured with test flags instead.
//
// runContainer opts in to the Arch container install test: it pulls an image,
// so a plain `go test ./...` never runs it.
var runContainer = flag.Bool("aur-container", false, "build and install the PKGBUILD in an Arch Linux container (pulls an image)")

// containerImage is the Arch Linux image the container test runs in.
var containerImage = flag.String("aur-image", defaultImage, "Arch Linux image for the container test")

const defaultImage = "docker.io/library/archlinux:base-devel"

func repoPath(parts ...string) string {
	return filepath.Join(append([]string{"..", "..", ".."}, parts...)...)
}

// distDir is the GoReleaser dist directory of a snapshot build.
func distDir() string { return repoPath("dist") }

// pkgbuildPath returns where GoReleaser renders the PKGBUILD: the dist's
// aur/agent-config-bin.pkgbuild.
func pkgbuildPath() string {
	return filepath.Join(distDir(), "aur", "agent-config-bin.pkgbuild")
}

// pointPKGBUILDAtServer rewrites every GitHub URL in the PKGBUILD to the
// release server at base (no trailing slash), which serves the same path layout.
func pointPKGBUILDAtServer(pkgbuild, base string) string {
	return strings.ReplaceAll(pkgbuild, "https://github.com/", strings.TrimRight(base, "/")+"/")
}

var downloadTag = regexp.MustCompile(`/releases/download/[^/"]+/`)

// useServerTag points every release download in the PKGBUILD at tag. A
// snapshot PKGBUILD names a placeholder tag while the release server serves
// "v" + the snapshot version, so the tag has to match before makepkg downloads.
func useServerTag(pkgbuild, tag string) string {
	return downloadTag.ReplaceAllLiteralString(pkgbuild, "/releases/download/"+tag+"/")
}

const pkgbuildSnippet = `source_aarch64=("${pkgname}_${pkgver}_aarch64.tar.gz::https://github.com/o/r/releases/download/v0.0.0/agent-config_1_linux_arm64.tar.gz")` + "\n" +
	`source_x86_64=("${pkgname}_${pkgver}_x86_64.tar.gz::https://github.com/o/r/releases/download/v0.0.0/agent-config_1_linux_amd64.tar.gz")`

func TestUseServerTag(t *testing.T) {
	want := `source_aarch64=("${pkgname}_${pkgver}_aarch64.tar.gz::https://github.com/o/r/releases/download/v1.2.3-0.snapshot+abc/agent-config_1_linux_arm64.tar.gz")` + "\n" +
		`source_x86_64=("${pkgname}_${pkgver}_x86_64.tar.gz::https://github.com/o/r/releases/download/v1.2.3-0.snapshot+abc/agent-config_1_linux_amd64.tar.gz")`
	if got := useServerTag(pkgbuildSnippet, "v1.2.3-0.snapshot+abc"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPointPKGBUILDAtServer(t *testing.T) {
	const base = "http://127.0.0.1:4321"
	tests := []struct {
		name string
		base string
		in   string
		want string
	}{
		{
			name: "both source lines",
			base: base,
			in:   pkgbuildSnippet,
			want: `source_aarch64=("${pkgname}_${pkgver}_aarch64.tar.gz::http://127.0.0.1:4321/o/r/releases/download/v0.0.0/agent-config_1_linux_arm64.tar.gz")` + "\n" +
				`source_x86_64=("${pkgname}_${pkgver}_x86_64.tar.gz::http://127.0.0.1:4321/o/r/releases/download/v0.0.0/agent-config_1_linux_amd64.tar.gz")`,
		},
		{
			name: "url line is rewritten too",
			base: base,
			in:   `url='https://github.com/o/r'`,
			want: `url='http://127.0.0.1:4321/o/r'`,
		},
		{
			name: "trailing slash on base is not doubled",
			base: base + "/",
			in:   `source=("https://github.com/o/r/x")`,
			want: `source=("http://127.0.0.1:4321/o/r/x")`,
		},
		{
			name: "other text is untouched",
			base: base,
			in:   `provides=('agent-config')` + "\n" + `url='https://example.com/a'`,
			want: `provides=('agent-config')` + "\n" + `url='https://example.com/a'`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pointPKGBUILDAtServer(tt.in, tt.base)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if strings.Contains(got, "https://github.com/") && strings.Contains(tt.in, "https://github.com/") {
				t.Errorf("still points at github.com: %q", got)
			}
			if strings.Contains(got, "//o/") || strings.Contains(got, "4321//") {
				t.Errorf("doubled slash in %q", got)
			}
		})
	}
}

// readPKGBUILD reads the rendered PKGBUILD or skips when it has not been built.
func readPKGBUILD(t *testing.T) string {
	t.Helper()
	path := pkgbuildPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("no rendered PKGBUILD at %s: run `goreleaser release --snapshot --clean --skip=sign` first", path)
	}
	if err != nil {
		t.Fatalf("read PKGBUILD: %v", err)
	}
	return string(data)
}

func TestRenderedPKGBUILD(t *testing.T) {
	pkgbuild := readPKGBUILD(t)
	for _, want := range []string{
		`pkgname='agent-config-bin'`,
		`install=agent-config.install`,
		`provides=('agent-config')`,
		`install -Dm755 "./agi" "${pkgdir}/usr/bin/agi"`,
		`ln -s agi "${pkgdir}/usr/bin/agent-config"`,
		`ln -s agi "${pkgdir}/usr/bin/model-ladder"`,
		`"./LICENSE"`,
		`/usr/share/licenses/${pkgname}/LICENSE`,
	} {
		if !strings.Contains(pkgbuild, want) {
			t.Errorf("PKGBUILD lacks %q", want)
		}
	}

	arch := regexp.MustCompile(`(?m)^arch=\(([^)]*)\)`).FindStringSubmatch(pkgbuild)
	if arch == nil {
		t.Error("PKGBUILD has no arch=(...) line")
	} else {
		for _, a := range []string{"'x86_64'", "'aarch64'"} {
			if !strings.Contains(arch[1], a) {
				t.Errorf("arch=(%s) lacks %s", arch[1], a)
			}
		}
	}

	for _, tt := range []struct{ arch, suffix string }{
		{"x86_64", "_linux_amd64.tar.gz"},
		{"aarch64", "_linux_arm64.tar.gz"},
	} {
		src := regexp.MustCompile(`(?m)^source_` + tt.arch + `=\(.*\)$`).FindString(pkgbuild)
		if src == "" {
			t.Errorf("PKGBUILD has no source_%s line", tt.arch)
		} else {
			if !strings.Contains(src, "https://github.com/elvisgastelum/agent-config-binary/releases/download/") {
				t.Errorf("source_%s does not name a releases/download/ URL on elvisgastelum/agent-config-binary: %q", tt.arch, src)
			}
			if !strings.HasSuffix(src, tt.suffix+`")`) {
				t.Errorf("source_%s does not end in %s: %q", tt.arch, tt.suffix, src)
			}
		}
		if !regexp.MustCompile(`(?m)^sha256sums_` + tt.arch + `=\('[0-9a-f]{64}'\)$`).MatchString(pkgbuild) {
			t.Errorf("PKGBUILD has no 64-hex sha256sums_%s line", tt.arch)
		}
	}
}

// containerRuntime returns the first working container runtime, docker then
// podman. A runtime counts as working when `<rt> info` succeeds (a docker CLI
// without a running daemon does not).
func containerRuntime() (string, bool) {
	for _, rt := range []string{"docker", "podman"} {
		path, err := exec.LookPath(rt)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err = exec.CommandContext(ctx, path, "info").Run()
		cancel()
		if err == nil {
			return path, true
		}
	}
	return "", false
}

// installScript runs as root in the Arch container. makepkg refuses root, so
// it builds as a throwaway user; the package is a prebuilt binary with no
// dependencies, hence --nodeps.
const installScript = `
useradd -m builder
install -o builder -g builder /pkg/PKGBUILD /home/builder/PKGBUILD
install -o builder -g builder /pkg/agent-config.install /home/builder/agent-config.install
su builder -c 'cd ~ && makepkg -f --nodeps --noconfirm'
pacman -U --noconfirm /home/builder/agent-config-bin-*.pkg.tar.*
echo "AGI_VERSION=$(agi --version)"
echo "AGENT_CONFIG_VERSION=$(agent-config --version)"
echo "MODEL_LADDER_VERSION=$(model-ladder --version)"
pacman -Qi agent-config-bin
echo "AGENT_CONFIG_LINK=$(readlink /usr/bin/agent-config)"
echo "MODEL_LADDER_LINK=$(readlink /usr/bin/model-ladder)"
echo AUR_INSTALL_OK
`

func TestArchContainerInstallsSnapshotPackage(t *testing.T) {
	if !*runContainer {
		t.Skip("pass -aur-container to build and install the PKGBUILD in an Arch Linux container (pulls an image)")
	}
	rt, ok := containerRuntime()
	if !ok {
		t.Fatal("-aur-container is set but neither docker nor podman works (`<runtime> info` failed)")
	}
	pkgbuild := readPKGBUILD(t)
	srv := releaseserver.StartT(t, releaseserver.Options{Dir: distDir()})
	version := srv.Release.Version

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

	image := *containerImage

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	// The Arch image is x86_64 only, so always run it as linux/amd64 (the
	// x86_64 archive). --network host lets the container reach the release
	// server, which listens on the host's loopback only.
	cmd := exec.CommandContext(ctx, rt, "run", "--rm", "--network", "host", "--platform", "linux/amd64",
		"-v", dir+":/pkg:ro", image, "bash", "-ec", installScript)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err = cmd.Run()
	out := buf.String()
	if err != nil {
		t.Fatalf("%s run %s: %v\n%s", rt, image, err, out)
	}
	t.Logf("container output:\n%s", out)

	for _, want := range []string{
		"AUR_INSTALL_OK",
		"AGENT_CONFIG_LINK=agi",
		"MODEL_LADDER_LINK=agi",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("container output lacks %q", want)
		}
	}
	for _, prefix := range []string{"AGI_VERSION=", "AGENT_CONFIG_VERSION=", "MODEL_LADDER_VERSION="} {
		if got := versionLine(out, prefix); !strings.Contains(got, version) {
			t.Errorf("%s%q, want it to contain %q", prefix, got, version)
		}
	}
	if !regexp.MustCompile(`(?m)^Name\s+: agent-config-bin$`).MatchString(out) {
		t.Errorf("pacman -Qi did not report Name            : agent-config-bin:\n%s", out)
	}
}

// versionLine returns the rest of the first output line that starts with prefix.
func versionLine(out, prefix string) string {
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			return rest
		}
	}
	return ""
}
