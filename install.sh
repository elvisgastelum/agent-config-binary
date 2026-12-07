#!/bin/sh
# install.sh: install a verified agi (agent-config) on Linux or macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config-binary/main/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --pre
#
# It needs only a POSIX shell, curl (or wget), tar, awk and sha256sum or
# shasum. It never uses sudo and never evaluates downloaded content. The
# checksum is always verified; the signature is verified when cosign (v3+) or
# gh is available, otherwise a warning says only the checksum was checked.
# Any failed check aborts with nothing installed. See docs/install.md.
set -eu

# Release sources (docs/release.md) and signing identities (docs/verify.md).
STABLE_REPO="elvisgastelum/agent-config"
PRE_REPO="elvisgastelum/agent-config-binary"
OIDC_ISSUER="https://token.actions.githubusercontent.com"
IDENTITY_SUFFIX="/.github/workflows/release.yml@refs/heads/main"
# Go releases start at 0.30.0 (0.30.0-0 is the lowest semver of it, so its
# pre-releases count); older agent-config tags are the TypeScript CLI.
MIN_VERSION="0.30.0-0"
RECEIPT_NAME="agi.receipt.json"
ALIASES="agent-config model-ladder"

TMP_DIR=""
STAGED=""
JSON=0
DRY_RUN=0
CHANNEL="stable"
VERSION_PIN="${AGI_VERSION:-}"
REQUIRE_SIGNATURE=0
UNINSTALL=0
BIN_DIR="${AGENT_CONFIG_BIN_DIR:-}"

usage() {
	cat <<'EOF'
Usage: install.sh [options]

Install agi, with agent-config and model-ladder aliases, from GitHub releases.

Options:
  --pre                 Install the newest release, pre-releases included.
  --version <v>         Install exactly this version (also: AGI_VERSION).
  --bin-dir <dir>       Install into <dir> (also: AGENT_CONFIG_BIN_DIR;
                        default: $HOME/.local/bin).
  --require-signature   Fail unless cosign or gh verifies the signature.
  --dry-run             Show what would be installed; change nothing.
  --json                Print one JSON document to stdout; progress goes to stderr.
  --uninstall           Remove agi, its aliases and the install receipt.
  -h, --help            Show this help.
EOF
}

log() { printf '%s\n' "install.sh: $*" >&2; }
warn() { printf '%s\n' "install.sh: warning: $*" >&2; }

# json_str prints $1 as a JSON string.
json_str() {
	printf '%s' "$1" | awk 'BEGIN { ORS = ""; printf "\"" }
		{ if (NR > 1) printf "\\n"
		  gsub(/\\/, "\\\\"); gsub(/"/, "\\\""); gsub(/\t/, "\\t"); gsub(/\r/, "\\r")
		  printf "%s", $0 }
		END { printf "\"" }'
}

die() {
	printf '%s\n' "install.sh: error: $*" >&2
	if [ "$JSON" = 1 ]; then
		printf '{\n  "ok": false,\n  "error": %s\n}\n' "$(json_str "$*")"
	fi
	exit 1
}

cleanup() {
	if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
		rm -rf "$TMP_DIR"
	fi
	for f in $STAGED; do
		rm -f "$f"
	done
}
trap cleanup EXIT
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM

need() {
	command -v "$1" >/dev/null 2>&1 || die "$1 is required but was not found on PATH"
}

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--pre) CHANNEL="pre" ;;
		--version)
			[ $# -ge 2 ] || die "--version needs a value"
			VERSION_PIN="$2"
			shift
			;;
		--version=*) VERSION_PIN="${1#--version=}" ;;
		--bin-dir)
			[ $# -ge 2 ] || die "--bin-dir needs a value"
			BIN_DIR="$2"
			shift
			;;
		--bin-dir=*) BIN_DIR="${1#--bin-dir=}" ;;
		--require-signature) REQUIRE_SIGNATURE=1 ;;
		--dry-run) DRY_RUN=1 ;;
		--json) JSON=1 ;;
		--uninstall) UNINSTALL=1 ;;
		-h | --help)
			usage
			exit 0
			;;
		*) die "unknown option: $1 (see --help)" ;;
		esac
		shift
	done
}

# valid_version accepts semver without a leading v: x.y.z[-pre][+build].
valid_version() {
	printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$'
}

