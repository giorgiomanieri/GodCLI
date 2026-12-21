package coda

import (
	"os"
	"path/filepath"
)

// The plan of a turn: the steps an agent means to take for one request, kept in
// <project>/.godcli/turno/<session id>.json while the turn runs. GodCLI shows
// it as the bar above the composer and deletes it when the turn ends, so it
// never outlives its turn (unlike the work queue, which spans many).

// The step states an agent may write.
const (
	StepTodo    = "daFare"
	StepRunning = "inCorso"
	StepDone    = "fatto"
)

var stepStates = map[string]bool{StepTodo: true, StepRunning: true, StepDone: true}

// Step is one step of a turn's plan.
type Step struct {
	Text  string `json:"text"`
	State string `json:"state"`
}

// TurnDir is a project's folder of turn plans.
func TurnDir(project string) string { return filepath.Join(project, Folder, "turno") }

func turnFile(project, sessionID string) string {
	if !ValidStem(sessionID) {
		return ""
	}
	Adopt(project)
	dir, err := safeSub(project, TurnDir(project))
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, sessionID+".json")
}

// TurnPlan is the plan of a session's running turn (nil when it wrote none).
func TurnPlan(project, sessionID string) []Step {
	path := turnFile(project, sessionID)
	if path == "" {
		return nil
	}
	raw, err := readJSON(path)
	if err != nil {
		return nil
	}
	list, _ := raw["passi"].([]any)
	out := []Step{}
	for _, item := range list {
		row, _ := item.(map[string]any)
		t, st := text(row["testo"]), text(row["stato"])
		if t == "" {
			continue
		}
		if !stepStates[st] {
			st = StepTodo
		}
		out = append(out, Step{Text: t, State: st})
		if len(out) >= maxTasks {
			break
		}
	}
	return out
}

// EndTurn deletes a session's turn plan and returns the steps it left undone.
func EndTurn(project, sessionID string) []Step {
	path := turnFile(project, sessionID)
	if path == "" {
		return nil
	}
	left := []Step{}
	for _, s := range TurnPlan(project, sessionID) {
		if s.State != StepDone {
			left = append(left, s)
		}
	}
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		_ = os.Remove(path)
	}
	return left
}

// TurnRules tell a Claude session how to keep the plan of its turns
// (claude --append-system-prompt); "" when the project has no usable folder.
func TurnRules(project, sessionID string) string {
	if !ValidStem(sessionID) {
		return ""
	}
	dir := ensureSub(project, TurnDir(project))
	if dir == "" {
		return ""
	}
	own := filepath.Join(dir, sessionID+".json")
	return "# Turn plan\n" +
		"GodCLI shows the person a progress bar for the turn you are in. When a request needs several steps, write the steps of this turn to " + own +
		" as soon as you start, as JSON: {\"passi\": [{\"testo\": \"...\", \"stato\": \"daFare\"}]}. " +
		"\"stato\" is \"daFare\", \"inCorso\" or \"fatto\"; \"testo\" is a short phrase in the person's language. " +
		"Rewrite the file as each step starts and ends, and add a step you find along the way. " +
		"It lasts only this turn: GodCLI deletes it when the turn ends, so write it again in each turn that has steps. " +
		"For a plain answer or a one-step job, do not write it. It is separate from the work queue, which keeps going as before."
}
