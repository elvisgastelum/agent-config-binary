#!/bin/sh
# install.sh: install a verified agi (agent-config) on Linux or macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --pre
#
# It needs only a POSIX shell, curl (or wget), tar, awk and sha256sum or
# shasum. It never uses sudo and never evaluates downloaded content. The
# checksum is always verified; the signature is verified when cosign (v3+) or
# gh is available, otherwise a warning says only the checksum was checked.
# When a TypeScript agent-config install is found (through an agent-config
# wrapper on PATH, else AGENT_CONFIG_HOME/AGENT_CONFIG_BIN_DIR, else
# ~/.local/share/agent-config and ~/.local/bin), it runs the downloaded agi's
# finish-upgrade --yes before linking agi, and leaves the TypeScript install
# working if that fails.
# Any failed check aborts with nothing installed. See docs/install.md.
set -eu

# Release sources (docs/release.md) and signing identities (docs/verify.md).
AGI_REPO="elvisgastelum/agent-config"
# Pre-cutover pre-releases: archived, still listed by --pre so it keeps working
# until the first pre-release lands on AGI_REPO.
LEGACY_PRE_REPO="elvisgastelum/agent-config-binary"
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
BIN_DIR_SET=0
TS_HOME=""
TS_BIN=""
TS_FOUND=0
HANDOFF_PARTIAL=0
WRAPPER_COUNT=0
HANDOFF_RUNNING=0

usage() {
	cat <<'EOF'
Usage: install.sh [options]

Install agi, with agent-config and model-ladder aliases, from GitHub releases.

When a TypeScript agent-config install is found (through an agent-config
wrapper on PATH, else AGENT_CONFIG_HOME/AGENT_CONFIG_BIN_DIR, else
~/.local/share/agent-config and ~/.local/bin), install.sh runs the downloaded
agi's finish-upgrade --yes before linking agi, and leaves the TypeScript
install working if that fails. Its wrapper directory is the default install
directory.

Options:
  --pre                 Install the newest release, pre-releases included.
  --version <v>         Install exactly this version (also: AGI_VERSION).
  --bin-dir <dir>       Install into <dir> (also: AGENT_CONFIG_BIN_DIR;
                        default: the TypeScript wrapper directory, else
                        $HOME/.local/bin).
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
# on_signal CODE undoes an interrupted finish-upgrade, then cleans up and exits.
on_signal() {
	if [ "$HANDOFF_RUNNING" = 1 ]; then
		HANDOFF_RUNNING=0
		restore_wrappers
	fi
	cleanup
	exit "$1"
}
trap 'on_signal 130' INT
trap 'on_signal 143' TERM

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

# auth_header writes "Authorization: Bearer <token>" from GH_TOKEN, else
# GITHUB_TOKEN, to a file in TMP_DIR and prints its path; it prints nothing
# when no usable token is set. The token goes only to the release listing on
# https://api.github.com, never to downloads or AGI_RELEASE_BASE_URL, and it
# never reaches argv, logs or xtrace output.
auth_header() {
	[ "$API_BASE" = "https://api.github.com" ] || return 0
	case $- in
	*x*) set +x; AUTH_XTRACE=1 ;;
	*) AUTH_XTRACE=0 ;;
	esac
	AUTH_FILE=""
	AUTH_TOKEN="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
	case "$AUTH_TOKEN" in
	"") ;;
	*[!A-Za-z0-9_.-]*) warn "GH_TOKEN/GITHUB_TOKEN has unexpected characters; listing releases without it" ;;
	*)
		AUTH_FILE="$TMP_DIR/auth-header"
		(umask 077 && printf 'Authorization: Bearer %s\n' "$AUTH_TOKEN" >"$AUTH_FILE") || AUTH_FILE=""
		;;
	esac
	AUTH_TOKEN=""
	[ "$AUTH_XTRACE" = 1 ] && set -x
	[ -z "$AUTH_FILE" ] || printf '%s' "$AUTH_FILE"
}

# fetch_auth URL FILE HEADER fetches URL to FILE with the header in the file
# HEADER, following no redirect so the header stays on that host. It succeeds
# only on HTTP 200, and returns 2 when the server rejects the token (401).
fetch_auth() {
	if [ "$FETCH" = curl ]; then
		code=$(curl --proto "$PROTO" --tlsv1.2 -sS --retry 2 -H @"$3" -w '%{http_code}' -o "$2" "$1") || return 1
		[ "$code" = 200 ] && return 0
		[ "$code" = 401 ] && return 2
		return 1
	fi
	# wget reads the header from a wgetrc file, so it never reaches argv.
	(umask 077 && sed 's/^/header = /' "$3" >"$3.wgetrc") || return 1
	rc=0
	# shellcheck disable=SC2086 # WGET_HTTPS is empty or one flag
	WGETRC="$3.wgetrc" wget -q $WGET_HTTPS --max-redirect=0 -O "$2" "$1" || rc=$?
	rm -f "$3.wgetrc"
	[ "$rc" = 0 ] && return 0
	[ "$rc" = 6 ] && return 2
	return 1
}

