package provider

import (
	"testing"
)

func TestTokenReportsKeepCachedInputSeparate(t *testing.T) {
	want := TokenUsage{Input: 70, Output: 20, CachedInput: 25, CacheWrite: 5}
	for backend, body := range map[string]string{
		"openai":            `{"usage":{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"cached_tokens":25,"cache_write_tokens":5}}}`,
		"openai-compatible": `{"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":25,"cache_write_tokens":5}}}`,
		"anthropic":         `{"usage":{"input_tokens":70,"output_tokens":20,"cache_read_input_tokens":25,"cache_creation_input_tokens":5}}`,
	} {
		if got := responseTokens([]byte(body), backend); got == nil || *got != want {
			t.Fatalf("%s tokens = %+v, want %+v", backend, got, want)
		}
	}
	text, got, err := codexEvents([]byte("{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"draft\"}}\n" +
		"{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":100,\"cached_input_tokens\":25,\"cache_write_input_tokens\":5,\"output_tokens\":20}}"))
	if err != nil || text != "draft" || got == nil || *got != want {
		t.Fatalf("Codex output = %q, %+v, %v", text, got, err)
	}
}
