package planningguard

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/shellsplit"
)

// The Windows rules (RIG-63, docs/windows.md "Skills calling sqlite3 or python3" and "The shell
// splitter and PowerShell / cmd syntax"). None of them applies on Linux or macOS, where the
// guard keeps the TypeScript behaviour.
//
//   - The PowerShell tool's input is not read: every call is denied while planning is active.
//   - A Bash command that runs powershell, pwsh, cmd, wsl, a WSL distribution, a launcher
//     (winpty, start, conhost, wt, runas) or an 8.3 short name (POWERS~1.EXE), or that holds a
//     -Command, /c, //c, /k, /r or -EncodedCommand word, is opaque and denied.
//   - Command names match case-insensitively, with any directory and one ".exe" removed, so
//     sqlite3.exe and PYTHON3.EXE are the store commands; `py` (the Python launcher, as in
//     `py -3 -m sqlite3`) gets the python check. Builtins stay case-sensitive: after CD,
//     cd.exe or /usr/bin/cd the folder is unknown.
//   - Paths follow the Windows file system: drive-letter, backslash and Git Bash `/c/...`
//     paths under the repository's .plans are inside; any other rooted path (Git Bash's /tmp,
//     /usr...), a drive-relative path (C:x), a device path (\\?\, \\.\), a reserved device
//     name (CON, NUL.txt, COM1), a name Windows would rewrite (a trailing dot or space, a ':' or
//     wildcard) and a path through a junction or other reparse point under .plans are outside.

// goos is runtime.GOOS; tests set it to run the command and tool rules on any OS.
var goos = runtime.GOOS

// onWindows reports whether the command and tool rules for Windows apply.
func onWindows() bool { return goos == "windows" }

// windowsFS reports whether paths are Windows paths. It follows the real file system, not goos,
// since the path checks resolve against it.
const windowsFS = filepath.Separator == '\\'

// PowerShellTool is Claude Code's PowerShell tool name.
const PowerShellTool = "PowerShell"

// PowerShellToolDetail is the detail the shell rule denies a PowerShell tool call with on
// Windows.
const PowerShellToolDetail = "PowerShell tool commands cannot be checked. On Windows, install Git for Windows so commands run in Git Bash through the Bash tool."

// OpaqueShellDetail is the detail the shell rule denies a command that runs another shell with
// on Windows.
const OpaqueShellDetail = "commands that run PowerShell, cmd or wsl (powershell, pwsh, cmd, wsl, -Command, /c) cannot be checked. Run the command itself in Git Bash."

// opaqueShells are the shells whose syntax the guard does not read, and the Windows launchers
// that start a command the guard cannot see (winpty, start, conhost, wt, runas) or a WSL
// distribution.
var opaqueShells = set("powershell", "pwsh", "cmd", "wsl", "winpty", "start", "conhost", "wt", "runas", "wslg")

// wslLauncher is a WSL distribution launcher (ubuntu2204, opensuse-leap-15.6, sles-15...).
var wslLauncher = regexp.MustCompile(`^(?:ubuntu|debian|kali|alpine|fedora|archlinux|oraclelinux|opensuse|sles|pengwin)[0-9a-z._-]*$`)

// shortName is an 8.3 short file name (POWERS~1): the long name it stands for is unknown.
var shortName = regexp.MustCompile(`~[0-9]`)

// opaquePayloads are words that hand a command to another shell on Windows, beyond the
// -command and /c that shellsplit.Opaque matches: Git Bash's //c spelling, cmd's /k and /r,
// and PowerShell's encoded commands.
var opaquePayloads = set("//c", "/k", "//k", "/r", "//r", "-encodedcommand", "-enc", "-ec")

// opaqueName reports whether a folded command name runs something the guard cannot read.
func opaqueName(name string) bool {
	return opaqueShells[name] || wslLauncher.MatchString(name) || shortName.MatchString(name)
}

