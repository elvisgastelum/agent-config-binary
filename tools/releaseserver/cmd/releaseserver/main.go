// Command releaseserver serves a GoReleaser snapshot dist/ directory on
// loopback in the GitHub Releases layout, for install and self-update tests.
//
// Usage:
//
//	go run ./tools/releaseserver/cmd/releaseserver [-dir dist] [-addr 127.0.0.1:0]
//	    [-repo owner/name]... [-tag vX] [-stable] [-url-file path]
//
// On start it prints one line, AGI_RELEASE_BASE_URL=http://127.0.0.1:<port>,
// to stdout (and writes the bare URL to -url-file when given), then serves
// until SIGINT or SIGTERM. See docs/release.md, "Local release server".
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

type repoList []string

func (r *repoList) String() string     { return strings.Join(*r, ",") }
func (r *repoList) Set(v string) error { *r = append(*r, v); return nil }

func main() {
	var opts releaseserver.Options
	var repos repoList
	var urlFile string
	flag.StringVar(&opts.Dir, "dir", "dist", "GoReleaser dist directory to serve")
	flag.StringVar(&opts.Addr, "addr", releaseserver.DefaultAddr, "loopback host:port to listen on (port 0 picks a free one)")
	flag.Var(&repos, "repo", "owner/name to serve, repeatable (default: "+strings.Join(releaseserver.DefaultRepos, " and ")+")")
	flag.StringVar(&opts.Tag, "tag", "", "release tag (default: v<version from the archive names>)")
	flag.BoolVar(&opts.Stable, "stable", false, "publish as a stable release, so /releases/latest serves it")
	flag.StringVar(&urlFile, "url-file", "", "also write the base URL to this file once listening")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "releaseserver: unexpected arguments %v\n", flag.Args())
		os.Exit(2)
	}
	opts.Repos = repos

	s, err := releaseserver.Start(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer s.Close()
	if urlFile != "" {
		// Write then rename, so a script polling for the file never reads it half written.
		tmp := urlFile + ".tmp"
		err := os.WriteFile(tmp, []byte(s.URL+"\n"), 0o644)
		if err == nil {
			err = os.Rename(tmp, urlFile)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "releaseserver: write url file: %v\n", err)
			os.Exit(1)
		}
	}
	fmt.Printf("%s=%s\n", releaseserver.EnvBaseURL, s.URL)
	fmt.Fprintf(os.Stderr, "releaseserver: serving %s (prerelease=%t, %d assets) for %s\n",
		s.Release.Tag, s.Release.Prerelease, len(s.Release.Assets), strings.Join(s.Repos, ", "))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}
