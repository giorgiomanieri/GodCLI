package agents

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/giorgiomanieri/godcli/internal/ollama"
)

func TestParseOpenCodeModels(t *testing.T) {
	got := ParseOpenCodeModels("anthropic/claude-opus-5-5\n  openai/gpt-5.5 \nnot a model\n; rm -rf /\nopenai/gpt-5.5\nopenrouter/x/y:free\n")
	if len(got) != 4 || got[1].ID != "anthropic/claude-opus-5-5" || got[2].Label != "gpt-5.5 (openai)" || got[3].ID != "openrouter/x/y:free" {
		t.Fatalf("%+v", got)
	}
}

func TestListHasEveryAgent(t *testing.T) {
	// Strata is found under LOCALAPPDATA: point it at an empty folder.
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("STRATA_HARNESS_DIR", "")
	// Ollama: no program on the PATH, no server at its address.
	t.Setenv("OLLAMA_HOST", "127.0.0.1:9")
	t.Cleanup(ollama.SetExeForTest(""))
	s := New()
	s.lookPath = func(string) (string, error) { return "", errors.New("missing") }
	s.client.Transport = failing{}
	list := s.List(context.Background())
	if len(list) != 7 {
		t.Fatalf("%d agents", len(list))
	}
	for _, a := range list {
		if a.Installed || a.InstallURL == "" || a.UpdateAvailable {
			t.Fatalf("%+v", a)
		}
		if (a.Provider == "cursor" || a.Provider == "opencode" || a.Provider == "strata" || a.Provider == "ollama" || a.Provider == "api") != a.PerTurn {
			t.Fatalf("perTurn %+v", a)
		}
	}
	by := map[string]Agent{}
	for _, a := range list {
		by[a.Provider] = a
	}
	if by["cursor"].DefaultModel != "auto" || len(by["opencode"].Models) == 0 || len(by["strata"].Models) == 0 {
		t.Fatalf("models %+v", by)
	}
}

type failing struct{}

func (failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }
