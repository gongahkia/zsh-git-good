package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/cloud"
	"github.com/gongahkia/zsh-git-good/internal/config"
	"github.com/gongahkia/zsh-git-good/internal/ipc"
)

func TestCloudModelFirstFallbackGrantRecoveryAndRevocation(t *testing.T) {
	var calls atomic.Int32
	var mode atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if mode.Load() == 1 {
			w.WriteHeader(503)
			return
		}
		subject := "update staged files"
		if mode.Load() == 2 {
			subject = "all tests passed"
		}
		candidate := fmt.Sprintf(`{"candidates":[{"type":"chore","scope":"","subject":%q,"evidence_ids":["change:0"]}]}`, subject)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": candidate}}}})
	}))
	defer endpoint.Close()
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("ZSH_GIT_GOOD_CONFIG", path)
	t.Setenv("FIXTURE_API_KEY", "mock-only")
	content := fmt.Sprintf("[provider]\nname = 'openai-compatible'\nmodel = 'fixture'\nbase_url = %q\napi_key_env = 'FIXTURE_API_KEY'\n", endpoint.URL)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	server := New(settings, "", t.TempDir())
	defer server.Close()
	server.cloud, err = cloud.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository := daemonRepository(t, "provider.go")
	state := daemonSnapshot(t, repository)
	lookup := ipc.Request{Fingerprint: state.Fingerprint, Repository: state.RepoID, Worktree: state.WorktreeID}
	readRecord := func() Record {
		t.Helper()
		reply := server.lookup(lookup)
		var record Record
		if reply.Status != "ready" || json.Unmarshal(reply.Payload, &record) != nil {
			t.Fatalf("no ready record: %+v failure=%s", reply, server.failure(state.Fingerprint))
		}
		return record
	}
	server.generate(context.Background(), state, repository, 1)
	record := readRecord()
	if calls.Load() != 0 || record.Provider.Name != "deterministic" || record.Cloud != nil || record.Provider.Settings["fallback_from"] != "openai-compatible" {
		t.Fatalf("ungranted fallback=%+v calls=%d", record, calls.Load())
	}
	if _, err := server.cloud.Set("openai-compatible", []cloud.ContextClass{cloud.StagedDiff}); err != nil {
		t.Fatal(err)
	}
	server.cloudChanged("openai-compatible")
	if server.lookup(lookup).Status == "ready" {
		t.Fatal("grant kept fallback instead of retrying the model")
	}
	server.generate(context.Background(), state, repository, 2)
	record = readRecord()
	if calls.Load() != 1 || record.Provider.Name != "openai-compatible" || record.Cloud == nil {
		t.Fatalf("model was not primary: %+v calls=%d", record, calls.Load())
	}
	if err := server.cloud.Revoke("openai-compatible"); err != nil {
		t.Fatal(err)
	}
	if reply := server.lookup(lookup); reply.Status != "stale" {
		t.Fatalf("revoked model record rendered: %+v", reply)
	}
	server.generate(context.Background(), state, repository, 3)
	if record = readRecord(); record.Cloud != nil || record.Provider.Name != "deterministic" || calls.Load() != 1 {
		t.Fatalf("revoked grant did not stay local: %+v", record)
	}
	if _, err := server.cloud.Set("openai-compatible", []cloud.ContextClass{cloud.StagedDiff}); err != nil {
		t.Fatal(err)
	}
	for _, value := range []int32{1, 2} {
		mode.Store(value)
		server.generate(context.Background(), state, repository, uint64(4+value))
		record = readRecord()
		if record.Provider.Name != "deterministic" || record.Cloud != nil {
			t.Fatalf("failed/ungrounded model retained cloud provenance: %+v", record)
		}
	}
	record.CreatedAt = time.Now().Add(-31 * time.Second)
	if !server.expired(record) {
		t.Fatal("fallback can mask a recovered model indefinitely")
	}
}
