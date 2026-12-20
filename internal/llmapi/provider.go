package llmapi

import (
	"context"

	"github.com/giorgiomanieri/godcli/internal/catalog"
	"github.com/giorgiomanieri/godcli/internal/ollama"
	"github.com/giorgiomanieri/godcli/internal/transcript"
)

// NewProvider returns the chat provider of API models: GodCLI's agent loop, as for Ollama.
func NewProvider(cat *catalog.Catalog) *ollama.Provider {
	return ollama.NewEngine(cat, ollama.Engine{
		Name: Name, Transcript: transcript.ProviderAPI, Label: "API",
		DefaultModel: func(context.Context) (string, error) { return DefaultModel() },
		Backend:      Resolve,
	})
}
