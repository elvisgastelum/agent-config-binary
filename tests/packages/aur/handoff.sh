#!/usr/bin/env bash
# Runs as root in the Arch container of TestAURHandoff, with the rendered
# PKGBUILD at /pkg (read-only) and a clone of the TypeScript agent-config repo at
# /ts (read-only). It installs the package, then runs the package's
# `agi finish-upgrade --yes` over a real TypeScript install in two users' homes:
# a forced failure must leave the TypeScript CLI working, and the success must
# replace the TypeScript install with the Go one and be repeatable.
#
# Inputs: TS_REF (TypeScript ref), WANT_VERSION (version agi must report) and
# optionally AGI (absolute agi path to run; default: the path the pacman
# post-install message names, else /usr/bin/agi).
# Output: pacman -U output between PACMAN_OUT_BEGIN and PACMAN_OUT_END, then
# AUR_HANDOFF_OK, or `FAIL: <reason>` and exit 1.
set -euo pipefail

failed=
fail() {
  failed=1
  echo "FAIL: $*"
  exit 1
}
trap 'rc=$?; if [[ $rc -ne 0 && -z $failed ]]; then echo "FAIL: exit $rc at: $BASH_COMMAND"; fi' EXIT

: "${TS_REF:?TS_REF is not set}"
: "${WANT_VERSION:?WANT_VERSION is not set}"

# pacman's download sandbox cannot start where the amd64 image runs under qemu
# emulation (an arm64 host running this test locally); it changes nothing else.
sed -i '/^\[options\]/a DisableSandbox' /etc/pacman.conf
pacman -Sy --noconfirm --needed git nodejs

# makepkg refuses root, so it builds as a throwaway user; the package is a
# prebuilt binary with no dependencies, hence --nodeps.
useradd -m builder
install -o builder -g builder /pkg/PKGBUILD /home/builder/PKGBUILD
install -o builder -g builder /pkg/agent-config.install /home/builder/agent-config.install
su builder -c 'cd ~ && makepkg -f --nodeps --noconfirm'

pacman_out=$(mktemp)
echo PACMAN_OUT_BEGIN
pacman -U --noconfirm /home/builder/agent-config-bin-*.pkg.tar.* 2>&1 | tee "$pacman_out"
echo PACMAN_OUT_END

# The absolute agi path of a `<agi> finish-upgrade` command in the pacman output.
if [[ -z ${AGI:-} ]]; then
  re="(^|[[:space:]\"'\`(])(/[^[:space:]\"'\`]*/agi)[\"'\`]?[[:space:]]+finish-upgrade"
  while IFS= read -r line; do
    if [[ $line =~ $re ]]; then
      AGI=${BASH_REMATCH[2]}
      break
    fi
  done <"$pacman_out"
fi
AGI=${AGI:-/usr/bin/agi}
echo "AGI=$AGI"
[[ -x $AGI ]] || fail "$AGI is not an executable file"
agi_sum=$(sha256sum /usr/bin/agi)

# as_user NAME CMD...: runs CMD as NAME with that user's HOME and the TypeScript
# wrapper folder first on PATH.
as_user() {
  local u=$1
  shift
  runuser -u "$u" -- env "HOME=/home/$u" "USER=$u" "PATH=/home/$u/.local/bin:/usr/local/bin:/usr/bin:/bin" "$@"
}

# setup_user NAME: a user with a real TypeScript install and four items.
setup_user() {
  local u=$1 home=/home/$1
  useradd -m "$u"
  as_user "$u" git config --global --add safe.directory '*'
  mkdir -p "$home/.claude"
  printf '{\n  "theme": "dark"\n}\n' >"$home/.claude/settings.json"
  printf '# mine\n' >"$home/.claude/CLAUDE.md"
  chown -R "$u:$u" "$home/.claude"
  as_user "$u" env AGENT_CONFIG_REPO=/ts "AGENT_CONFIG_REF=$TS_REF" AGENT_CONFIG_NO_RUN=1 bash /ts/install.sh
  local item
  for item in model-ladder commit statusline planning; do
    as_user "$u" "$home/.local/bin/agent-config" install "$item" --yes --runtime claude
  done
  grep -q 'node ' "$home/.claude/settings.json" || fail "$u: settings have no node hook commands after the TypeScript install"
  grep -q '\.mjs' "$home/.claude/settings.json" || fail "$u: settings have no .mjs hooks after the TypeScript install"
  compgen -G "$home/.claude/hooks/agent-config/*.mjs" >/dev/null || fail "$u: no .mjs hooks after the TypeScript install"
}

