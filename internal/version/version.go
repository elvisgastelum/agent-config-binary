// Package version holds the CLI version and semver helpers.
package version

// Version is the CLI version. It is set at build time with
// -ldflags "-X github.com/elvisgastelum/agent-config/internal/version.Version=X.Y.Z".
var Version = "0.30.0-dev"

// FirstGoVersion is the lowest version of the Go era; anything below it is
// the TypeScript era.
const FirstGoVersion = "0.30.0-0"

// String returns the current version.
func String() string {
	return Version
}

// IsNewer reports whether v is a newer semver than than. It is false when
// either value does not parse.
func IsNewer(v, than string) bool {
	a, err := Parse(v)
	if err != nil {
		return false
	}
	b, err := Parse(than)
	if err != nil {
		return false
	}
	return Compare(a, b) > 0
}

// IsTSEra reports whether v parses and is older than FirstGoVersion.
func IsTSEra(v string) bool {
	a, err := Parse(v)
	if err != nil {
		return false
	}
	first, err := Parse(FirstGoVersion)
	if err != nil {
		return false
	}
	return Compare(a, first) < 0
}
