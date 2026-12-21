package chat

import (
	"strings"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/screen"
)

func TestAccountPrompt(t *testing.T) {
	text := strings.Join([]string{
		"> riprova",
		"  Usage limit reached again · set to continue automatically at 1:30am",
		"",
		" This session belongs to another account",
		"",
		" Started as    another account",
		" Logged in as  someone@example.com (Example School)",
		"",
		" ❯ Exit Claude Code",
		"   Change login",
		"   Copy to someone@example.com (Example School) and continue",
		"",
		" enter to confirm · esc to exit",
	}, "\r\n")
	scr := screen.New(screenCols, screenRows)
	scr.Write([]byte(text))
	p := accountPrompt(scr)
	if p == nil {
		t.Fatal("account question not found")
	}
	if len(p.Options) != 3 || p.Options[2].Label != "Copy to someone@example.com (Example School) and continue" || p.Selected != 0 {
		t.Fatalf("options: %+v", p)
	}

	// An ordinary answer with a quoted line is not the question.
	plain := screen.New(screenCols, screenRows)
	plain.Write([]byte("> riprova\r\n  ⎿ done\r\n  ⎿ more\r\n"))
	if accountPrompt(plain) != nil {
		t.Fatal("plain screen read as the account question")
	}
}
