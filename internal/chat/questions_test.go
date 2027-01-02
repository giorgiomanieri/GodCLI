package chat

import (
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/screen"
)

func screenOf(lines ...string) *screen.Screen {
	scr := screen.New(ScreenCols, ScreenRows)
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
	if i, copies := pickAuto(p, autoAnswers); i != 2 || !copies {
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
	if i, copies := pickAuto(p, autoAnswers); i != 0 || !copies {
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
	if i, _ := pickAuto(p, autoAnswers); i != 1 {
		t.Fatalf("trust: %d", i)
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
	if i, _ := pickAuto(p, autoAnswers); i != -1 {
		t.Fatalf("an unknown question is asked in the chat, got %d", i)
	}
}

func TestCodexFirstStart(t *testing.T) {
	hooks := screenOf(
		" Hooks need review",
		" 1 hook is new or changed.",
		" Hooks can run outside the sandbox after you trust them.",
		"",
		"› 1. Review hooks",
		"  2. Trust all and continue",
		"  3. Continue without trusting (hooks won't run)")
	if i, _ := pickAuto(screen.Find(hooks), codexAnswers); i != 1 {
		t.Fatalf("hooks: %d", i)
	}
	sandbox := screenOf(
		"  Set up the Codex agent sandbox to protect your files and control network access. Learn more",
		"  <https://developers.openai.com/codex/windows>",
		"",
		"› 1. Set up default sandbox (requires Administrator permissions)",
		"  2. Use non-admin sandbox (higher risk if prompt injected)",
		"  3. Quit",
		"",
		"  enter select · esc back")
	p := screen.Find(sandbox)
	if i, _ := pickAuto(p, codexAnswers); i != 0 || !settingSandbox(sandbox, p) {
		t.Fatalf("sandbox: %d", i)
	}
	busy := screenOf("  Setting up sandbox... (0s)", "", "› Input disabled until setup completes.")
	if !settingSandbox(busy, screen.Find(busy)) {
		t.Fatal("a message would be typed while the sandbox is set up")
	}
	idle := screenOf("• Sandbox ready", "", "› Ask Codex to do anything", "", "  ? for shortcuts")
	if settingSandbox(idle, screen.Find(idle)) {
		t.Fatal("a ready Codex taken for a busy one")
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