is_prerelease() {
	case "${1%%+*}" in
	*-*) return 0 ;;
	*) return 1 ;;
	esac
}

# semver_cmp prints -1, 0 or 1 comparing $1 with $2 by semver precedence.
semver_cmp() {
	LC_ALL=C awk -v a="$1" -v b="$2" '
	function isnum(s) { return s ~ /^[0-9]+$/ }
	function cmpnum(x, y) {
		sub(/^0+/, "", x); sub(/^0+/, "", y)
		if (length(x) != length(y)) return length(x) < length(y) ? -1 : 1
		if ((x "") == (y "")) return 0
		return (x "") < (y "") ? -1 : 1
	}
	function cmpid(x, y) {
		if (isnum(x) && isnum(y)) return cmpnum(x, y)
		if (isnum(x)) return -1
		if (isnum(y)) return 1
		if ((x "") == (y "")) return 0
		return (x "") < (y "") ? -1 : 1
	}
	BEGIN {
		sub(/\+.*/, "", a); sub(/\+.*/, "", b)
		pa = ""; pb = ""
		i = index(a, "-"); if (i) { pa = substr(a, i + 1); a = substr(a, 1, i - 1) }
		i = index(b, "-"); if (i) { pb = substr(b, i + 1); b = substr(b, 1, i - 1) }
		split(a, x, "."); split(b, y, ".")
		for (k = 1; k <= 3; k++) { c = cmpnum(x[k], y[k]); if (c) { print c; exit } }
		if (pa == "" && pb == "") { print 0; exit }
		if (pa == "") { print 1; exit }
		if (pb == "") { print -1; exit }
		n = split(pa, p, "."); m = split(pb, q, ".")
		for (k = 1; k <= n && k <= m; k++) { c = cmpid(p[k], q[k]); if (c) { print c; exit } }
		print (n < m ? -1 : (n > m ? 1 : 0))
	}'
}

detect_platform() {
	os=$(uname -s)
	case "$os" in
	Linux) OS="linux" ;;
	Darwin) OS="darwin" ;;
	MINGW* | MSYS* | CYGWIN* | Windows*) die "unsupported OS: $os; on Windows see docs/windows.md" ;;
	*) die "unsupported OS: $os (install.sh supports Linux and macOS)" ;;
	esac
	arch=$(uname -m)
	case "$arch" in
	x86_64 | amd64) ARCH="amd64" ;;
	aarch64 | arm64) ARCH="arm64" ;;
	*) die "unsupported architecture: $arch (install.sh supports amd64 and arm64)" ;;
	esac
	# A shell under Rosetta reports x86_64 on Apple silicon; prefer native arm64.
	if [ "$OS" = darwin ] && [ "$ARCH" = amd64 ]; then
		if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
			ARCH="arm64"
		fi
	fi
}

# set_base sets the web and API bases. AGI_RELEASE_BASE_URL is test-only and
# must point at a loopback release server (tools/releaseserver).
set_base() {
	WEB_BASE="https://github.com"
	API_BASE="https://api.github.com"
	PROTO="=https"
	if [ -n "${AGI_RELEASE_BASE_URL:-}" ]; then
		base="${AGI_RELEASE_BASE_URL%/}"
		case "$base" in
		https://* | http://127.0.0.1:* | http://localhost:* | "http://[::1]:"*) ;;
		*) die "AGI_RELEASE_BASE_URL must be https:// or a loopback http:// URL with a port" ;;
		esac
		case "$base" in
		*[!][A-Za-z0-9:/._-]*) die "AGI_RELEASE_BASE_URL has unexpected characters" ;;
		esac
		WEB_BASE="$base"
		API_BASE="$base"
		PROTO="=http,https"
		warn "AGI_RELEASE_BASE_URL is set; downloading from $base (test only)"
	fi
}

pick_fetcher() {
	if command -v curl >/dev/null 2>&1; then
		FETCH="curl"
	elif command -v wget >/dev/null 2>&1; then
		FETCH="wget"
		WGET_HTTPS=""
		if [ "$PROTO" = "=https" ] && wget --help 2>&1 | grep -q -- '--https-only'; then
			WGET_HTTPS="--https-only"
		fi
		warn "curl was not found; wget cannot refuse a redirect to plain http, so install cosign or gh, or pass --require-signature, for a signed download"
	else
		die "curl or wget is required"
	fi
}

