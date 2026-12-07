package golden

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
)

// projectHooksScenarios are the project-scope Claude scenarios that install exec-form
// `agi hook` entries in PROJECT/.claude/settings.json. The replay sandbox has no agi on PATH,
// so agi's doctor adds a `project hooks` warning (testdata/differences/doctor.yaml). Each maps
// to its guard: until the guard is ported, agi installs no entry for it, so no warning.
var projectHooksScenarios = map[string]string{
	"brief-project-claude":    "brief-guard",
	"commit-project-claude":   "commit-guard",
	"planning-project-claude": "planning-guard",
}

// wantsProjectHooks reports whether agi's doctor warns about project hooks in scenario.
func wantsProjectHooks(scenario string) bool {
	guard, ok := projectHooksScenarios[scenario]
	return ok && guardImplemented(guard)
}

// guardImplemented is hookcmd.Implemented; TestCheckDoctorOutput replaces it.
var guardImplemented = hookcmd.Implemented

// projectHooksWarning is the start of hookcmd.ProjectHooksWarning's message for the replay project.
const projectHooksWarning = "<PROJECT>/.claude/settings.json runs agi hooks but agi is not on PATH"

type doctorCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type doctorJSON struct {
	Checks []doctorCheck `json:"checks"`
}

var goldenNodeLineRe = regexp.MustCompile(`^ok   node +<NODE_VERSION>\n$`)

// decodeDoctorJSON decodes text strictly and requires that re-encoding gives text back.
func decodeDoctorJSON(side, text string) ([]doctorCheck, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	var doc doctorJSON
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", side, err)
	}
	out, err := encodeDoctorJSON(doc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", side, err)
	}
	if out != text {
		return nil, fmt.Errorf("%s is not canonical doctor JSON (formatting or dropped fields)", side)
	}
	return doc.Checks, nil
}

// encodeDoctorJSON indents doc with two spaces and a trailing newline, without HTML escaping.
func encodeDoctorJSON(doc doctorJSON) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func indentChecks(checks []doctorCheck) string {
	out, err := encodeDoctorJSON(doctorJSON{Checks: checks})
	if err != nil {
		return err.Error()
	}
	return out
}

// checkDoctorOutput returns the problems with the doctor steps of rep: the only allowed
// differences are the golden node line and agi's project hooks warning in projectHooksScenarios.
func checkDoctorOutput(goldenDir string, rep *Report) []string {
	var problems []string
	scDir := filepath.Join(goldenDir, rep.Scenario)
	dirs, err := os.ReadDir(scDir)
	if err != nil {
		return []string{err.Error()}
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		cmd, err := os.ReadFile(filepath.Join(scDir, d.Name(), "cmd"))
		if err != nil {
			continue
		}
		fields := strings.Fields(string(cmd))
		var isJSON bool
		switch {
		case slices.Equal(fields, []string{"agent-config", "doctor"}):
		case slices.Equal(fields, []string{"agent-config", "doctor", "--json"}):
			isJSON = true
		default:
			continue
		}
		key := rep.Scenario + "/" + d.Name() + "/stdout"
		var diff *Difference
		for i := range rep.Differences {
			if rep.Differences[i].Key == key {
				diff = &rep.Differences[i]
			}
		}
		if diff == nil || diff.Kind != "differs" {
			problems = append(problems, key+": expected a differs entry for the golden node line")
			continue
		}
		var msg string
		if isJSON {
			msg = checkDoctorJSON(rep.Scenario, key, diff)
		} else {
			msg = checkDoctorText(rep.Scenario, key, diff)
		}
		if msg != "" {
			problems = append(problems, msg)
		}
	}
	return problems
}

