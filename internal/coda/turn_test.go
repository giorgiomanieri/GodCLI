package coda

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTurnPlanLivesOneTurn(t *testing.T) {
	project := t.TempDir()
	if r := CodexRules(project, "", "Designer"); !strings.Contains(r, "CODEX_THREAD_ID") || !strings.Contains(r, "<CODEX_THREAD_ID>.json") || !strings.Contains(r, "titolo") {
		t.Fatalf("codex rules: %s", r)
	}
	rules := TurnRules(project, "s1")
	path := filepath.Join(TurnDir(project), "s1.json")
	if !strings.Contains(rules, path) {
		t.Fatalf("rules do not name the file: %s", rules)
	}
	if TurnPlan(project, "s1") != nil {
		t.Fatal("a plan before one was written")
	}
	os.WriteFile(path, []byte(`{"passi":[{"testo":"Leggere","stato":"fatto"},{"testo":"Scrivere","stato":"inCorso"},{"testo":"Provare"},{"testo":""}]}`), 0o600)
	got := TurnPlan(project, "s1")
	if len(got) != 3 || got[1].State != StepRunning || got[2].State != StepTodo {
		t.Fatalf("%+v", got)
	}
	left := EndTurn(project, "s1")
	if len(left) != 2 || left[0].Text != "Scrivere" {
		t.Fatalf("left %+v", left)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the plan outlived its turn")
	}
	if l := EndTurn(project, "s1"); len(l) != 0 {
		t.Fatalf("second end: %+v", l)
	}
	if TurnRules(project, "../x") != "" || TurnPlan(project, "../x") != nil {
		t.Fatal("a bad id was accepted")
	}
}
