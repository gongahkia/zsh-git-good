package provider

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/config"
)

// Auto considers only an existing loopback runtime; it cannot choose a cloud provider.
type Auto struct {
	settings config.Settings
	baseURL  string
}

func (backend Auto) Metadata() Metadata {
	return Metadata{Name: "auto", Model: "smallest-installed-local", Quantization: "unknown", Runtime: "ollama-local", PromptVersion: config.ProviderPromptVersion}
}

func (backend Auto) Generate(ctx context.Context, request Request) (Response, error) {
	settings := backend.settings
	if settings.ProviderModel == "" {
		client, err := NewOllama(backend.baseURL, "discovery", 250*time.Millisecond)
		if err != nil {
			return Response{}, err
		}
		models, err := client.Models(ctx)
		if err != nil {
			return Response{}, fmt.Errorf("local model discovery unavailable")
		}
		sort.SliceStable(models, func(i, j int) bool {
			if models[i].Size != models[j].Size {
				return models[i].Size < models[j].Size
			}
			return models[i].Name < models[j].Name
		})
		for _, model := range models {
			if model.Name != "" && model.Size > 0 {
				settings.ProviderModel = model.Name
				break
			}
		}
		if settings.ProviderModel == "" {
			return Response{}, fmt.Errorf("no installed local model; select a provider and model with setup customize")
		}
	}
	client, err := NewConfiguredOllama(backend.baseURL, settings)
	if err != nil {
		return Response{}, err
	}
	return client.Generate(ctx, request)
}
