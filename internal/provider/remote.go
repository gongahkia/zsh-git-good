package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/gongahkia/zsh-git-good/internal/config"
)

// Remote supports fixed Anthropic Messages and explicitly configured compatible APIs.
type Remote struct {
	name, baseURL, model, keyEnv, effort string
	client                               *http.Client
}

func NewRemote(settings config.Settings) (*Remote, error) {
	base, key := settings.ProviderBaseURL, settings.ProviderKeyEnv
	if settings.Provider == "anthropic" {
		base = "https://api.anthropic.com/v1"
		if key == "" {
			key = "ANTHROPIC_API_KEY"
		}
	} else if settings.Provider == "openai-compatible" {
		if base == "" {
			return nil, fmt.Errorf("compatible API base URL is required")
		}
		if key == "" {
			key = "OPENAI_API_KEY"
		}
	} else {
		return nil, fmt.Errorf("unsupported remote provider")
	}
	return &Remote{name: settings.Provider, baseURL: strings.TrimRight(base, "/"), model: settings.ProviderModel, keyEnv: key, effort: openAIEffort(settings.ProviderModel, settings.ReasoningEffort), client: privateHTTPClient(settings.ProviderTimeout)}, nil
}

func (backend *Remote) Metadata() Metadata {
	effort := backend.effort
	if backend.name == "anthropic" {
		effort = "thinking-disabled"
	}
	return Metadata{Name: backend.name, Model: backend.model, Runtime: backend.name + "-api", Quantization: "provider_managed", PromptVersion: config.ProviderPromptVersion, Settings: map[string]string{"reasoning_effort": effort, "stream": "false", "tools": "disabled"}}
}

func (backend *Remote) Generate(ctx context.Context, request Request) (Response, error) {
	if request.Context == "" || len(request.Context) > MaxPromptBytes {
		return Response{}, fmt.Errorf("invalid selected cloud context size")
	}
	if err := authorized(request, ctx); err != nil {
		return Response{}, err
	}
	key := os.Getenv(backend.keyEnv)
	if key == "" {
		return Response{}, fmt.Errorf("%s credential is unavailable", backend.name)
	}
	body := map[string]any{"model": backend.model, "stream": false, "max_tokens": 512}
	path := "/chat/completions"
	if backend.name == "anthropic" {
		path = "/messages"
		body["system"] = generationInstructions
		body["messages"] = []map[string]string{{"role": "user", "content": request.Context}}
		body["thinking"] = map[string]string{"type": "disabled"}
		body["output_config"] = map[string]any{"format": map[string]any{"type": "json_schema", "schema": responseSchema()}}
	} else {
		body["messages"] = []map[string]string{{"role": "system", "content": generationInstructions}, {"role": "user", "content": request.Context}}
		body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "commit_candidates", "strict": true, "schema": responseSchema()}}
		if backend.effort != "" {
			body["reasoning_effort"] = backend.effort
		}
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return Response{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, backend.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return Response{}, fmt.Errorf("invalid provider request")
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	if backend.name == "anthropic" {
		httpRequest.Header.Set("x-api-key", key)
		httpRequest.Header.Set("anthropic-version", "2023-06-01")
	} else {
		httpRequest.Header.Set("Authorization", "Bearer "+key)
	}
	// Recheck immediately before transfer, after request construction.
	if err := authorized(request, ctx); err != nil {
		return Response{}, err
	}
	var tokens *TokenUsage
	if request.ReportUsage != nil {
		defer func() { request.ReportUsage(backend.Metadata(), tokens) }()
	}
	response, err := backend.client.Do(httpRequest)
	if err != nil {
		return Response{}, fmt.Errorf("%s request failed", backend.name)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, MaxResponseBytes+1))
	if err != nil || len(content) > MaxResponseBytes {
		return Response{}, fmt.Errorf("invalid bounded provider response")
	}
	if request.ReportUsage != nil {
		tokens = responseTokens(content, backend.name)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Response{}, fmt.Errorf("%s response status %d", backend.name, response.StatusCode)
	}
	text := ""
	if backend.name == "anthropic" {
		var decoded struct {
			StopReason string `json:"stop_reason"`
			Content    []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(content, &decoded) != nil || decoded.StopReason != "end_turn" {
			return Response{}, fmt.Errorf("incomplete Anthropic response")
		}
		for _, part := range decoded.Content {
			if part.Type == "text" {
				text += part.Text
			}
		}
	} else {
		var decoded struct {
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Message      struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal(content, &decoded) != nil || len(decoded.Choices) != 1 || decoded.Choices[0].FinishReason != "stop" {
			return Response{}, fmt.Errorf("incomplete compatible API response")
		}
		text = decoded.Choices[0].Message.Content
	}
	return structuredResponse(text, backend.Metadata())
}