// opaqueWindows reports whether a command is opaque on Windows: shellsplit.Opaque, an opaque
// command name, or an opaque payload word.
func opaqueWindows(c shellsplit.Command) bool {
	if shellsplit.Opaque(c) || opaqueName(shellsplit.CommandBase(shellsplit.CommandName(c))) {
		return true
	}
	for i, w := range c {
		if i > 0 && opaquePayloads[strings.ToLower(w.Text)] {
			return true
		}
	}
	return false
}

// foldedName reports whether name, the command of texts (its arguments are args), matched only
// once folded: on Windows CD, cd.exe or /usr/bin/cd are not the cd builtin.
func foldedName(texts, args []string, name string) bool {
	if !onWindows() {
		return false
	}
	at := len(texts) - len(args) - 1
	return at < 0 || texts[at] != name
}

// reservedDevice is a Windows device name, which Win32 opens as a device in any folder and
// with any extension (CON, NUL.txt, COM1, LPT¹).
var reservedDevice = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|conin\$|conout\$|(?:com|lpt)[0-9\x{00b9}\x{00b2}\x{00b3}])(?:\..*)?$`)

// reparseFree reports whether no existing entry from plans down rel is a symlink, junction or
// other reparse point. EvalSymlinks does not follow junctions (mount points) on Windows, so a
// junction under .plans could lead outside it. On other file systems it is true.
func reparseFree(plans, rel string) bool {
	if !windowsFS {
		return true
	}
	current := plans
	parts := append([]string{""}, strings.Split(rel, string(filepath.Separator))...)
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return true // the rest does not exist yet
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return false
		}
	}
	return true
}

// commandName is the name a command word is matched by: its POSIX basename, and on Windows
// lowercased with any "\" directory and one ".exe" removed.
func commandName(text string) string {
	if onWindows() {
		return shellsplit.CommandBase(text)
	}
	return nodeBasename(text)
}

// windowsWriter is the Windows-only writer for a command name, or nil.
func windowsWriter(name string) writer {
	if !onWindows() {
		return nil
	}
	if opaqueName(name) {
		return func(*Guard, []string, where, int) string { return OpaqueShellDetail }
	}
	if name == "py" {
		return shellWriteCommands["python"]
	}
	return nil
}

// msysDrive is a Git Bash drive path: /c or /c/rest.
var msysDrive = regexp.MustCompile(`^/([A-Za-z])(?:/(.*))?$`)

// windowsPath is path as the Windows file system reads it, false when the guard cannot place it
// (then it is outside .plans/). On other file systems it is path itself.
func windowsPath(path string) (string, bool) {
	if !windowsFS {
		return path, true
	}
	slashed := strings.ReplaceAll(path, "/", `\`)
	if strings.HasPrefix(slashed, `\\?\`) || strings.HasPrefix(slashed, `\\.\`) || strings.HasPrefix(slashed, `\??\`) {
		return "", false
	}
	if m := msysDrive.FindStringSubmatch(path); m != nil {
		path = strings.ToUpper(m[1]) + `:\` + m[2]
		slashed = strings.ReplaceAll(path, "/", `\`)
	}
	volume := filepath.VolumeName(path)
	switch {
	case volume == "" && strings.HasPrefix(slashed, `\`):
		// Rooted in Git Bash's own tree (/tmp, /usr, /): not a path the guard can place.
		return "", false
	case volume != "" && !filepath.IsAbs(path):
		// Drive-relative (C:x): relative to that drive's own current folder.
		return "", false
	}
	for _, part := range strings.Split(slashed[len(volume):], `\`) {
		if part == "" || part == "." || part == ".." {
			continue
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, `:*?"<>|`) ||
			reservedDevice.MatchString(strings.TrimRight(part, " ")) {
			return "", false
		}
	}
	return path, true
}

// dirOf is the parent folder of path: Node's path.posix.dirname, or filepath.Dir on Windows.
func dirOf(path string) string {
	if windowsFS {
		return filepath.Dir(path)
	}
	return nodeDirname(path)
}

// baseOf is the last element of path: Node's path.posix.basename, or filepath.Base on Windows.
func baseOf(path string) string {
	if windowsFS {
		return filepath.Base(path)
	}
	return nodeBasename(path)
}
