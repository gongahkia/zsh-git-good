package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/config"
)

const fixtureCandidates = `{"candidates":[{"type":"chore","scope":"","subject":"update staged files","evidence_ids":["change:0"]}]}`

func authorizedFixture() Request {
	return Request{Context: "redacted staged input", Authorized: func(context.Context) bool { return true }, RetryAllowed: func(context.Context) bool { return true }}
}

func TestAutoSelectsSmallestInstalledLocalModelWithoutPulling(t *testing.T) {
	var generations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"name":"embedding","size":100},{"name":"large","size":9000},{"name":"small","size":1000}]}`)
		case "/api/show":
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			capability := "completion"
			if body.Model == "embedding" {
				capability = "embedding"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"capabilities": []string{capability}})
		case "/api/generate":
			generations.Add(1)
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "small" || body["think"] != false {
				t.Errorf("incorrect local request: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "response": `{"type":"chore","subject":"update staged files","change":0}`})
		default:
			t.Errorf("unexpected local operation: %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	backend := Auto{settings: config.Default(), baseURL: server.URL}
	response, err := backend.Generate(context.Background(), Request{CWD: providerRepository(t)})
	if err != nil || response.Metadata.Name != "ollama" || response.Metadata.Model != "small" || generations.Load() != 1 {
		t.Fatalf("response=%+v err=%v calls=%d", response, err, generations.Load())
	}
}

func TestLocalDiscoveryRejectsRedirectsAndHonorsItsOwnDeadline(t *testing.T) {
	var leaked atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer destination.Close()
	for _, redirect := range []bool{true, false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if redirect {
				http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
				return
			}
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		}))
		backend := &Auto{settings: config.Default(), baseURL: server.URL}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		started := time.Now()
		if _, err := backend.Generate(ctx, Request{Context: "private input"}); err == nil || time.Since(started) > time.Second {
			t.Fatalf("discovery escaped its boundary: %v elapsed=%s", err, time.Since(started))
		}
		cancel()
		server.Close()
	}
	if leaked.Load() != 0 {
		t.Fatal("local-only discovery followed a redirect")
	}
}

func TestRemoteAPIContractsAndAuthorization(t *testing.T) {
	for _, name := range []string{"anthropic", "openai-compatible"} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["stream"] != false || body["model"] != "fixture" {
					t.Errorf("invalid request: %+v", body)
				}
				if name == "anthropic" {
					thinking, _ := body["thinking"].(map[string]any)
					if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "private-key" || thinking["type"] != "disabled" || body["output_config"] == nil {
						t.Errorf("invalid Anthropic contract: %s %+v", r.URL.Path, body)
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"stop_reason": "end_turn", "content": []map[string]string{{"type": "text", "text": fixtureCandidates}}})
				} else {
					if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer private-key" || body["response_format"] == nil {
						t.Errorf("invalid compatible contract: %s %+v", r.URL.Path, body)
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": fixtureCandidates}}}})
				}
			}))
			defer server.Close()
			settings := config.Default()
			settings.Provider, settings.ProviderModel, settings.ProviderKeyEnv, settings.ProviderBaseURL = name, "fixture", "FIXTURE_PROVIDER_KEY", server.URL+"/v1"
			t.Setenv("FIXTURE_PROVIDER_KEY", "private-key")
			backend, err := NewRemote(settings)
			if err != nil {
				t.Fatal(err)
			}
			backend.baseURL = server.URL + "/v1"
			request := authorizedFixture()
			request.Authorized = func(context.Context) bool { return false }
			if _, err := backend.Generate(context.Background(), request); err == nil || calls.Load() != 0 {
				t.Fatalf("unauthorized request: %v calls=%d", err, calls.Load())
			}
			request = authorizedFixture()
			request.RetryAllowed = func(context.Context) bool { return false }
			if _, err := backend.Generate(context.Background(), request); err == nil || calls.Load() != 0 {
				t.Fatalf("stale request: %v", err)
			}
			response, err := backend.Generate(context.Background(), authorizedFixture())
			if err != nil || len(response.Candidates) != 1 || response.Metadata.Name != name {
				t.Fatalf("response=%+v err=%v", response, err)
			}
			encoded, _ := json.Marshal(response)
			if strings.Contains(string(encoded), "private-key") || strings.Contains(string(encoded), "redacted staged input") {
				t.Fatalf("private data in result: %s", encoded)
			}
			t.Setenv("FIXTURE_PROVIDER_KEY", "")
			if _, err := backend.Generate(context.Background(), authorizedFixture()); err == nil || calls.Load() != 1 {
				t.Fatalf("missing credential: %v", err)
			}
		})
	}
}

func TestCompatibleRejectsRedirectsTruncationAndUnsafeOutput(t *testing.T) {
	t.Setenv("FIXTURE_PROVIDER_KEY", "private-key")
	var redirected atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
	defer destination.Close()
	for _, response := range []string{
		`{"choices":[{"finish_reason":"length","message":{"content":"{}"}}]}`,
		`{"choices":[{"finish_reason":"stop","message":{"content":"{\"candidates\":[{\"type\":\"chore\",\"subject\":\"$(id)\",\"evidence_ids\":[\"change:0\"]}]}"}}]}`,
		"redirect", strings.Repeat("x", MaxResponseBytes+1),
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if response == "redirect" {
				http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
			} else {
				fmt.Fprint(w, response)
			}
		}))
		settings := config.Default()
		settings.Provider, settings.ProviderModel, settings.ProviderBaseURL, settings.ProviderKeyEnv = "openai-compatible", "fixture", server.URL, "FIXTURE_PROVIDER_KEY"
		backend, _ := NewRemote(settings)
		if _, err := backend.Generate(context.Background(), authorizedFixture()); err == nil {
			t.Fatalf("invalid response accepted: %.80s", response)
		}
		server.Close()
	}
	if redirected.Load() != 0 {
		t.Fatal("credential-bearing request followed a redirect")
	}
}

func fakeHarness(t *testing.T, name, behavior string) (*Harness, string) {
	t.Helper()
	root := t.TempDir()
	capture := filepath.Join(root, "capture.json")
	executable := filepath.Join(root, "fake-cli")
	program := fmt.Sprintf("#!/usr/bin/env python3\nimport sys,os,json,time\nfrom pathlib import Path\nrequest=sys.stdin.read()\nPath(%q).write_text(json.dumps({'args':sys.argv[1:],'cwd':os.getcwd(),'env':dict(os.environ),'stdin':request,'config':Path('opencode.json').read_text() if Path('opencode.json').exists() else ''}))\n%s\n", capture, behavior)
	if err := os.WriteFile(executable, []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	settings := config.Default()
	settings.Provider, settings.ProviderExecutable, settings.ProviderModel = name, executable, "gpt-5-codex"
	if name == "claude-code" {
		settings.ProviderModel = "sonnet"
	}
	if name == "opencode" {
		settings.ProviderModel = "opencode/big-pickle"
	}
	settings.ProviderTimeout = 12 * time.Second
	backend, err := NewHarness(settings)
	if err != nil {
		t.Fatal(err)
	}
	return backend, capture
}

func TestHarnessesUseLiteralArgumentsIsolatedSessionsAndNativeAuthentication(t *testing.T) {
	for _, name := range []string{"codex", "claude-code", "opencode"} {
		t.Run(name, func(t *testing.T) {
			payload := fixtureCandidates
			if name == "claude-code" {
				payload = `{"is_error":false,"structured_output":` + fixtureCandidates + `}`
			}
			if name == "opencode" {
				encoded, _ := json.Marshal(map[string]any{"type": "text", "part": map[string]string{"text": fixtureCandidates}})
				payload = string(encoded)
			}
			backend, capture := fakeHarness(t, name, fmt.Sprintf("print(%q)", payload))
			t.Setenv("UNRELATED_SECRET", "must-not-inherit")
			t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), "existing-auth"))
			request := authorizedFixture()
			request.Authorized = func(context.Context) bool { return false }
			if _, err := backend.Generate(context.Background(), request); err == nil {
				t.Fatal("ungranted harness ran")
			}
			if _, err := os.Stat(capture); !os.IsNotExist(err) {
				t.Fatal("ungranted harness was launched")
			}
			response, err := backend.Generate(context.Background(), authorizedFixture())
			if err != nil || response.Metadata.Name != name || len(response.Candidates) != 1 {
				t.Fatalf("response=%+v err=%v", response, err)
			}
			var captured struct {
				Args          []string
				CWD           string
				Env           map[string]string
				Stdin, Config string
			}
			content, err := os.ReadFile(capture)
			if err != nil || json.Unmarshal(content, &captured) != nil {
				t.Fatalf("capture: %s %v", content, err)
			}
			if !strings.Contains(captured.Stdin, "redacted staged input") || strings.Contains(strings.Join(captured.Args, " "), "redacted staged input") || captured.Env["UNRELATED_SECRET"] != "" {
				t.Fatal("context/credential boundary was lost")
			}
			if _, err := os.Stat(captured.CWD); !os.IsNotExist(err) {
				t.Fatal("private session was retained")
			}
			args := strings.Join(captured.Args, " ")
			switch name {
			case "codex":
				if strings.Contains(args, "model_providers.openai.") {
					t.Fatalf("Codex rejects overrides of its built-in provider: %s", args)
				}
				if !strings.Contains(args, "--ignore-user-config") || !strings.Contains(args, "--ephemeral") || !strings.Contains(args, "shell_tool") || !strings.Contains(args, `model_reasoning_effort="low"`) || captured.Env["CODEX_HOME"] != os.Getenv("CODEX_HOME") {
					t.Fatalf("unsafe Codex invocation: %s", args)
				}
			case "claude-code":
				if !strings.Contains(args, "--safe-mode --restricted --tools  --disallowedTools mcp__*") || !strings.Contains(args, "--effort low") || !strings.Contains(args, "--no-session-persistence") || !strings.Contains(args, "--max-turns 2") {
					t.Fatalf("unsafe Claude invocation: %s", args)
				}
			case "opencode":
				if !strings.Contains(args, "--standalone") || !strings.Contains(args, "opencode/big-pickle") || strings.Contains(args, "#low") || captured.Env["OPENCODE_DB"] != ":memory:" || !strings.Contains(captured.Config, `"effect":"deny"`) {
					t.Fatalf("unsafe OpenCode invocation: %s %s", args, captured.Config)
				}
			}
		})
	}
}

func TestHarnessDefaultsAndOpenCodeNativeAuth(t *testing.T) {
	for _, name := range []string{"codex", "claude-code"} {
		backend, _ := fakeHarness(t, name, "")
		backend.settings.ProviderModel = ""
		args, err := backend.arguments(t.TempDir(), "{}")
		if err != nil || slices.Contains(args, "--model") || !backend.Metadata().Valid() {
			t.Fatalf("%s did not use its default model: %v %v", name, args, err)
		}
	}
	backend, _ := fakeHarness(t, "opencode", "")
	dataDir, db := t.TempDir(), "custom.db"
	t.Setenv("XDG_DATA_HOME", dataDir)
	t.Setenv("OPENCODE_DB", db)
	root := t.TempDir()
	env, err := backend.environment(root)
	if err != nil || !slices.Contains(env, "OPENCODE_DB=:memory:") || !slices.Contains(env, "XDG_DATA_HOME="+filepath.Join(root, "data")) {
		t.Fatalf("OpenCode default must isolate its database: %v", err)
	}
	backend.settings.OpenCodeNativeAuth = true
	env, err = backend.environment(root)
	if err != nil || !slices.Contains(env, "OPENCODE_DB="+db) || !slices.Contains(env, "XDG_DATA_HOME="+dataDir) || backend.Metadata().Settings["session"] != "native-db-archived" {
		t.Fatalf("OpenCode native authentication must select its existing database: %v", err)
	}
}

func TestHarnessCancellationRevocationAndOutputBounds(t *testing.T) {
	backend, _ := fakeHarness(t, "codex", "time.sleep(5)")
	backend.settings.ProviderTimeout = 100 * time.Millisecond
	started := time.Now()
	if _, err := backend.Generate(context.Background(), authorizedFixture()); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 3*time.Second {
		t.Fatalf("harness deadline was not enforced: %v elapsed=%s", err, time.Since(started))
	}
	oversized, _ := fakeHarness(t, "codex", "print('x'*300000, flush=True); time.sleep(30)")
	if _, err := oversized.Generate(context.Background(), authorizedFixture()); !errors.Is(err, errHarnessOutputLimit) {
		t.Fatalf("oversized harness output did not end the process: %v", err)
	}
	backend, capture := fakeHarness(t, "codex", "time.sleep(30)")
	var allowed atomic.Bool
	allowed.Store(true)
	request := authorizedFixture()
	request.Authorized = func(context.Context) bool { return allowed.Load() }
	done := make(chan error, 1)
	go func() { _, err := backend.Generate(context.Background(), request); done <- err }()
	deadline := time.Now().Add(8 * time.Second)
	for {
		if _, err := os.Stat(capture); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("harness did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	allowed.Store(false)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("revoked harness completed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("revoked process survived")
	}
}

func TestLowestReasoningUsesModelCapabilities(t *testing.T) {
	for model, want := range map[string]string{"gpt-5": "minimal", "gpt-5.2": "none", "gpt-5.3-codex": "low", "gpt-4.1": ""} {
		if got := openAIEffort(model, "lowest"); got != want {
			t.Fatalf("%s: %q want %q", model, got, want)
		}
	}
}
