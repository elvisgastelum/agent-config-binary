# TypeScript hand-off detection

`internal/handoff/detect` finds what an older agent-config leaves on a machine, and `internal/startup` acts on it before every command except `agi hook` and `agi statusline` (plan decisions hand-off and legacy; findings 23, 33 and 34). Every check only reads.

## Layout older than 0.26

Any of these stops the command with exit 1 before anything touches the disk:

- the pre-rename folders `$XDG_CONFIG_HOME/model-ladder` or `$XDG_STATE_HOME/model-ladder` (default `~/.config/model-ladder`, `~/.local/state/model-ladder`);
- a non-empty `MODEL_LADDER_*` variable, except `MODEL_LADDER_DELEGATED`, which only marks a delegated run;
- the pre-rename install home `~/.local/share/model-ladder`.

A saved `kick-off` catalog entry is not an older layout: config loading renames it to `brief`. The message names what was found, asks to unset any `MODEL_LADDER_*` variable, and, when pre-rename folders or the install home exist, to move them aside if the TypeScript install is already 0.26 (TypeScript 0.26 can leave them behind when the new folder already existed). Otherwise it prints the documented path: update the TypeScript install with

    curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/v0.26.0/install.sh | AGENT_CONFIG_REF=v0.26.0 bash

then run the Go installer (`hookcmd.InstallCommand`).

## TypeScript install not taken over

Any of these prints one stderr line, `agent-config: notice: a TypeScript agent-config install is not taken over yet (...); run `agi finish-upgrade` to finish the upgrade`:

- manifest records whose `version` is below `0.30.0-0` (`version.IsTSEra`); records written by Go releases and pre-releases (`0.30.0-alpha.N` and later) are not;
- json-hook or `statusLine` records whose command runs `node` or a `.mjs` file;
- the TypeScript checkout, found through a TypeScript wrapper (`agent-config`, `model-ladder` or the `agi` symlink) in any `PATH` directory, from its exported `AGENT_CONFIG_HOME` and `AGENT_CONFIG_BIN_DIR`, else `~/.local/share/agent-config` holding `dist/cli.mjs`. This works whatever channel installed agi (install.sh, Homebrew, AUR, Scoop), and also when TypeScript wrappers shadow a package-manager `agi` on `PATH`. Go's own shim under `~/.local/share/agent-config/bin` is not a checkout: it has no `dist/cli.mjs`.
- the TypeScript wrappers themselves.

`agi doctor` adds a `warn typescript install` line and exits 1 while any of them remains; on a clean install its output is unchanged.

## Removing the TypeScript checkout and wrappers

`internal/handoff/tscheckout` removes what `detect.FindTSInstall` found. It is the last step of `agi finish-upgrade` (RIG-71 calls it), after records and hooks are taken over.

- `NewPlan` only reads. It lists the wrappers (the `agi` symlink first, then regular files) and the checkout. A wrapper is included only when `detect.WrapperHome` accepts it, following the `agi` link; anything else on those paths, such as a package-manager `agi`, is never touched. A wrapper that runs another provable checkout is left (`Plan.Left`): detect still finds it, so doctor keeps failing and the next run removes it with its checkout.
- The checkout must be provably TypeScript: an absolute real directory (not a symlink), not a filesystem root, not the home directory or an ancestor of it, of the state directory or of the config directory; a regular `dist/cli.mjs`; a regular `package.json` of at most 64 KiB whose `name` is `agent-config` or `model-ladder`; and a `.git`. Otherwise `*RefusedError` is returned and nothing is removed, wrappers included, so finish-upgrade can report it.
- Go-owned paths are kept: the shim directory (`<data dir>/bin`) and the running binary. The default checkout is the data dir, so then the plan removes each entry of the checkout except the kept path, and the checkout directory stays. Paths are compared after resolving symlinks, and a final `os.SameFile` check refuses any plan whose removed directory is or holds a kept path, so a symlinked or case-folded spelling cannot hide the shim. A checkout that is or sits inside a kept path is refused; so is one that holds the home, state or config directory under any spelling.
- Symlinks are never followed: wrappers go with `os.Remove`, trees with `os.RemoveAll`, and a link inside the checkout is removed as a link.
- `Plan.Lines` is the dry-run listing (`remove <path>`, `keep <path>`, `leave <path>`); it changes nothing.
- `Execute` proves the checkout again before removing anything; if it changed since the plan, nothing is removed, wrappers included, and the result holds one failure with no command. It re-checks each wrapper right before removing it. An item that is gone or no longer a TypeScript target is skipped. A failure does not stop the rest; it records `rm -f -- '<path>'` (wrappers) or `rm -rf -- '<path>'`, prefixed with `sudo` on a permission error, for the user to run.
