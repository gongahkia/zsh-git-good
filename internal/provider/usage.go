package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// TokenUsage keeps fresh input, cache reads and cache writes separate because
// providers can price them differently.
type TokenUsage struct {
	Input       int64 `json:"input_tokens"`
	Output      int64 `json:"output_tokens"`
	CachedInput int64 `json:"cached_input_tokens"`
	CacheWrite  int64 `json:"cache_write_tokens"`
}

func responseTokens(content []byte, backend string) *TokenUsage {
	type details struct {
		Cached int64 `json:"cached_tokens"`
		Write  int64 `json:"cache_write_tokens"`
	}
	var response struct {
		Usage *struct {
			Input        *int64  `json:"input_tokens"`
			Output       *int64  `json:"output_tokens"`
			Prompt       *int64  `json:"prompt_tokens"`
			Completion   *int64  `json:"completion_tokens"`
			Read         int64   `json:"cache_read_input_tokens"`
			Create       int64   `json:"cache_creation_input_tokens"`
			InputDetail  details `json:"input_tokens_details"`
			PromptDetail details `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if json.Unmarshal(content, &response) != nil || response.Usage == nil {
		return nil
	}
	u := response.Usage
	switch backend {
	case "anthropic", "claude-code":
		if u.Input != nil && u.Output != nil {
			return &TokenUsage{Input: *u.Input, Output: *u.Output, CachedInput: u.Read, CacheWrite: u.Create}
		}
	case "openai":
		if u.Input != nil && u.Output != nil {
			return &TokenUsage{Input: *u.Input - u.InputDetail.Cached - u.InputDetail.Write,
				Output: *u.Output, CachedInput: u.InputDetail.Cached, CacheWrite: u.InputDetail.Write}
		}
	case "openai-compatible":
		if u.Prompt != nil && u.Completion != nil {
			return &TokenUsage{Input: *u.Prompt - u.PromptDetail.Cached - u.PromptDetail.Write,
				Output: *u.Completion, CachedInput: u.PromptDetail.Cached, CacheWrite: u.PromptDetail.Write}
		}
	}
	return nil
}

func codexEvents(output []byte) (string, *TokenUsage, error) {
	decoder := json.NewDecoder(bytes.NewReader(output))
	var text string
	var tokens *TokenUsage
	for {
		var event struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage *struct {
				Input  *int64 `json:"input_tokens"`
				Output *int64 `json:"output_tokens"`
				Cached int64  `json:"cached_input_tokens"`
				Write  int64  `json:"cache_write_input_tokens"`
			} `json:"usage"`
		}
		if err := decoder.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return "", tokens, errors.New("invalid Codex event stream")
		}
		switch event.Type {
		case "":
			// Older wrapper executables can return the single structured message.
			return string(output), nil, nil
		case "item.completed":
			if event.Item.Type == "agent_message" {
				text = event.Item.Text
			}
		case "turn.completed":
			if u := event.Usage; u != nil && u.Input != nil && u.Output != nil {
				tokens = &TokenUsage{Input: *u.Input - u.Cached - u.Write, Output: *u.Output, CachedInput: u.Cached, CacheWrite: u.Write}
			}
		case "turn.failed":
			return "", tokens, errors.New("Codex generation failed")
		}
	}
	return text, tokens, nil
}
