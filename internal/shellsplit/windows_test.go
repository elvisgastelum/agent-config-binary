package shellsplit

import (
	"reflect"
	"testing"
)

// TestPowerShellAndCmdSyntax pins what the POSIX splitter does with PowerShell and cmd
// syntax; it is not taught either.
func TestPowerShellAndCmdSyntax(t *testing.T) {
	cases := []struct {
		name    string
		command string
		want    [][][]string
	}{
		{"backtick is an ordinary character", "Write-Host `a b", [][][]string{{{"Write-Host", "`a", "b"}}}},
		{"$env:X expands $env to empty", "echo $env:X", [][][]string{{{"echo", ":X"}}}},
		{"leading & call operator", "& notepad.exe", [][][]string{{{}}, {{"notepad.exe"}}}},
		{"^ does not escape &", "echo a^&b", [][][]string{{{"echo", "a^"}}, {{"b"}}}},
		{"%VAR% stays literal", "echo %VAR%", [][][]string{{{"echo", "%VAR%"}}}},
		{"cmd /c splits on &&", "cmd /c dir && dir", [][][]string{{{"cmd", "/c", "dir"}}, {{"dir"}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := texts(c.command); !reflect.DeepEqual(got, c.want) {
				t.Errorf("texts(%q) = %v, want %v", c.command, got, c.want)
			}
		})
	}
}

func TestCommandBase(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Windows\System32\cmd.exe`: "cmd",
		"/usr/bin/pwsh":               "pwsh",
		"POWERSHELL.EXE":              "powershell",
		"Cmd.Exe":                     "cmd",
		"ls":                          "ls",
		"tool.exe.exe":                "tool.exe",
		"":                            "",
	} {
		if got := CommandBase(in); got != want {
			t.Errorf("CommandBase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOpaque(t *testing.T) {
	for command, want := range map[string]bool{
		"pwsh -Command Get-Date":               true,
		"POWERSHELL.EXE -command x":            true,
		"cmd /c dir":                           true,
		"/usr/bin/pwsh":                        true,
		`'C:\Windows\System32\cmd.exe' /k dir`: true,
		"tool -COMMAND x":                      true,
		"tool /C x":                            true,
		"ls -la":                               false,
		"git commit -m x":                      false,
	} {
		pipelines := Parse(command, nil)
		if got := Opaque(pipelines[0][0]); got != want {
			t.Errorf("Opaque(%q) = %v, want %v", command, got, want)
		}
	}
}
