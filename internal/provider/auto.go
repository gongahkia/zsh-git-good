package provider

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/config"
)

// Auto considers only an existing loopback runtime; it cannot choose a cloud provider.
type Auto struct {
	settings config.Settings
	baseURL  string
	mu       sync.Mutex
	client   *Ollama
}

func (backend *Auto) Metadata() Metadata {
	return Metadata{Name: "auto", Model: "smallest-installed-local", Quantization: "unknown", Runtime: "ollama-local", PromptVersion: config.ProviderPromptVersion}
}

func (backend *Auto) Generate(ctx context.Context, request Request) (Response, error) {
	settings := backend.settings
	if settings.ProviderModel == "" {
		client, err := NewOllama(backend.baseURL, "discovery", 250*time.Millisecond)
		if err != nil {
			return Response{}, err
		}
		discovery, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		models, err := client.Models(discovery)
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
				client.model = model.Name
				shown, err := client.Show(discovery)
				if err != nil {
					continue
				}
				if len(shown.Capabilities) > 0 && !slices.Contains(shown.Capabilities, "completion") {
					continue
				}
				settings.ProviderModel = model.Name
				break
			}
		}
		if settings.ProviderModel == "" {
			return Response{}, fmt.Errorf("no installed local model; select a provider and model with setup customize")
		}
	}
	backend.mu.Lock()
	client := backend.client
	if client == nil || client.model != settings.ProviderModel {
		var err error
		client, err = NewConfiguredOllama(backend.baseURL, settings)
		if err != nil {
			backend.mu.Unlock()
			return Response{}, err
		}
		backend.client = client
	}
	backend.mu.Unlock()
	return client.Generate(ctx, request)
}
