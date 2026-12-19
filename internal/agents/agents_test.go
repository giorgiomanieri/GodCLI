package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"2.1.354", "2.1.353", true}, {"2.1.353", "2.1.353", false}, {"2.0.9", "2.1.0", false}, {"10.0.0", "9.9.9", true}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestCodexModelsFromCache(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":[
		{"slug":"gpt-x","display_name":"GPT-X","default_reasoning_level":"medium","visibility":"list","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]},
		{"slug":"hidden","visibility":"hide"}]}`), 0o600)
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte("model = \"gpt-x\"\n[profiles.a]\nmodel = \"other\"\n"), 0o600)
	s := &Service{CodexHome: dir}
	models, def := s.codexModels()
	if def != "gpt-x" || len(models) != 2 || models[1].ID != "gpt-x" || len(models[1].Efforts) != 2 {
		t.Fatalf("models %+v, default %q", models, def)
	}
}
