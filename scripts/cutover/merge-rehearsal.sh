#!/usr/bin/env bash
# Rehearses the cutover merge of the TypeScript repo (elvisgastelum/agent-config, main) with
# this Go repo (main), so the real merge holds no surprises. Decision: cutover; findings 22, 34
# and 43; Kaneo RIG-74.
#
# It clones the TypeScript repo into a local bare repo and merges the Go tree into a clone of it
# (Go wins every conflict, every Node file is removed), pushes the merge and a cutover tag to
# that bare repo only, then checks the installs people have today:
#   - a TypeScript 0.26 install whose `self-update` must roll back and keep running (finding 22),
#   - the v0.26.0 install.sh one-liner still working after the merge (finding 34),
#   - the Go install.sh taking over that install (only with AGI_RELEASE_BASE_URL).
#
# It NEVER pushes to or tags a real remote: every push goes to the bare repo under the work dir
# and is refused unless the push URL is that path.
#
# Environment (all optional):
#   TS_REPO              read-only source, URL or path (default https://github.com/elvisgastelum/agent-config.git)
#   TS_BRANCH            branch to merge into (default main)
#   GO_REPO, GO_REF      Go repo and commit to merge (default: this repo, HEAD)
#   CUTOVER_TAG          tag created on the merge (default v0.30.0)
#   WORK_DIR             work directory (default mktemp -d; removed on exit only when created here)
#   KEEP_WORK=1          never remove the work directory and print its path
#   AGI_RELEASE_BASE_URL when set, the Go install.sh takeover stage runs
set -euo pipefail

TS_REPO="${TS_REPO:-https://github.com/elvisgastelum/agent-config.git}"
TS_BRANCH="${TS_BRANCH:-main}"
GO_REPO="${GO_REPO:-$(cd "$(dirname "$0")/../.." && pwd)}"
GO_REF="${GO_REF:-HEAD}"
CUTOVER_TAG="${CUTOVER_TAG:-v0.30.0}"
KEEP_WORK="${KEEP_WORK:-0}"

say() { printf '==> %s\n' "$*" >&2; }
ok() { printf 'ok: %s\n' "$*" >&2; }
die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

created=0
if [ -z "${WORK_DIR:-}" ]; then
  WORK_DIR="$(mktemp -d)"
  created=1
else
  mkdir -p "$WORK_DIR"
  WORK_DIR="$(cd "$WORK_DIR" && pwd)"
fi
WORK="$WORK_DIR"
cleanup() {
  if [ "$created" = 1 ] && [ "$KEEP_WORK" != 1 ]; then
    rm -rf "$WORK"
  fi
}
trap cleanup EXIT

# Commits and tags made here never sign and never use the caller's identity.
gc() { git -c user.name='cutover rehearsal' -c user.email='rehearsal@localhost' -c commit.gpgsign=false -c tag.gpgsign=false "$@"; }

# Directories of the tools the installers need, taken from the caller's PATH.
tool_path=""
for tool in node git curl sh; do
  if p="$(command -v "$tool" 2>/dev/null)" && [ -n "$p" ]; then
    tool_path="$tool_path:$(dirname "$p")"
  fi
done
HOME_EXTRA=()

# in_home <home> <cmd...>: run with a clean environment and a private HOME.
in_home() {
  local h="$1"
  shift
  env -i HOME="$h" PATH="$h/.local/bin$tool_path:/usr/bin:/bin" LANG=C NO_COLOR=1 TERM=dumb \
    ${HOME_EXTRA[@]+"${HOME_EXTRA[@]}"} "$@"
}

# Paths where Go-side fixtures live: golden generators and test data that exercise the TS CLI.
is_fixture_path() {
  case "$1" in
    tools/golden/* | testdata/* | */testdata/*) return 0 ;;
  esac
  return 1
}

# Go fixtures kept on purpose: a fixture path that is also a Node-like file listed in
# $GO_FIXTURES (the Node-like fixture paths of binary/main). A TS-side file is never kept.
GO_FIXTURES="$WORK/go-fixtures.list"
is_kept() {
  is_fixture_path "$1" && [ -f "$GO_FIXTURES" ] && grep -Fxq -- "$1" "$GO_FIXTURES"
}

is_node() {
  local p="$1" base="${1##*/}"
  case "$base" in
    package.json | package-lock.json | npm-shrinkwrap.json | yarn.lock | .npmrc | .nvmrc | .node-version) return 0 ;;
    pnpm-*.json | pnpm-*.yaml | tsconfig*.json | tsconfig*.yaml) return 0 ;;
    vite.config.* | vitest.config.*) return 0 ;;
    *.ts | *.mts | *.cts | *.tsx | *.mjs | *.cjs) return 0 ;;
  esac
  case "/$p/" in
    */dist/* | */node_modules/*) return 0 ;;
  esac
  return 1
}

# node_files: reads NUL-separated paths on stdin, prints the Node files NUL-separated. Kept Go
# fixtures are skipped; they are appended to $KEPT_FILE when it is set.
node_files() {
  local p
  while IFS= read -r -d '' p; do
    if is_node "$p"; then
      if is_kept "$p"; then
        if [ -n "${KEPT_FILE:-}" ]; then
          printf '%s\n' "$p" >>"$KEPT_FILE"
        fi
      else
        printf '%s\0' "$p"
      fi
    fi
  done
}

# nul_to_lines: prints NUL-separated paths one per line, for messages and emptiness checks.
nul_to_lines() { tr '\0' '\n'; }

# tag_refs <repo>: sorted tag refs of a repo.
tag_refs() { git -C "$1" ls-remote --tags . | awk '{print $2}' | LC_ALL=C sort; }

# safe_push <repo> <args...>: pushes only when origin's push URL is the local bare repo.
safe_push() {
  local repo="$1" url
  shift
  url="$(git -C "$repo" remote get-url --push origin)"
  [ "$url" = "$WORK/remote.git" ] ||
    die "refusing to push: expected the push URL of origin to be $WORK/remote.git, found $url"
  for a in "$@"; do
    case "$a" in
      --tags | --mirror | --all) die "refusing to push: expected no $a, found $a" ;;
    esac
  done
  git -C "$repo" push --quiet origin "$@"
}

only_026_tags() {
  local what="$1" refs bad
  refs="$(tag_refs "$2")"
  bad="$(printf '%s\n' "$refs" | grep -Ev '^refs/tags/v0\.26\.[0-9]+(\^\{\})?$' | sed '/^$/d' || true)"
  [ -z "$bad" ] || die "expected only v0.26.x tags in $what, found: $(printf '%s' "$bad" | tr '\n' ' ')"
}

# ---------------------------------------------------------------------------------------------
say "1. Remote: bare clone of $TS_REPO that cannot reach GitHub"
git clone --quiet --bare "$TS_REPO" "$WORK/remote.git"
git -C "$WORK/remote.git" remote remove origin
only_026_tags "the cloned remote" "$WORK/remote.git"
tags_before="$(tag_refs "$WORK/remote.git")"
ts_sha="$(git -C "$WORK/remote.git" rev-parse "$TS_BRANCH")"
ok "remote.git has only v0.26.x tags; $TS_BRANCH is $ts_sha"

# ---------------------------------------------------------------------------------------------
say "2. TypeScript install that will self-update"
HOME1="$WORK/home-selfupdate"
mkdir -p "$HOME1"
git -C "$WORK/remote.git" show "$TS_BRANCH:install.sh" >"$WORK/ts-main-install.sh"
in_home "$HOME1" env AGENT_CONFIG_REPO="file://$WORK/remote.git" AGENT_CONFIG_REF="$TS_BRANCH" \
  AGENT_CONFIG_NO_RUN=1 bash "$WORK/ts-main-install.sh" >&2
ver1="$(in_home "$HOME1" "$HOME1/.local/bin/agent-config" --version)"
case "$ver1" in
  *0.26.*) ;;
  *) die "expected agent-config --version to print 0.26.x after the TS install, found: $ver1" ;;
esac
head1="$(git -C "$HOME1/.local/share/agent-config" rev-parse HEAD)"
ok "TS install runs ($ver1) at $head1"

# ---------------------------------------------------------------------------------------------
say "3. Merge the Go tree into TypeScript $TS_BRANCH"
git clone --quiet "$WORK/remote.git" "$WORK/merged"
cd "$WORK/merged"
git fetch --quiet --no-tags "$GO_REPO" "+$GO_REF:refs/remotes/binary/main"
only_026_tags "the merged clone" "$WORK/merged"
go_sha="$(git rev-parse refs/remotes/binary/main)"
# The Node-like fixture paths of the Go tree: the only Node-like files allowed to stay.
git ls-tree -r -z --name-only binary/main | while IFS= read -r -d '' p; do
  if is_fixture_path "$p" && is_node "$p"; then
    printf '%s\n' "$p"
  fi
done | LC_ALL=C sort -u >"$GO_FIXTURES"
git checkout -q "$TS_BRANCH"
# Go wins every conflict. A conflict -X theirs cannot settle (modify/delete) is checked below.
gc merge --allow-unrelated-histories --no-commit --no-ff -X theirs binary/main >/dev/null ||
  say "merge reported conflicts; checking that removing the Node files settles them"

: >"$WORK/kept.list"
git ls-files -z | KEPT_FILE="$WORK/kept.list" node_files >"$WORK/node-files.z"
carried=""
while IFS= read -r -d '' p; do
  if git cat-file -e "binary/main:$p" 2>/dev/null; then
    carried="$carried$p"$'\n'
  fi
done <"$WORK/node-files.z"
[ -z "$carried" ] ||
  die "expected no Node file in the Go tree outside tools/golden and testdata, found: $(printf '%s' "$carried" | tr '\n' ' ')"
xargs -0 -r git rm -q -f -- <"$WORK/node-files.z"

left="$(git ls-files -z | node_files | nul_to_lines)"
[ -z "$left" ] || die "expected no tracked Node file after the merge, found: $(printf '%s' "$left" | tr '\n' ' ')"
left="$(git ls-files -z --others | node_files | nul_to_lines)"
[ -z "$left" ] || die "expected no untracked or ignored Node file after the merge, found: $(printf '%s' "$left" | tr '\n' ' ')"
[ -z "$(git ls-files -u)" ] || die "expected no unmerged paths after the merge, found: $(git ls-files -u | awk '{print $4}' | sort -u | tr '\n' ' ')"
# Every kept file must be the Go blob, and the kept list must be exactly the Go fixture list.
while IFS= read -r p; do
  [ "$(git rev-parse "binary/main:$p")" = "$(git rev-parse ":$p")" ] ||
    die "expected kept fixture $p to be the binary/main blob, found a different one"
done <"$WORK/kept.list"
LC_ALL=C sort -u "$WORK/kept.list" >"$WORK/kept.sorted"
cmp -s "$WORK/kept.sorted" "$GO_FIXTURES" ||
  die "expected the kept fixtures to equal the binary/main fixtures; kept: $(tr '\n' ' ' <"$WORK/kept.sorted"); binary/main: $(tr '\n' ' ' <"$GO_FIXTURES")"
kept_count="$(wc -l <"$WORK/kept.sorted" | tr -d ' ')"
printf 'note: kept Go fixture Node-like files: %s\n' "$kept_count" >&2

gc commit -q -m "Merge agent-config-binary into agent-config"
parents="$(git rev-list --parents -n 1 HEAD | cut -d' ' -f2- | tr ' ' '\n')"
[ "$(printf '%s\n' "$parents" | wc -l | tr -d ' ')" = 2 ] ||
  die "expected the merge commit to have 2 parents, found: $(printf '%s' "$parents" | tr '\n' ' ')"
[ "$(printf '%s\n' "$parents" | sed -n 1p)" = "$ts_sha" ] ||
  die "expected first parent $ts_sha, found $(printf '%s\n' "$parents" | sed -n 1p)"
[ "$(printf '%s\n' "$parents" | sed -n 2p)" = "$go_sha" ] ||
  die "expected second parent $go_sha, found $(printf '%s\n' "$parents" | sed -n 2p)"
ok "merge commit has parents $ts_sha and $go_sha, and no Node files"

# ---------------------------------------------------------------------------------------------
say "4. Push like the cutover (no --tags) to the local bare repo"
safe_push "$WORK/merged" "$TS_BRANCH"
only_026_tags "origin after the branch push" "$WORK/remote.git"
origin_tags="$(git ls-remote --tags "$WORK/remote.git")"
[ "$(printf '%s\n' "$origin_tags" | grep -Ec 'v0\.30\.0-(alpha|beta)' || true)" = 0 ] ||
  die "expected no v0.30.0-alpha or -beta tag on origin, found some"
gc tag -a "$CUTOVER_TAG" -m "$CUTOVER_TAG" HEAD
safe_push "$WORK/merged" "refs/tags/$CUTOVER_TAG"
expected_tags="$(printf '%s\nrefs/tags/%s\nrefs/tags/%s^{}\n' "$tags_before" "$CUTOVER_TAG" "$CUTOVER_TAG" | sed '/^$/d' | LC_ALL=C sort -u)"
actual_tags="$(tag_refs "$WORK/remote.git")"
[ "$actual_tags" = "$expected_tags" ] ||
  die "expected tags: $(printf '%s' "$expected_tags" | tr '\n' ' '); found: $(printf '%s' "$actual_tags" | tr '\n' ' ')"
tag_commit="$(git -C "$WORK/remote.git" rev-parse "$CUTOVER_TAG^{commit}")"
remote_main="$(git -C "$WORK/remote.git" rev-parse "refs/heads/$TS_BRANCH")"
[ "$tag_commit" = "$remote_main" ] ||
  die "expected $CUTOVER_TAG to point at remote $TS_BRANCH $remote_main, found $tag_commit"

git clone --quiet --branch "$CUTOVER_TAG" "file://$WORK/remote.git" "$WORK/check"
: >"$WORK/kept-check.list"
left="$(git -C "$WORK/check" ls-tree -r -z --name-only HEAD | KEPT_FILE="$WORK/kept-check.list" node_files | nul_to_lines)"
[ -z "$left" ] || die "expected no Node file at $CUTOVER_TAG, found: $(printf '%s' "$left" | tr '\n' ' ')"
LC_ALL=C sort -u "$WORK/kept-check.list" >"$WORK/kept-check.sorted"
cmp -s "$WORK/kept-check.sorted" "$GO_FIXTURES" ||
  die "expected the fixtures at $CUTOVER_TAG to equal the binary/main fixtures; kept: $(tr '\n' ' ' <"$WORK/kept-check.sorted"); binary/main: $(tr '\n' ' ' <"$GO_FIXTURES")"
while IFS= read -r p; do
  [ -n "$p" ] || continue
  [ "$(git -C "$WORK/check" rev-parse "HEAD:$p")" = "$(git rev-parse "binary/main:$p")" ] ||
    die "expected $p at $CUTOVER_TAG to equal binary/main's copy, found a different blob"
done <"$WORK/kept-check.sorted"
[ -f "$WORK/check/go.mod" ] || die "expected go.mod at $CUTOVER_TAG, found none"
[ -f "$WORK/check/install.sh" ] || die "expected install.sh at $CUTOVER_TAG, found none"
git show binary/main:install.sh | cmp -s - "$WORK/check/install.sh" ||
  die "expected install.sh at $CUTOVER_TAG to equal binary/main's install.sh, found a different file"
for f in package.json dist node_modules; do
  [ ! -e "$WORK/check/$f" ] || die "expected no $f at the top of the $CUTOVER_TAG checkout, found one"
done
ok "$CUTOVER_TAG points at $TS_BRANCH ($tag_commit); a fresh clone has the Go tree and no Node files"

# ---------------------------------------------------------------------------------------------
say "5. Self-update of the TS 0.26 install rolls back (finding 22)"
rc=0
out="$(in_home "$HOME1" "$HOME1/.local/bin/agent-config" self-update --yes 2>&1)" || rc=$?
printf '%s\n' "$out" >&2
[ "$rc" -ne 0 ] || die "expected self-update to exit non-zero, found exit 0"
case "$out" in
  *"the previous version is still installed and working"*) ;;
  *) die "expected self-update output to contain 'the previous version is still installed and working', found the output above" ;;
esac
head1_after="$(git -C "$HOME1/.local/share/agent-config" rev-parse HEAD)"
[ "$head1_after" = "$head1" ] || die "expected the install checkout to stay at $head1, found $head1_after"
ver1_after="$(in_home "$HOME1" "$HOME1/.local/bin/agent-config" --version)" ||
  die "expected agent-config --version to run after the rollback, found a failure"
case "$ver1_after" in
  *0.26.*) ;;
  *) die "expected agent-config --version to print 0.26.x after the rollback, found: $ver1_after" ;;
esac
ok "TS 0.26 self-update rolled back and still runs"

# ---------------------------------------------------------------------------------------------
say "6. The v0.26.0 install one-liner still works (finding 34)"
HOME2="$WORK/home-v0260"
mkdir -p "$HOME2"
git -C "$WORK/merged" show v0.26.0:install.sh >"$WORK/ts-v0.26.0-install.sh"
in_home "$HOME2" env AGENT_CONFIG_REPO="file://$WORK/remote.git" AGENT_CONFIG_REF=v0.26.0 \
  AGENT_CONFIG_NO_RUN=1 bash "$WORK/ts-v0.26.0-install.sh" >&2
ver2="$(in_home "$HOME2" "$HOME2/.local/bin/agent-config" --version)"
{ [ "$(printf '%s\n' "$ver2" | wc -l | tr -d ' ')" = 1 ] && case "$ver2" in *0.26.0*) true ;; *) false ;; esac; } ||
  die "expected agent-config --version to print one line containing 0.26.0, found: $ver2"
[ -f "$HOME2/.local/share/agent-config/dist/cli.mjs" ] ||
  die "expected $HOME2/.local/share/agent-config/dist/cli.mjs to exist, found none"
ok "v0.26.0 install works ($ver2)"

# ---------------------------------------------------------------------------------------------
if [ -n "${AGI_RELEASE_BASE_URL:-}" ]; then
  say "6b. The Go install.sh takes over the v0.26.0 install"
  git -C "$WORK/merged" show "$CUTOVER_TAG:install.sh" >"$WORK/go-install.sh"
  HOME_EXTRA=("AGI_RELEASE_BASE_URL=$AGI_RELEASE_BASE_URL")
  rc=0
  # shellcheck disable=SC2016 # $1 expands in the inner shell on purpose
  in_home "$HOME2" sh -c 'curl -fsSL "file://$1" | sh -s -- --pre' _ "$WORK/go-install.sh" >&2 || rc=$?
  HOME_EXTRA=()
  [ "$rc" -eq 0 ] || die "expected the Go install.sh to exit 0, found exit $rc"
  bin="$HOME2/.local/bin"
  { [ -f "$bin/agi" ] && [ ! -L "$bin/agi" ]; } || die "expected $bin/agi to be a regular file, found something else"
  for name in agent-config model-ladder; do
    [ -L "$bin/$name" ] && [ "$(readlink "$bin/$name")" = agi ] ||
      die "expected $bin/$name to be a symlink to agi, found: $(readlink "$bin/$name" 2>/dev/null || echo 'not a symlink')"
  done
  [ ! -e "$HOME2/.local/share/agent-config/dist/cli.mjs" ] ||
    die "expected $HOME2/.local/share/agent-config/dist/cli.mjs to be gone, found it"
  agi_ver="$(in_home "$HOME2" "$bin/agi" --version)" || die "expected agi --version to exit 0, found a failure"
  ok "Go takeover done; agi --version: $agi_ver"
else
  printf 'skip: AGI_RELEASE_BASE_URL is not set; the Go install.sh takeover needs a release server (see .github/workflows/cutover.yml)\n' >&2
fi

ok "cutover rehearsal passed"
if [ "$KEEP_WORK" = 1 ]; then
  printf 'work dir: %s\n' "$WORK" >&2
fi
