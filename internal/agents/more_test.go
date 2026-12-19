package agents

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestParseOpenCodeModels(t *testing.T) {
	got := ParseOpenCodeModels("anthropic/claude-opus-5-5\n  openai/gpt-5.5 \nnot a model\n; rm -rf /\nopenai/gpt-5.5\nopenrouter/x/y:free\n")
	if len(got) != 4 || got[1].ID != "anthropic/claude-opus-5-5" || got[2].Label != "gpt-5.5 (openai)" || got[3].ID != "openrouter/x/y:free" {
		t.Fatalf("%+v", got)
	}
}

func TestListHasEveryAgent(t *testing.T) {
	s := New()
	s.lookPath = func(string) (string, error) { return "", errors.New("missing") }
	s.client.Transport = failing{}
	list := s.List(context.Background())
	if len(list) != 4 {
		t.Fatalf("%d agents", len(list))
	}
	for _, a := range list {
		if a.Installed || a.InstallURL == "" || a.UpdateAvailable {
			t.Fatalf("%+v", a)
		}
		if (a.Provider == "cursor" || a.Provider == "opencode") != a.PerTurn {
			t.Fatalf("perTurn %+v", a)
		}
	}
	if list[2].Provider != "cursor" || list[2].DefaultModel != "auto" || len(list[3].Models) == 0 {
		t.Fatalf("models %+v %+v", list[2], list[3])
	}
}

type failing struct{}

func (failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }
