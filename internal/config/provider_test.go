package config

import "testing"

func TestModelFirstDefaultsAndProviderValidation(t *testing.T) {
	settings := Default()
	if settings.Provider != "auto" || settings.ProviderFallback != "deterministic" || settings.ReasoningEffort != "lowest" {
		t.Fatalf("defaults: %+v", settings)
	}
	for _, name := range []string{"ollama", "openai", "anthropic", "codex", "claude-code", "opencode", "openai-compatible"} {
		content := "[provider]\nname = \"" + name + "\"\nmodel = \"fixture/model\"\n"
		if name == "openai-compatible" {
			content += "base_url = \"https://example.invalid/v1\"\napi_key_env = \"FIXTURE_API_KEY\"\n"
		}
		parsed, err := Parse([]byte(content), "test.toml")
		if err != nil || parsed.ProviderFallback != "deterministic" {
			t.Fatalf("%s: %+v %v", name, parsed, err)
		}
	}
	for _, content := range []string{
		"provider.reasoning_effort = 'high'", "provider.api_key_env = 'bad;env'", "provider.api_key = 'secret'",
		"provider.base_url = 'https://example.invalid'", "provider.executable = 'sh -c command'",
		"[provider]\nname = 'openai-compatible'\nmodel = 'fixture'\nbase_url = 'http://example.invalid'",
		"[provider]\nname = 'openai-compatible'\nmodel = 'fixture'\nbase_url = 'https://user:secret@example.invalid'",
		"[provider]\nname = 'opencode'\nmodel = 'big-pickle'",
	} {
		if _, err := Parse([]byte(content), "test.toml"); err == nil {
			t.Fatalf("invalid provider config accepted: %s", content)
		}
	}
}
