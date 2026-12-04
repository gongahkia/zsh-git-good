package usage

import (
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/provider"
)

func TestUsageSeparatesRepositoriesAndUnpricedRequests(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := Path(dir)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	personal, work := strings.Repeat("a", 64), strings.Repeat("b", 64)
	model := provider.Metadata{Name: "codex", Model: "fixture"}
	record := func(repo string, meta provider.Metadata, tokens *provider.TokenUsage) {
		t.Helper()
		if err := Record(path, repo, "example", meta, tokens, now); err != nil {
			t.Fatal(err)
		}
	}
	record(personal, model, &provider.TokenUsage{Input: 800, CachedInput: 200, Output: 100})
	record(personal, model, nil)
	record(work, provider.Metadata{Name: "ollama", Model: "fixture"}, &provider.TokenUsage{Input: 10, Output: 2})
	cached := 1.0
	if err := SetRate(path, "codex", "fixture", Rate{Input: 2, Output: 8, CachedInput: &cached}); err != nil {
		t.Fatal(err)
	}
	all, err := Read(path, "2026-12", "")
	if err != nil || len(all.Rows) != 2 || all.Total.Attempts != 3 || all.Total.Unpriced != 1 || math.Abs(all.Total.EstimatedUSD-0.0026) > 0.00000001 {
		t.Fatalf("combined report: %+v, %v", all, err)
	}
	repo, err := Read(path, "2026-12", work)
	if err != nil || len(repo.Rows) != 1 || repo.Total.Attempts != 1 || repo.Total.EstimatedUSD != 0 || repo.Total.Unpriced != 0 {
		t.Fatalf("offline report: %+v, %v", repo, err)
	}
}