# snapshot HOME: every file (sha256) and symlink (target) under HOME, sorted.
snapshot() {
  local p
  find "$1" \( -type f -o -type l \) -print0 | sort -z | while IFS= read -r -d '' p; do
    if [[ -L $p ]]; then
      printf 'L %s -> %s\n' "$p" "$(readlink "$p")"
    else
      printf 'F %s %s\n' "$p" "$(sha256sum <"$p" | cut -d' ' -f1)"
    fi
  done
}

# Forced failure: finish-upgrade swaps the hooks, then fails removing the .mjs
# files from a read-only folder, then rolls back.
setup_user fail
fhome=/home/fail
hooks=$fhome/.claude/hooks/agent-config
chmod 555 "$hooks"
settings_before=$(sha256sum "$fhome/.claude/settings.json")
mjs_before=$(ls "$hooks"/*.mjs)
rc=0
out=$(as_user fail "$AGI" finish-upgrade --yes 2>&1) || rc=$?
echo "fail user: finish-upgrade exit $rc"
echo "$out"
chmod 755 "$hooks"
[[ $rc -ne 0 ]] || fail "forced-failure finish-upgrade exit 0, want failure"
[[ $(sha256sum "$fhome/.claude/settings.json") == "$settings_before" ]] || fail "settings changed after the failed finish-upgrade"
[[ $(ls "$hooks"/*.mjs) == "$mjs_before" ]] || fail ".mjs hooks changed after the failed finish-upgrade"
[[ -e $fhome/.local/share/agent-config/dist/cli.mjs ]] || fail "TypeScript checkout is gone after the failed finish-upgrade"
for name in agent-config model-ladder agi; do
  [[ -e $fhome/.local/bin/$name || -L $fhome/.local/bin/$name ]] || fail "wrapper $name is gone after the failed finish-upgrade"
done
ts_version=$(as_user fail agent-config --version)
[[ $ts_version == *0.26* ]] || fail "agent-config --version = '$ts_version', want the TypeScript 0.26.x version"

# Success, then a second run that changes nothing.
setup_user ok
ohome=/home/ok
as_user ok "$AGI" finish-upgrade --yes
[[ ! -e $ohome/.local/share/agent-config/dist/cli.mjs ]] || fail "TypeScript dist/cli.mjs is still there"
[[ ! -e $ohome/.local/share/agent-config/.git ]] || fail "TypeScript checkout .git is still there"
for name in agent-config model-ladder agi; do
  [[ ! -e $ohome/.local/bin/$name && ! -L $ohome/.local/bin/$name ]] || fail "wrapper $name is still in ~/.local/bin"
done
if grep -qE 'node |\.mjs' "$ohome/.claude/settings.json"; then
  fail "settings still have node/.mjs hook commands"
fi
if compgen -G "$ohome/.claude/hooks/agent-config/*.mjs" >/dev/null; then
  fail ".mjs hooks are left behind"
fi
agi_version=$(as_user ok agi --version)
[[ $agi_version == *"$WANT_VERSION"* ]] || fail "agi --version = '$agi_version', want it to contain $WANT_VERSION"
as_user ok "$AGI" doctor || fail "agi doctor exit $?"

first=$(snapshot "$ohome")
as_user ok "$AGI" finish-upgrade --yes || fail "second finish-upgrade exit $?"
second=$(snapshot "$ohome")
if [[ $first != "$second" ]]; then
  diff <(echo "$first") <(echo "$second") || true
  fail "second finish-upgrade changed the home"
fi
[[ $(sha256sum /usr/bin/agi) == "$agi_sum" ]] || fail "/usr/bin/agi changed during finish-upgrade"

echo AUR_HANDOFF_OK