# fetch_releases REPO FILE saves the release listing of REPO to FILE. With a
# token (auth_header) it tries an authenticated request first, which raises the
# GitHub API rate limit, and falls back to an anonymous one when that fails.
fetch_releases() {
	url="$API_BASE/repos/$1/releases?per_page=100"
	header=$(auth_header)
	if [ -n "$header" ]; then
		rc=0
		fetch_auth "$url" "$2" "$header" || rc=$?
		rm -f "$header"
		[ "$rc" = 0 ] && return 0
		if [ "$rc" = 2 ]; then
			warn "GitHub rejected GH_TOKEN/GITHUB_TOKEN; listing the releases of $1 without it"
		fi
	fi
	fetch "$url" "$2" ||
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
		REPO="$AGI_REPO"
		if is_prerelease "$VERSION"; then
			CHANNEL="pre"
			fetch_releases "$AGI_REPO" "$TMP_DIR/agi.json"
			if ! list_versions "$TMP_DIR/agi.json" | grep -Fxq -- "$VERSION"; then
				fetch_releases "$LEGACY_PRE_REPO" "$TMP_DIR/legacy.json"
				if list_versions "$TMP_DIR/legacy.json" | grep -Fxq -- "$VERSION"; then
					REPO="$LEGACY_PRE_REPO"
				fi
			fi
		fi
		return
	fi
	fetch_releases "$AGI_REPO" "$TMP_DIR/agi.json"
	if [ "$CHANNEL" = stable ]; then
		stable=$(list_versions "$TMP_DIR/agi.json" | newest 0)
		[ -n "$stable" ] ||
			die "no stable agi release exists yet in $AGI_REPO; run with --pre to install the newest pre-release"
		VERSION="$stable"
		REPO="$AGI_REPO"
		return
	fi
	best=$(list_versions "$TMP_DIR/agi.json" | newest 1)
	fetch_releases "$LEGACY_PRE_REPO" "$TMP_DIR/legacy.json"
	legacy=$(list_versions "$TMP_DIR/legacy.json" | newest 1)
	if [ -n "$legacy" ] && { [ -z "$best" ] || [ "$(semver_cmp "$legacy" "$best")" -gt 0 ]; }; then
		VERSION="$legacy"
		REPO="$LEGACY_PRE_REPO"
	elif [ -n "$best" ]; then
		VERSION="$best"
		REPO="$AGI_REPO"
	else
		die "no agi release found in $AGI_REPO or $LEGACY_PRE_REPO"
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

# hook_findable succeeds when the Go hook shim can find agi in BIN_DIR: it
# searches PATH and a fixed list of directories.
hook_findable() {
	path_has "$BIN_DIR" && return 0
	case "$BIN_DIR" in
	"${HOME:-/nonexistent}/.local/bin" | /opt/homebrew/bin | /usr/local/bin | /home/linuxbrew/.linuxbrew/bin | /usr/bin) return 0 ;;
	esac
	return 1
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

# ts_value FILE NAME prints the single-quoted body of the first
# "export NAME='...'" line in FILE when it is an absolute path with no single
# quote; otherwise it prints nothing. The text is only read, never evaluated.
ts_value() {
	v=$(sed -n "s/^export $2='\([^']*\)'\$/\1/p" "$1" | head -n 1)
	case "$v" in
	/*) printf '%s' "$v" ;;
	esac
}

# ts_wrapper FILE succeeds when FILE is a TypeScript agent-config wrapper whose
# home has dist/cli.mjs; it sets W_HOME and W_BIN.
ts_wrapper() {
	[ -f "$1" ] && [ ! -L "$1" ] || return 1
	[ "$(head -n 1 "$1")" = '#!/bin/sh' ] || return 1
	grep -q '^export AGENT_CONFIG_HOME=' "$1" || return 1
	grep -q 'dist/cli.mjs' "$1" || return 1
	W_HOME=$(ts_value "$1" AGENT_CONFIG_HOME)
	[ -n "$W_HOME" ] || return 1
	[ -f "$W_HOME/dist/cli.mjs" ] || return 1
	W_BIN=$(ts_value "$1" AGENT_CONFIG_BIN_DIR)
	if [ -z "$W_BIN" ]; then W_BIN=$(dirname "$1"); fi
}

# find_ts_install sets TS_HOME, TS_BIN and TS_FOUND (1 when the TypeScript
# agent-config checkout has dist/cli.mjs).
find_ts_install() {
	TS_HOME=""
	TS_BIN=""
	oldifs=$IFS
	set -f
	IFS=:
	# shellcheck disable=SC2086 # PATH is split on purpose; globbing is off
	for d in $PATH; do
		case "$d" in
		/*) ;;
		*) continue ;;
		esac
		for n in agent-config model-ladder; do
			if ts_wrapper "$d/$n"; then
				TS_HOME="$W_HOME"
				TS_BIN="$W_BIN"
				break 2
			fi
		done
	done
	IFS=$oldifs
	set +f
	if [ -z "$TS_HOME" ]; then
		TS_HOME="${AGENT_CONFIG_HOME:-${HOME:-}/.local/share/agent-config}"
		TS_BIN="${AGENT_CONFIG_BIN_DIR:-${HOME:-}/.local/bin}"
	fi
	TS_FOUND=0
	if [ -f "$TS_HOME/dist/cli.mjs" ]; then TS_FOUND=1; fi
}

# handoff_field prints the JSON handoff member, or nothing without a
# TypeScript install.
handoff_field() {
	if [ "$TS_FOUND" = 1 ]; then
		printf ',\n  "handoff": %s' "$(json_str "$TS_HOME")"
	fi
}

# backup_wrappers saves the agi, agent-config and model-ladder entries of
# TS_BIN and BIN_DIR under TMP_DIR/wrappers as numbered N.path, N.kind
# (link or file) and N.target or N.data files.
backup_wrappers() {
	w="$TMP_DIR/wrappers"
	mkdir "$w" || die "could not back up the wrappers; nothing was changed"
	WRAPPER_COUNT=0
	for d in "$TS_BIN" "$BIN_DIR"; do
		if [ "$d" = "$BIN_DIR" ] && [ "$BIN_DIR" = "$TS_BIN" ] && [ "$WRAPPER_COUNT" != 0 ]; then continue; fi
		for name in agi $ALIASES; do
			p="$d/$name"
			if [ -L "$p" ]; then
				WRAPPER_COUNT=$((WRAPPER_COUNT + 1))
				# shellcheck disable=SC2012
				target=$(ls -l "$p" | sed 's/.* -> //')
				{
					printf '%s\n' "$p" >"$w/$WRAPPER_COUNT.path" &&
						printf 'link\n' >"$w/$WRAPPER_COUNT.kind" &&
						printf '%s\n' "$target" >"$w/$WRAPPER_COUNT.target"
				} || die "could not back up $p; nothing was changed"
			elif [ -f "$p" ]; then
				WRAPPER_COUNT=$((WRAPPER_COUNT + 1))
				{
					printf '%s\n' "$p" >"$w/$WRAPPER_COUNT.path" &&
						printf 'file\n' >"$w/$WRAPPER_COUNT.kind" &&
						cp -p "$p" "$w/$WRAPPER_COUNT.data"
				} || die "could not back up $p; nothing was changed"
			fi
		done
	done
}

# restore_wrappers recreates each backed-up entry that is now missing; it never
# overwrites a path that exists.
restore_wrappers() {
	i=1
	while [ "$i" -le "$WRAPPER_COUNT" ]; do
		path=$(cat "$TMP_DIR/wrappers/$i.path")
		if [ ! -e "$path" ] && [ ! -L "$path" ]; then
			if [ "$(cat "$TMP_DIR/wrappers/$i.kind")" = link ]; then
				target=$(cat "$TMP_DIR/wrappers/$i.target")
				ln -s "$target" "$path" || warn "could not restore $path"
			else
				cp -p "$TMP_DIR/wrappers/$i.data" "$path" || warn "could not restore $path"
			fi
		fi
		i=$((i + 1))
	done
}

# handoff runs the staged agi's finish-upgrade to take over the TypeScript
# install. On failure it rolls back and dies; HANDOFF_PARTIAL=1 means the
# take-over finished and only removing the checkout or wrappers failed.
handoff() {
	backup_wrappers
	err="$TMP_DIR/finish-upgrade.err"
	run_path="$PATH"
	case "$TS_BIN" in
	*:*) ;;
	*) run_path="$TS_BIN:$PATH" ;;
	esac
	log "taking over the TypeScript install at $TS_HOME with agi finish-upgrade"
	# stdin is /dev/null: install.sh is usually piped into sh and a child
	# reading stdin would eat the rest of the script.
	HANDOFF_RUNNING=1
	if PATH="$run_path" "$bin" finish-upgrade --yes </dev/null >&2 2>"$err"; then
		fu=0
	else
		fu=$?
	fi
	HANDOFF_RUNNING=0
	cat "$err" >&2
	if [ "$fu" = 0 ]; then
		log "finish-upgrade took over the TypeScript install"
	elif ! grep -q '^error: finish-upgrade failed:' "$err" &&
		grep -Eq '^error: (the TypeScript checkout and wrappers were left:|could not remove )' "$err"; then
		warn "agi finish-upgrade took over the hooks but left part of the TypeScript checkout or wrappers; installing agi so the hooks keep working"
		HANDOFF_PARTIAL=1
	else
		rm -f "$bin" "$stage"
		restore_wrappers
		die "agi finish-upgrade failed (exit $fu); agi was not installed and the TypeScript install at $TS_HOME was left in place"
	fi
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
	if [ -n "$BIN_DIR" ]; then BIN_DIR_SET=1; fi
	if [ "$UNINSTALL" != 1 ]; then
		find_ts_install
		if [ "$TS_FOUND" = 1 ]; then
			log "found a TypeScript agent-config install at $TS_HOME (wrappers in $TS_BIN)"
		fi
	fi
	if [ "$BIN_DIR_SET" = 0 ]; then
		if [ "$TS_FOUND" = 1 ]; then
			BIN_DIR="$TS_BIN"
		else
			[ -n "${HOME:-}" ] || die "HOME is not set; pass --bin-dir"
			BIN_DIR="$HOME/.local/bin"
		fi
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

	if [ "$TS_FOUND" = 1 ] && [ "$DRY_RUN" != 1 ] && ! hook_findable; then
		die "$BIN_DIR is not on PATH, so the agi hooks could not find agi after the take-over; add it to PATH or pass --bin-dir with a directory on PATH; nothing was changed"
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
		if [ "$TS_FOUND" = 1 ]; then
			log "dry run: would run agi finish-upgrade to take over the TypeScript install at $TS_HOME before linking agi"
			if ! hook_findable; then
				warn "$BIN_DIR is not on PATH, so the agi hooks could not find agi after the take-over; add it to PATH or pass --bin-dir with a directory on PATH"
			fi
		fi
		if [ "$JSON" = 1 ]; then
			printf '{\n  "ok": true,\n  "action": "install",\n  "dry_run": true,\n  "version": %s,\n  "channel": %s,\n  "repo": %s,\n  "asset": %s,\n  "bin_dir": %s%s\n}\n' \
				"$(json_str "$VERSION")" "$(json_str "$CHANNEL")" "$(json_str "$REPO")" \
				"$(json_str "$ASSET")" "$(json_str "$BIN_DIR")" "$(handoff_field)"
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
	# Stage in BIN_DIR so each rename is atomic on the same filesystem. The
	# stage comes before the hand-off so only one rename can fail after it.
	stage="$BIN_DIR/.agi.install.$$"
	STAGED="$stage"
	rm -f "$stage"
	cp "$bin" "$stage" || die "could not write to $BIN_DIR"
	chmod 755 "$stage"

	if [ "$TS_FOUND" = 1 ]; then
		handoff
	elif [ -L "$BIN_DIR/agi" ]; then
		warn "replacing the symlink $BIN_DIR/agi (a TypeScript agent-config install?) with the Go agi; run agi finish-upgrade afterwards"
	fi

	if ! mv -f "$stage" "$BIN_DIR/agi"; then
		if [ "$TS_FOUND" = 1 ]; then
			# The hand-off ran: keep the staged agi for the user to move.
			STAGED=""
			die "could not move the staged agi into place; the hooks need it: run mv -f '$stage' '$BIN_DIR/agi'"
		fi
		die "could not install $BIN_DIR/agi"
	fi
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

	if [ "$HANDOFF_PARTIAL" = 1 ]; then
		die "the TypeScript checkout or wrappers at $TS_HOME / $TS_BIN were not fully removed; run the commands printed above, then run install.sh again"
	fi

	if [ "$JSON" = 1 ]; then
		# shellcheck disable=SC2086 # paths are split on purpose; BIN_DIR has no whitespace
		printf '{\n  "ok": true,\n  "action": "install",\n  "dry_run": false,\n  "version": %s,\n  "channel": %s,\n  "repo": %s,\n  "asset": %s,\n  "bin_dir": %s,\n  "binary": %s,\n  "aliases": %s,\n  "receipt": %s,\n  "signature": %s%s\n}\n' \
			"$(json_str "$VERSION")" "$(json_str "$CHANNEL")" "$(json_str "$REPO")" \
			"$(json_str "$ASSET")" "$(json_str "$BIN_DIR")" "$(json_str "$BIN_DIR/agi")" \
			"$(json_list $linked)" "$(json_str "$receipt")" "$(json_str "$SIGNATURE")" "$(handoff_field)"
	else
		log "done: run 'agi --version' to check"
	fi
}

main "$@"
