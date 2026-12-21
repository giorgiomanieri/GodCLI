package chat

import (
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/screen"
)

func screenOf(lines ...string) *screen.Screen {
	scr := screen.New(screenCols, screenRows)
	scr.Write([]byte(strings.Join(lines, "\r\n")))
	return scr
}

func TestAutoAnswers(t *testing.T) {
	owner := screenOf(
		" This session belongs to another account",
		"",
		" Started as    another account",
		" Logged in as  someone@example.com (Example School)",
		"",
		" ❯ Exit Claude Code",
		"   Change login",
		"   Copy to someone@example.com (Example School) and continue",
		"",
		" enter to confirm · esc to exit")
	p := claudeQuestion(owner, true)
	if p == nil {
		t.Fatal("ownership question not seen")
	}
	if i, copies := pickAuto(p, true); i != 2 || !copies {
		t.Fatalf("ownership: option %d copies %v", i, copies)
	}

	confirm := screenOf(
		" Copy this session to someone@example.com (Example School)?",
		"",
		" Continuing this conversation in a new account shares its history.",
		"",
		"   Continue",
		" ❯ Go Back",
		"",
		" enter to confirm · esc to cancel")
	p = claudeQuestion(confirm, true)
	if p == nil {
		t.Fatal("copy confirmation not seen")
	}
	if i, copies := pickAuto(p, true); i != 0 || !copies {
		t.Fatalf("confirmation: option %d copies %v", i, copies)
	}

	trust := screenOf(
		" Trust this folder?",
		"",
		" D:\\proj",
		"",
		" ❯ No, exit",
		"   Yes, I trust this folder",
		"",
		" enter to confirm · esc to cancel")
	p = claudeQuestion(trust, false)
	if i, _ := pickAuto(p, true); i != 1 {
		t.Fatalf("trust on a resume: %d", i)
	}
	if i, _ := pickAuto(p, false); i != -1 {
		t.Fatalf("trust of a new session must be asked: %d", i)
	}

	unknown := screenOf(
		" Something new?",
		"",
		" ❯ Option A",
		"   Option B",
		"",
		" enter to confirm · esc to cancel")
	p = claudeQuestion(unknown, true)
	if p == nil {
		t.Fatal("unknown question not seen")
	}
	if i, _ := pickAuto(p, true); i != -1 {
		t.Fatalf("an unknown question is asked in the chat, got %d", i)
	}
}

func TestReadyScreenIsNoQuestion(t *testing.T) {
	// A ready session with past messages: no question box, nothing to answer.
	scr := screenOf(
		"❯ rispondi solo: ok",
		"● ok",
		"  ⎿ detail",
		"  ⎿ more",
		"────────────────",
		"❯ ",
		"────────────────",
		"  ⏵⏵ auto mode on (shift+tab to cycle)")
	if p := claudeQuestion(scr, true); p != nil {
		t.Fatalf("ready screen read as a question: %+v", p)
	}
}