func checkDoctorText(scenario, key string, diff *Difference) string {
	golden := strings.SplitAfter(diff.Golden, "\n")
	if !goldenNodeLineRe.MatchString(golden[0]) {
		return key + ": golden does not start with the node line"
	}
	golden = golden[1:]
	lines := strings.SplitAfter(diff.Produced, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	var produced []string
	hooks := 0
	for i, l := range lines {
		if strings.HasPrefix(l, "warn project hooks ") {
			hooks++
			if i != len(lines)-1 {
				return key + ": project hooks line is not the last line"
			}
			detail := strings.TrimLeft(strings.TrimPrefix(l, "warn project hooks"), " ")
			if !strings.HasPrefix(detail, projectHooksWarning) {
				return key + ": project hooks line does not start with the agi hooks warning"
			}
			continue
		}
		produced = append(produced, l)
	}
	if want := boolCount(wantsProjectHooks(scenario)); hooks != want {
		return fmt.Sprintf("%s: %d project hooks line(s), want %d", key, hooks, want)
	}
	g, p := strings.Join(golden, ""), strings.Join(produced, "")
	if g != p {
		return key + ": doctor output differs beyond the node line and project hooks:\n" + UnifiedDiff("golden/"+key, "go/"+key, g, p)
	}
	return ""
}

func checkDoctorJSON(scenario, key string, diff *Difference) string {
	golden, err := decodeDoctorJSON("golden", diff.Golden)
	if err != nil {
		return key + ": " + err.Error()
	}
	produced, err := decodeDoctorJSON("produced", diff.Produced)
	if err != nil {
		return key + ": " + err.Error()
	}
	if len(golden) == 0 || golden[0].Name != "node" {
		return key + ": golden's first check is not node"
	}
	golden = golden[1:]
	var kept []doctorCheck
	hooks := 0
	for i, c := range produced {
		if c.Name == "project hooks" {
			hooks++
			if i != len(produced)-1 {
				return key + ": project hooks check is not the last check"
			}
			if c.OK {
				return key + ": project hooks check is ok, want a warning"
			}
			if !strings.HasPrefix(c.Detail, projectHooksWarning) {
				return key + ": project hooks check does not start with the agi hooks warning"
			}
			continue
		}
		kept = append(kept, c)
	}
	if want := boolCount(wantsProjectHooks(scenario)); hooks != want {
		return fmt.Sprintf("%s: %d project hooks check(s), want %d", key, hooks, want)
	}
	if !slices.Equal(golden, kept) {
		return key + ": doctor JSON differs beyond the node check and project hooks:\n" +
			UnifiedDiff("golden/"+key, "go/"+key, indentChecks(golden), indentChecks(kept))
	}
	return ""
}

func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestCheckDoctorOutput(t *testing.T) {
	const (
		goldenText = "ok   node    <NODE_VERSION>\nok   git     found\n"
		hooksLine  = "warn project hooks " + projectHooksWarning + ", so guarded tool calls are blocked.\n"
	)
	jsonOf := func(checks ...doctorCheck) string { return indentChecks(checks) }
	node := doctorCheck{Name: "node", OK: true, Detail: "<NODE_VERSION>"}
	git := doctorCheck{Name: "git", OK: true, Detail: "found"}
	hooks := doctorCheck{Name: "project hooks", OK: false, Detail: projectHooksWarning + ", so guarded tool calls are blocked."}
	goldenJSON := jsonOf(node, git)
	// Check the warning as it reads once brief-guard is ported, whatever this build implements.
	saved := guardImplemented
	guardImplemented = func(string) bool { return true }
	t.Cleanup(func() { guardImplemented = saved })

	for _, scenario := range []string{"plain", "brief-project-claude"} {
		root := t.TempDir()
		for step, cmd := range map[string]string{"05-doctor": "agent-config doctor\n", "06-doctor-json": "agent-config doctor --json\n"} {
			dir := filepath.Join(root, scenario, step)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "cmd"), []byte(cmd), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		rep := func(text, json string) *Report {
			r := &Report{Scenario: scenario}
			if text != "-" {
				r.Differences = append(r.Differences, Difference{Key: scenario + "/05-doctor/stdout", Kind: "differs", Golden: goldenText, Produced: text})
			}
			if json != "-" {
				r.Differences = append(r.Differences, Difference{Key: scenario + "/06-doctor-json/stdout", Kind: "differs", Golden: goldenJSON, Produced: json})
			}
			return r
		}
		cleanText, cleanJSON := "ok   git     found\n", jsonOf(git)
		withHooks := scenario == "brief-project-claude"
		// problems expected when the produced side carries no hooks line, or carries one.
		noHooks, hooksPresent := 0, 0
		if withHooks {
			noHooks = 2
		} else {
			hooksPresent = 2
		}
		type doctorCase struct {
			name string
			rep  *Report
			want int
		}
		tests := []doctorCase{
			{"clean", rep(cleanText, cleanJSON), noHooks},
			{"changed line", rep("ok   git     other\n", cleanJSON), 1 + noHooks/2},
			{"missing difference", rep("-", "-"), 2},
			{"hooks present", rep(cleanText+hooksLine, jsonOf(git, hooks)), hooksPresent},
		}
		if withHooks {
			// hooks with a wrong detail, and hooks that are not the last line or check, must both fail.
			wrong := doctorCheck{Name: "project hooks", OK: false, Detail: "<PROJECT>/.claude/settings.json: invalid JSON"}
			tests = append(tests,
				doctorCase{"hooks wrong detail", rep(cleanText+"warn project hooks <PROJECT>/.claude/settings.json: invalid JSON\n", jsonOf(git, wrong)), 2},
				doctorCase{"hooks not last", rep(hooksLine+cleanText, jsonOf(hooks, git)), 2},
			)
		}
		for _, tt := range tests {
			t.Run(scenario+"/"+tt.name, func(t *testing.T) {
				got := checkDoctorOutput(root, tt.rep)
				if len(got) != tt.want {
					t.Errorf("got %d problem(s), want %d: %s", len(got), tt.want, strings.Join(got, "\n"))
				}
			})
		}
	}
}