# fetch URL FILE downloads URL to FILE, failing on any HTTP error.
fetch() {
	if [ "$FETCH" = curl ]; then
		curl --proto "$PROTO" --proto-redir "$PROTO" --tlsv1.2 -fsSL --retry 2 -o "$2" "$1"
	else
		# shellcheck disable=SC2086 # WGET_HTTPS is empty or one flag
		wget -q $WGET_HTTPS -O "$2" "$1"
	fi
}

# fetch_releases REPO FILE saves the release listing of REPO to FILE.
fetch_releases() {
	fetch "$API_BASE/repos/$1/releases?per_page=100" "$2" ||
		die "could not list the releases of $1"
}

# list_versions FILE prints the release versions in a saved listing, one per
# line, without the leading v. Only well-formed tags are kept.
list_versions() {
	# Each "tag_name": "..." pair; an escaped quote inside a string body
	# (\"tag_name\") cannot match because the key must end in a bare quote.
	# shellcheck disable=SC2020 # three characters to three newlines
	tr ',{}' '\n\n\n' <"$1" |
		sed -n 's/^[[:space:]]*"tag_name"[[:space:]]*:[[:space:]]*"v\([^"]*\)"[[:space:]]*$/\1/p' |
		while IFS= read -r v; do
			if valid_version "$v"; then printf '%s\n' "$v"; fi
		done
}

# newest prints the highest version on stdin that is at least MIN_VERSION,
# keeping pre-releases only when $1 is 1.
newest() {
	best=""
	while IFS= read -r v; do
		if [ "$1" != 1 ] && is_prerelease "$v"; then continue; fi
		[ "$(semver_cmp "$v" "$MIN_VERSION")" -ge 0 ] || continue
		if [ -z "$best" ] || [ "$(semver_cmp "$v" "$best")" -gt 0 ]; then best="$v"; fi
	done
	printf '%s' "$best"
}

resolve_version() {
	if [ -n "$VERSION_PIN" ]; then
		VERSION="${VERSION_PIN#v}"
		valid_version "$VERSION" || die "invalid version: $VERSION_PIN"
		[ "$(semver_cmp "$VERSION" "$MIN_VERSION")" -ge 0 ] ||
			die "version $VERSION predates the Go agi (0.30.0); TypeScript versions are not installed by this script"
		if is_prerelease "$VERSION"; then
			REPO="$PRE_REPO"
			CHANNEL="pre"
		else
			REPO="$STABLE_REPO"
		fi
		return
	fi
	fetch_releases "$STABLE_REPO" "$TMP_DIR/stable.json"
	stable=$(list_versions "$TMP_DIR/stable.json" | newest 0)
	if [ "$CHANNEL" = stable ]; then
		[ -n "$stable" ] ||
			die "no stable agi release exists yet in $STABLE_REPO; run with --pre to install the newest pre-release"
		VERSION="$stable"
		REPO="$STABLE_REPO"
		return
	fi
	fetch_releases "$PRE_REPO" "$TMP_DIR/pre.json"
	pre=$(list_versions "$TMP_DIR/pre.json" | newest 1)
	if [ -n "$pre" ] && { [ -z "$stable" ] || [ "$(semver_cmp "$pre" "$stable")" -gt 0 ]; }; then
		VERSION="$pre"
		REPO="$PRE_REPO"
	elif [ -n "$stable" ]; then
		VERSION="$stable"
		REPO="$STABLE_REPO"
	else
		die "no agi release found in $PRE_REPO or $STABLE_REPO"
	fi
}

pick_hasher() {
	if command -v sha256sum >/dev/null 2>&1; then
		HASHER="sha256sum"
	elif command -v shasum >/dev/null 2>&1; then
		HASHER="shasum -a 256"
	else
		die "sha256sum or shasum is required to verify the download"
	fi
}

sha256_of() {
	# shellcheck disable=SC2086 # HASHER is a command and its flags
	$HASHER "$1" | awk '{ print tolower($1) }'
}

