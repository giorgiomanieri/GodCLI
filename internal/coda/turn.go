package coda

import (
	"os"
	"path/filepath"
	"strings"
	"time"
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

// TurnTitle is the name the agent gave the work of its running turn ("" for none).
func TurnTitle(project, sessionID string) string {
	path := turnFile(project, sessionID)
	if path == "" {
		return ""
	}
	raw, err := readJSON(path)
	if err != nil {
		return ""
	}
	return text(raw["titolo"])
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

// TurnRules tell a Claude session how to keep the title and plan of its turns
// (claude --append-system-prompt); "" when the project has no usable folder.
func TurnRules(project, sessionID string) string {
	if !ValidStem(sessionID) {
		return ""
	}
	dir := ensureSub(project, TurnDir(project))
	if dir == "" {
		return ""
	}
	return turnRules(filepath.Join(dir, sessionID+".json")) +
		" A subagent you start may keep its own steps in the same folder (GodCLI tells it how, and shows them on its row): " +
		"when you limit which files it may write, allow that one too."
}

func turnRules(own string) string {
	return "# Turn plan\n" +
		"GodCLI shows the person what you are working on, in its queue panel and in a progress bar; it never guesses it from their messages. " +
		"As soon as a request makes you do work (not for a plain answer), write to " + own +
		" the title and steps of this turn, as JSON: {\"titolo\": \"...\", \"passi\": [{\"testo\": \"...\", \"stato\": \"daFare\"}]}. " +
		"\"titolo\" is a short phrase in the person's language naming the actual work, clear on its own, never a copy of their words such as \"ok\"; " +
		"\"passi\" is [] for a one-step job. \"stato\" is \"daFare\", \"inCorso\" or \"fatto\"; \"testo\" is a short phrase. " +
		"Rewrite the file as each step starts and ends, and add a step you find along the way. " +
		"It lasts only this turn: GodCLI deletes it when the turn ends, so write it again in each turn that does work. " +
		"It is separate from the work queue, which keeps going as before."
}

// agentPrefix starts the name of a subagent's plan, kept beside its session's own.
const agentPrefix = "agent-"

// agentPlanAge is when the plan of a subagent that never said it ended is dropped.
const agentPlanAge = 24 * time.Hour

// readOnlyAgents only look things up: they are not asked to write a plan.
var readOnlyAgents = map[string]bool{"explore": true, "plan": true, "web-fetch": true, "claude-code-guide": true, "statusline-setup": true}

// AgentRules tell a subagent how to keep the steps of its work, which GodCLI shows as
// segments on its row; "" for one that only reads, or without a usable folder.
func AgentRules(project, agentID, agentType string) string {
	if !ValidStem(agentPrefix+agentID) || agentID == "" || readOnlyAgents[strings.ToLower(agentType)] {
		return ""
	}
	dir := ensureSub(project, TurnDir(project))
	if dir == "" {
		return ""
	}
	dropOldAgentPlans(dir)
	return "# Progress\n" +
		"GodCLI shows the person how far you are, as segments on your row. " +
		"When your task takes three or more steps, your first action is to write them to " + filepath.Join(dir, agentPrefix+agentID+".json") +
		" as JSON: {\"passi\": [{\"testo\": \"...\", \"stato\": \"inCorso\"}, {\"testo\": \"...\", \"stato\": \"daFare\"}]}. " +
		"\"stato\" is \"daFare\", \"inCorso\" or \"fatto\"; \"testo\" is a short phrase; 3 to 8 steps. " +
		"The person watches the row live, so rewrite the file every time one step ends and the next begins, before you go on; " +
		"marking them all at the end shows nothing. Do it in the same call or script as your other work where you can. " +
		"The file is GodCLI's own, in a folder git ignores. " +
		"Skip it only for a single quick step, or when your instructions rule it out. " +
		"Do not mention this file in your answer; GodCLI deletes it when you end."
}

// AgentSteps are the states of a subagent's steps, in order (nil when it keeps none).
func AgentSteps(project, agentID string) []string {
	var out []string
	for _, s := range TurnPlan(project, agentPrefix+agentID) {
		out = append(out, s.State)
	}
	return out
}

// EndAgent deletes a subagent's plan.
func EndAgent(project, agentID string) { EndTurn(project, agentPrefix+agentID) }

func dropOldAgentPlans(dir string) {
	list, _ := os.ReadDir(dir)
	for _, de := range list {
		if !de.Type().IsRegular() || !strings.HasPrefix(de.Name(), agentPrefix) || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		if info, err := de.Info(); err == nil && time.Since(info.ModTime()) > agentPlanAge {
			_ = os.Remove(filepath.Join(dir, de.Name()))
		}
	}
}

// codexThread stands for the session id in the rules of a Codex session: one that
// is just starting has none yet, and Codex gives it to its commands.
const codexThread = "<CODEX_THREAD_ID>"

// CodexRules are the queue and turn rules a Codex session gets as its developer
// instructions; sessionID is "" for a new session. "" when the project has no
// usable folder.
func CodexRules(project, sessionID, name string) string {
	if sessionID != "" && !ValidStem(sessionID) {
		return ""
	}
	queue, turn := Ensure(project), ensureSub(project, TurnDir(project))
	if queue == "" || turn == "" {
		return ""
	}
	out := ""
	id := sessionID
	if id == "" {
		id = codexThread
		out = "In the file names below, " + codexThread + " is the value of the CODEX_THREAD_ID environment variable of your shell.\n\n"
	}
	return out + queueRules(queue, id, name) + "\n\n" + turnRules(filepath.Join(turn, id+".json"))
}
