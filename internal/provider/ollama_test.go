package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/config"
	"github.com/gongahkia/zsh-git-good/internal/gitstate"
	"github.com/gongahkia/zsh-git-good/internal/repoctx"
)

func TestOllamaListsShowsAndGeneratesStructuredCandidates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/tags":
			_, _ = writer.Write([]byte(`{"models":[{"name":"qwen2.5-coder:0.5b","model":"qwen2.5-coder:0.5b","digest":"abc","size":123,"details":{"quantization_level":"Q4_K_M"}}]}`))
		case "/api/show":
			_, _ = writer.Write([]byte(`{"details":{"quantization_level":"Q4_K_M"}}`))
		case "/api/generate":
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
				return
			}
			if body["stream"] != false || body["format"] == nil || body["keep_alive"] != "5m0s" {
				t.Errorf("unbounded generation request: %#v", body)
			}
			if options, ok := body["options"].(map[string]any); ok && options["num_thread"] != nil {
				t.Errorf("unset thread count overrode Ollama defaults: %#v", options)
			}
			_, _ = writer.Write([]byte(`{"model":"qwen2.5-coder:0.5b","done":true,"response":"{\"type\":\"chore\",\"subject\":\"update staged files\",\"change\":0}"}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	ollama, err := NewOllama(server.URL, "qwen2.5-coder:0.5b", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	models, err := ollama.Models(context.Background())
	if err != nil || len(models) != 1 || models[0].Digest != "abc" {
		t.Fatalf("models=%#v err=%v", models, err)
	}
	shown, err := ollama.Show(context.Background())
	if err != nil || shown.Details.QuantizationLevel != "Q4_K_M" {
		t.Fatalf("show=%#v err=%v", shown, err)
	}
	response, err := ollama.Generate(context.Background(), Request{CWD: providerRepository(t)})
	if err != nil {
		t.Fatal(err)
	}
	values, err := response.ToCandidates()
	if err != nil || len(values) != 1 || values[0].Message != "chore(file.txt): update staged files" || response.Metadata.Quantization != "Q4_K_M" {
		t.Fatalf("response=%#v values=%#v err=%v", response, values, err)
	}
}

func TestOllamaRejectsRemoteAndMalformedOutput(t *testing.T) {
	if _, err := NewOllama("https://example.invalid", "model", time.Second); err == nil {
		t.Fatal("remote Ollama endpoint accepted")
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/generate" {
			_, _ = writer.Write([]byte(`{"done":true,"response":"{\"type\":\"FIX\",\"subject\":\"bad\",\"change\":0}"}`))
			return
		}
		_, _ = writer.Write([]byte(`{"details":{}}`))
	}))
	defer server.Close()
	ollama, err := NewOllama(server.URL, "model", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ollama.Generate(context.Background(), Request{CWD: providerRepository(t)}); err == nil {
		t.Fatal("malformed structured output accepted")
	}
}

func TestOllamaRejectsTrailingStructuredOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/generate" {
			_, _ = writer.Write([]byte(`{"done":true,"response":"{\"type\":\"chore\",\"subject\":\"update staged files\",\"change\":0} {}"}`))
			return
		}
		_, _ = writer.Write([]byte(`{"details":{}}`))
	}))
	defer server.Close()
	ollama, err := NewOllama(server.URL, "model", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ollama.Generate(context.Background(), Request{CWD: providerRepository(t)}); err == nil {
		t.Fatal("trailing structured output accepted")
	}
}

func TestOllamaWireDraftUsesOnlyIncludedEvidence(t *testing.T) {
	var next atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{"details":{}}`))
			return
		}
		var body struct {
			Prompt string `json:"prompt"`
			Format struct {
				Properties map[string]struct {
					Enum []any `json:"enum"`
				} `json:"properties"`
			} `json:"format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if !strings.Contains(body.Prompt, "src/source.go") || strings.Contains(body.Prompt, "PRIVATE-HISTORY") ||
			len(body.Prompt) > ollamaEvidenceBytes || len(body.Format.Properties["change"].Enum) != 1 {
			t.Errorf("unexpected context or schema: %#v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "done_reason": "stop", "response": next.Load()})
	}))
	defer server.Close()
	backend, err := NewOllama(server.URL, "fixture", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	length := strings.Repeat("a", ollamaEvidenceBytes+1)
	request := Request{Context: "PRIVATE-HISTORY", Evidence: []repoctx.Evidence{
		{ID: "change:2", Path: length, Status: "M"},
		{ID: "change:7", Path: "src/source.go", Status: "M"},
	}}
	next.Store(`{"type":"chore","subject":"use new source value","change":0}`)
	response, err := backend.Generate(context.Background(), request)
	if err != nil || len(response.Candidates) != 1 || response.Candidates[0].EvidenceIDs[0] != "change:7" {
		t.Fatalf("response=%#v err=%v", response, err)
	}
	for _, invalid := range []string{
		`{"type":"chore","subject":"use new source value","change":1}`,
		`{"type":"chore","subject":"use new source value"}`,
		`{"type":"chore","subject":"use $variable","change":0}`,
		`{"type":"chore","subject":"source.go","change":0}`,
		`{"type":"chore","subject":"src/source.go","change":0}`,
		`{"type":"chore","subject":"./src/source.go","change":0}`,
		`{"type":"chore","subject":"use new source value","change":0,"scope":"invented"}`,
	} {
		next.Store(invalid)
		_, err := backend.Generate(context.Background(), request)
		var failure *GenerationError
		if !errors.As(err, &failure) || (failure.Kind != "invalid_candidate" && failure.Kind != "invalid_json") {
			t.Fatalf("accepted invalid wire draft %s: %v", invalid, err)
		}
	}
}

func TestOllamaHonorsCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { <-request.Context().Done() }))
	defer server.Close()
	ollama, err := NewOllama(server.URL, "model", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := ollama.Generate(ctx, Request{CWD: providerRepository(t)}); err == nil {
		t.Fatal("cancelled Ollama request succeeded")
	}
}

func TestOllamaChecksStagedDefaultClaims(t *testing.T) {
	var subject atomic.Value
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		var request struct{ Prompt string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if !strings.HasPrefix(request.Prompt, "0 fact: default retry limit: 3 -> 5\n") ||
			strings.Contains(request.Prompt, "const defaultRetryLimit = 9") {
			t.Errorf("wrong staged fact: %q", request.Prompt)
		}
		draft, _ := json.Marshal(map[string]any{"type": "chore", "subject": subject.Load(), "change": 0})
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "done_reason": "stop", "response": string(draft)})
	}))
	defer runtime.Close()
	model, err := NewOllama(runtime.URL, "test-model", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	providerGit(t, repo, "init", "-q", "-b", "main")
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "scan.go"), []byte("package scan\nconst defaultRetryLimit = "+value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("3")
	providerGit(t, repo, "add", "scan.go")
	providerGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Initialize")
	write("5")
	providerGit(t, repo, "add", "scan.go")
	write("9")
	ctx := context.Background()
	state, err := gitstate.Snapshot(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := repoctx.Compile(ctx, repo, state, "ollama")
	if err != nil {
		t.Fatal(err)
	}
	request := Request{CWD: repo, Head: state.Head, IndexTree: state.IndexTree, Evidence: compiled.Evidence(),
		StagedPatch: compiled.StagedPatch(), LocalPatch: compiled.LocalPatch()}
	for _, test := range []struct {
		message  string
		conflict bool
	}{
		{"set default retry limit to 3", true},
		{"set default retry limit from 4 to 5", true},
		{"set default retry limit from 3 to 5", false},
		{"raise the retry limit", false},
		{"set default scan limit to 3", false},
	} {
		subject.Store(test.message)
		response, err := model.Generate(ctx, request)
		if test.conflict {
			var failure *GenerationError
			if !errors.As(err, &failure) || failure.Kind != "grounding_conflict" || len(response.Candidates) != 0 {
				t.Fatalf("accepted %q: %#v, %v", test.message, response, err)
			}
		} else if err != nil || len(response.Candidates) != 1 {
			t.Fatalf("rejected %q: %#v, %v", test.message, response, err)
		}
	}
	t.Run("verification deadline prevents generation", func(t *testing.T) {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		response, err := model.Generate(ctx, request)
		var failure *GenerationError
		if !errors.As(err, &failure) || failure.Kind != "timeout" || len(response.Candidates) != 0 {
			t.Fatalf("generation after verification timed out: %#v, %v", response, err)
		}
	})
}

func TestStructuredCandidateAllowsSafeSentenceCapitalization(t *testing.T) {
	response := Response{Candidates: []Candidate{{Type: "docs", Scope: "repo", Subject: "Update staged documentation", EvidenceIDs: []string{"change:0"}}}}
	values, err := response.ToCandidates()
	if err != nil || len(values) != 1 || values[0].Message != "docs(repo): Update staged documentation" {
		t.Fatalf("sentence-capitalized candidate = %#v err=%v", values, err)
	}
}

func providerRepository(t *testing.T) string {
	t.Helper()
	repository := t.TempDir()
	providerGit(t, repository, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repository, "file.txt"), []byte("staged\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	providerGit(t, repository, "add", "file.txt")
	return repository
}

func providerGit(t *testing.T, cwd string, arguments ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", cwd}, arguments...)...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", arguments, err, output)
	}
}

func TestOllamaConfiguredBudgetsAndGenerationMetrics(t *testing.T) {
	var truncated bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/generate" {
			_, _ = w.Write([]byte(`{"details":{}}`))
			return
		}
		var body struct {
			Options   map[string]int `json:"options"`
			KeepAlive string         `json:"keep_alive"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Options["num_ctx"] != 8192 || body.Options["num_predict"] != 512 || body.Options["num_thread"] != 4 || body.KeepAlive != "0s" {
			t.Errorf("settings not applied: %#v", body)
		}
		reason := "stop"
		if truncated {
			reason = "length"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "done_reason": reason, "load_duration": 120, "prompt_eval_count": 20, "eval_count": 30, "response": `{"type":"chore","subject":"update files","change":0}`})
	}))
	defer server.Close()
	settings := config.Default()
	settings.ProviderModel = "fixture"
	settings.OllamaContextTokens = 8192
	settings.OllamaOutputTokens = 512
	settings.OllamaThreads = 4
	settings.OllamaKeepAlive = 0
	backend, err := NewConfiguredOllama(server.URL, settings)
	if err != nil {
		t.Fatal(err)
	}
	request := Request{CWD: providerRepository(t), Context: "private staged input"}
	response, err := backend.Generate(context.Background(), request)
	if err != nil || response.Metadata.Generation == nil || response.Metadata.Generation.LoadDuration != 120 || response.Metadata.Generation.EvalCount != 30 || response.Metadata.Settings["threads"] != "4" {
		t.Fatalf("response=%#v err=%v", response, err)
	}
	truncated = true
	_, err = backend.Generate(context.Background(), request)
	var failure *GenerationError
	if !errors.As(err, &failure) || failure.Kind != "output_truncated" || strings.Contains(err.Error(), "private staged input") {
		t.Fatalf("failure=%v", err)
	}
}

func TestOllamaColdAndWarmTimeouts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/generate" {
			_, _ = w.Write([]byte(`{"details":{}}`))
			return
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "response": `{"type":"chore","subject":"update files","change":0}`})
	}))
	defer server.Close()
	settings := config.Default()
	settings.ProviderModel = "fixture"
	settings.ProviderTimeout = 10 * time.Millisecond
	settings.OllamaColdTimeout = time.Second
	backend, err := NewConfiguredOllama(server.URL, settings)
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Evidence: []repoctx.Evidence{{ID: "change:0", Path: "cache.txt", Status: "M"}}}
	if _, err := backend.Generate(context.Background(), request); err != nil {
		t.Fatalf("cold request: %v", err)
	}
	_, err = backend.Generate(context.Background(), request)
	var failure *GenerationError
	if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &failure) || failure.Kind != "timeout" {
		t.Fatalf("warm timeout: %v", err)
	}
}