# expected_sum prints the checksum listed for exactly asset $2 in file $1.
expected_sum() {
	awk -v name="$2" '
		{ n = $2; sub(/^\*/, "", n) }
		NF == 2 && n == name && $1 ~ /^[0-9a-fA-F]+$/ && length($1) == 64 { print tolower($1); c++ }
		END { if (c != 1) exit 1 }' "$1"
}

cosign_usable() {
	command -v cosign >/dev/null 2>&1 || return 1
	major=$(cosign version 2>/dev/null | sed -n 's/^GitVersion:[[:space:]]*v\{0,1\}\([0-9][0-9]*\)\..*/\1/p' | head -n 1)
	if [ -z "$major" ] || [ "$major" -lt 3 ]; then
		warn "cosign was found but is not v3 or later; not using it"
		return 1
	fi
}

# gh_usable succeeds when gh is installed and signed in; gh attestation
# verify needs a signed-in gh, and a missing login is not a bad signature.
gh_usable() {
	command -v gh >/dev/null 2>&1 || return 1
	if ! gh auth status >/dev/null 2>&1; then
		warn "gh was found but is not signed in (gh auth login); not using it"
		return 1
	fi
}

# verify_signature checks the signed checksums.txt (cosign) or the archive's
# attestation (gh). It sets SIGNATURE to cosign, gh or none.
verify_signature() {
	identity="https://github.com/$REPO$IDENTITY_SUFFIX"
	SIGNATURE="none"
	if cosign_usable; then
		fetch "$WEB_BASE/$REPO/releases/download/v$VERSION/checksums.txt.sigstore.json" "$TMP_DIR/checksums.txt.sigstore.json" ||
			die "could not download the signature bundle checksums.txt.sigstore.json"
		log "verifying the signature of checksums.txt with cosign"
		cosign verify-blob --bundle "$TMP_DIR/checksums.txt.sigstore.json" \
			--certificate-identity "$identity" \
			--certificate-oidc-issuer "$OIDC_ISSUER" \
			"$TMP_DIR/checksums.txt" >&2 ||
			die "signature verification of checksums.txt failed; nothing was installed"
		SIGNATURE="cosign"
	elif gh_usable; then
		fetch "$WEB_BASE/$REPO/releases/download/v$VERSION/attestation.sigstore.json" "$TMP_DIR/attestation.sigstore.json" ||
			die "could not download the attestation bundle attestation.sigstore.json"
		log "verifying the build attestation of $ASSET with gh"
		gh attestation verify "$TMP_DIR/$ASSET" \
			--bundle "$TMP_DIR/attestation.sigstore.json" \
			--repo "$REPO" \
			--cert-identity "$identity" \
			--cert-oidc-issuer "$OIDC_ISSUER" >&2 ||
			die "attestation verification of $ASSET failed; nothing was installed"
		SIGNATURE="gh"
	elif [ "$REQUIRE_SIGNATURE" = 1 ]; then
		die "--require-signature was given but neither cosign (v3+) nor gh is available"
	else
		warn "neither cosign (v3+) nor gh is available: only the SHA-256 checksum was verified, not the signature"
	fi
}

# path_has DIR succeeds when DIR is an entry of PATH.
path_has() {
	case ":${PATH:-}:" in
	*":$1:"*) return 0 ;;
	*) return 1 ;;
	esac
}

# alias_ours LINK succeeds when LINK is missing or a symlink to agi.
alias_ours() {
	[ ! -e "$1" ] && [ ! -L "$1" ] && return 0
	[ -L "$1" ] || return 1
	# readlink is not POSIX; ls -l prints "name -> target" for a symlink.
	# shellcheck disable=SC2012
	target=$(ls -l "$1" | sed 's/.* -> //')
	[ "$target" = agi ] || [ "$target" = "$BIN_DIR/agi" ]
}

json_list() {
	first=1
	printf '['
	for item in "$@"; do
		if [ "$first" = 1 ]; then first=0; else printf ', '; fi
		json_str "$item"
	done
	printf ']'
}

