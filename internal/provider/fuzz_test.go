package provider

import (
	"encoding/json"
	"testing"

	"github.com/gongahkia/zsh-git-good/internal/config"
)

func FuzzStructuredResponse(f *testing.F) {
	f.Add(`{"candidates":[{"type":"fix","scope":"cache","subject":"update cache records","evidence_ids":["change:0"]}]}`)
	f.Add(`{"candidates":[{"type":"FIX","subject":"bad","evidence_ids":["change:0"]}]}`)
	f.Add(`{"candidates":[]}`)
	f.Fuzz(func(t *testing.T, content string) {
		if len(content) > MaxResponseBytes {
			return
		}
		_, _ = structuredResponse(content, Deterministic{}.Metadata())
		for _, name := range []string{"codex", "claude-code", "opencode"} {
			backend := Harness{settings: config.Settings{Provider: name, ProviderModel: "fixture"}}
			_, _ = backend.decode([]byte(content))
		}
		var response struct {
			Candidates []Candidate `json:"candidates"`
		}
		if json.Unmarshal([]byte(content), &response) != nil {
			return
		}
		_, _ = (Response{Candidates: response.Candidates, Metadata: Deterministic{}.Metadata()}).ToCandidates()
	})
}