uninstall() {
	receipt="$BIN_DIR/$RECEIPT_NAME"
	if [ ! -f "$receipt" ] || ! grep -q '"method": "install.sh"' "$receipt"; then
		die "no install.sh receipt at $receipt; refusing to remove files install.sh did not install"
	fi
	removed=""
	for name in $ALIASES; do
		link="$BIN_DIR/$name"
		if [ -L "$link" ] && alias_ours "$link"; then
			[ "$DRY_RUN" = 1 ] || rm -f "$link"
			removed="$removed $link"
		fi
	done
	if [ -f "$BIN_DIR/agi" ]; then
		[ "$DRY_RUN" = 1 ] || rm -f "$BIN_DIR/agi"
		removed="$removed $BIN_DIR/agi"
	fi
	[ "$DRY_RUN" = 1 ] || rm -f "$receipt"
	removed="$removed $receipt"
	for p in $removed; do
		if [ "$DRY_RUN" = 1 ]; then log "would remove $p"; else log "removed $p"; fi
	done
	if [ "$JSON" = 1 ]; then
		# shellcheck disable=SC2086 # paths are split on purpose; BIN_DIR is checked to have no spaces
		printf '{\n  "ok": true,\n  "action": "uninstall",\n  "dry_run": %s,\n  "removed": %s\n}\n' \
			"$([ "$DRY_RUN" = 1 ] && echo true || echo false)" "$(json_list $removed)"
	fi
}

main() {
	parse_args "$@"
	if [ -z "$BIN_DIR" ]; then
		[ -n "${HOME:-}" ] || die "HOME is not set; pass --bin-dir"
		BIN_DIR="$HOME/.local/bin"
	fi
	case "$BIN_DIR" in
	/*) ;;
	*) die "the install directory must be an absolute path: $BIN_DIR" ;;
	esac
	case "$BIN_DIR" in
	*[[:space:]]* | *[*?[]*) die "the install directory must not contain whitespace or *?[: $BIN_DIR" ;;
	esac
	BIN_DIR="${BIN_DIR%/}"

	if [ "$UNINSTALL" = 1 ]; then
		uninstall
		return
	fi

	need uname
	need tar
	need awk
	need mktemp
	detect_platform
	set_base
	pick_fetcher
	pick_hasher
	TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/agi-install.XXXXXX") || die "could not create a temporary directory"

	resolve_version
	ASSET="agent-config_${VERSION}_${OS}_${ARCH}.tar.gz"
	URL="$WEB_BASE/$REPO/releases/download/v$VERSION"
	log "selected agi $VERSION ($CHANNEL) from $REPO for $OS/$ARCH"

	if [ "$DRY_RUN" = 1 ]; then
		log "dry run: would download $URL/$ASSET, verify it and install $BIN_DIR/agi"
		if [ "$JSON" = 1 ]; then
			printf '{\n  "ok": true,\n  "action": "install",\n  "dry_run": true,\n  "version": %s,\n  "channel": %s,\n  "repo": %s,\n  "asset": %s,\n  "bin_dir": %s\n}\n' \
				"$(json_str "$VERSION")" "$(json_str "$CHANNEL")" "$(json_str "$REPO")" \
				"$(json_str "$ASSET")" "$(json_str "$BIN_DIR")"
		fi
		return
	fi

	fetch "$URL/checksums.txt" "$TMP_DIR/checksums.txt" ||
		die "could not download checksums.txt for v$VERSION from $REPO"
	fetch "$URL/$ASSET" "$TMP_DIR/$ASSET" ||
		die "could not download $ASSET (v$VERSION from $REPO)"

	verify_signature

	want=$(expected_sum "$TMP_DIR/checksums.txt" "$ASSET") ||
		die "checksums.txt has no single valid entry for $ASSET; nothing was installed"
	got=$(sha256_of "$TMP_DIR/$ASSET")
	[ "$got" = "$want" ] ||
		die "checksum mismatch for $ASSET (want $want, got $got); nothing was installed"
	log "checksum of $ASSET verified"

	mkdir "$TMP_DIR/x"
	tar -xzf "$TMP_DIR/$ASSET" -C "$TMP_DIR/x" agi ||
		die "could not extract agi from $ASSET"
	bin="$TMP_DIR/x/agi"
	[ -f "$bin" ] && [ ! -L "$bin" ] || die "$ASSET does not contain a regular agi file"
	chmod 755 "$bin"
	ran=$("$bin" --version 2>/dev/null) || die "the downloaded agi does not run on this system"
	[ "$ran" = "$VERSION" ] || die "the downloaded agi reports version $ran, expected $VERSION"

	mkdir -p "$BIN_DIR" || die "could not create $BIN_DIR"
	[ -w "$BIN_DIR" ] || die "$BIN_DIR is not writable; pass --bin-dir or set AGENT_CONFIG_BIN_DIR (install.sh never uses sudo)"
	# Renaming over a symlink replaces the link, not its target, but mv moves
	# into a directory, so a directory (or a link to one) is refused.
	for p in "$BIN_DIR/agi" "$BIN_DIR/$RECEIPT_NAME"; do
		if [ -d "$p" ] || { [ -e "$p" ] && [ ! -f "$p" ]; }; then
			die "$p exists and is not a regular file or symlink; remove it or pass another --bin-dir"
		fi
	done
	if [ -L "$BIN_DIR/agi" ]; then
		warn "replacing the symlink $BIN_DIR/agi (a TypeScript agent-config install?) with the Go agi; run agi finish-upgrade afterwards"
	fi

	# Stage in BIN_DIR so each rename is atomic on the same filesystem.
	stage="$BIN_DIR/.agi.install.$$"
	STAGED="$stage"
	rm -f "$stage"
	cp "$bin" "$stage" || die "could not write to $BIN_DIR"
	chmod 755 "$stage"
	mv -f "$stage" "$BIN_DIR/agi" || die "could not install $BIN_DIR/agi"
	log "installed $BIN_DIR/agi ($VERSION)"

	# The receipt comes before the aliases so --uninstall can always clean up.
	receipt="$BIN_DIR/$RECEIPT_NAME"
	STAGED="$STAGED $receipt.install.$$"
	rm -f "$receipt.install.$$"
	{
		printf '{\n'
		printf '  "schema": 1,\n'
		printf '  "method": "install.sh",\n'
		printf '  "channel": %s,\n' "$(json_str "$CHANNEL")"
		printf '  "version": %s,\n' "$(json_str "$VERSION")"
		printf '  "repo": %s,\n' "$(json_str "$REPO")"
		printf '  "asset": %s,\n' "$(json_str "$ASSET")"
		printf '  "sha256": %s,\n' "$(json_str "$got")"
		printf '  "signature": %s,\n' "$(json_str "$SIGNATURE")"
		printf '  "installed_at": %s\n' "$(json_str "$(date -u +%Y-%m-%dT%H:%M:%SZ)")"
		printf '}\n'
	} >"$receipt.install.$$" || die "could not write the install receipt $receipt"
	mv -f "$receipt.install.$$" "$receipt" || die "could not write the install receipt $receipt"

	linked=""
	for name in $ALIASES; do
		link="$BIN_DIR/$name"
		if alias_ours "$link"; then
			STAGED="$STAGED $link.install.$$"
			rm -f "$link.install.$$"
			if ! ln -s agi "$link.install.$$" || ! mv -f "$link.install.$$" "$link"; then
				die "could not create the $name alias in $BIN_DIR"
			fi
			linked="$linked $link"
		else
			warn "$link exists and is not a link to agi; left it in place (agi finish-upgrade removes a TypeScript wrapper; then run install.sh again for the alias)"
		fi
	done

	if ! path_has "$BIN_DIR"; then
		log "$BIN_DIR is not on your PATH. Add it, for example:"
		log "  echo 'export PATH=\"$BIN_DIR:\$PATH\"' >> ~/.profile"
	fi

	if [ "$JSON" = 1 ]; then
		# shellcheck disable=SC2086 # paths are split on purpose; BIN_DIR has no whitespace
		printf '{\n  "ok": true,\n  "action": "install",\n  "dry_run": false,\n  "version": %s,\n  "channel": %s,\n  "repo": %s,\n  "asset": %s,\n  "bin_dir": %s,\n  "binary": %s,\n  "aliases": %s,\n  "receipt": %s,\n  "signature": %s\n}\n' \
			"$(json_str "$VERSION")" "$(json_str "$CHANNEL")" "$(json_str "$REPO")" \
			"$(json_str "$ASSET")" "$(json_str "$BIN_DIR")" "$(json_str "$BIN_DIR/agi")" \
			"$(json_list $linked)" "$(json_str "$receipt")" "$(json_str "$SIGNATURE")"
	else
		log "done: run 'agi --version' to check"
	fi
}

main "$@"
