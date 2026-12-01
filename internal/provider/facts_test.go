package provider_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gongahkia/zsh-git-good/internal/config"
	"github.com/gongahkia/zsh-git-good/internal/daemon"
)

func factGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s %v", args, output, err)
	}
}

func TestFactualProviderUsesStagedChangesAndPreservesBaseline(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ZSH_GIT_GOOD_DATA_DIR", t.TempDir())
	root := t.TempDir()
	factGit(t, root, "init", "-q", "-b", "main")
	factGit(t, root, "config", "user.name", "Test")
	factGit(t, root, "config", "user.email", "test@example.invalid")
	manifest := filepath.Join(root, "package.json")
	before := `{
"dependencies": {
 "widget": "1.0.0"
}}`
	after := strings.ReplaceAll(before, "1.0.0", "2.0.0")
	if err := os.WriteFile(manifest, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	factGit(t, root, "add", ".")
	factGit(t, root, "commit", "-qm", "build(package.json): configure dependencies")
	if err := os.WriteFile(manifest, []byte(after), 0600); err != nil {
		t.Fatal(err)
	}
	factGit(t, root, "add", ".")
	if err := os.WriteFile(manifest, []byte(strings.ReplaceAll(after, "2.0.0", "9.9.9")), 0600); err != nil {
		t.Fatal(err)
	}
	settings := factualSettings()
	record, err := daemon.PrepareForEvaluation(context.Background(), settings, root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, value := range record.Candidates {
		if strings.Contains(value.Message, "widget from 1.0.0 to 2.0.0") {
			found = true
		}
		if strings.Contains(value.Message, "9.9.9") {
			t.Fatal("unstaged version used")
		}
	}
	if !found || !strings.Contains(record.Candidates[0].Message, "widget from 1.0.0 to 2.0.0") {
		t.Fatalf("dependency fact missing: %#v", record.Candidates)
	}
	settings.Provider = "deterministic-baseline"
	baseline, err := daemon.PrepareForEvaluation(context.Background(), settings, root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if baseline.Provider.Model != "metadata-template" || baseline.Candidates[0].Message != "build(package.json): update dependencies" {
		t.Fatalf("baseline changed: %#v", baseline)
	}
}

func TestFactualProviderFocusesImplementationAndAvoidsCoverageClaims(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ZSH_GIT_GOOD_DATA_DIR", t.TempDir())
	root := t.TempDir()
	factGit(t, root, "init", "-q", "-b", "main")
	settings := factualSettings()
	for name, contents := range map[string]string{
		"README.md":         "# Documentation\n",
		"engine.go":         "package engine\nfunc Start() {}\nfunc Stop() {}\n",
		"engine_test.go":    "package engine\nfunc TestStart() {}\n",
		"package-lock.json": "{\"lockfileVersion\": 3}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	factGit(t, root, "add", ".")
	record, err := daemon.PrepareForEvaluation(context.Background(), settings, root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(record.Candidates[0].Message, "add engine.go") {
		t.Fatalf("implementation was lost behind supporting changes or a single symbol: %#v", record.Candidates)
	}
	factGit(t, root, "rm", "--cached", "engine.go", "README.md", "package-lock.json")
	record, err = daemon.PrepareForEvaluation(context.Background(), settings, root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range record.Candidates {
		if !strings.HasPrefix(value.Message, "test") || strings.Contains(value.Message, "coverage") {
			t.Fatalf("test-file evidence became a test-outcome claim: %s", value.Message)
		}
	}
	for _, name := range []string{"src/queue.go", "src/worker.go", "docs/setup.md", "docs/usage.md", "docs/design.md"} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("fixture\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		factGit(t, root, "add", name)
	}
	record, err = daemon.PrepareForEvaluation(context.Background(), settings, root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(record.Candidates[0].Message, "chore(src):") ||
		!strings.Contains(record.Candidates[0].Message, "queue.go and worker.go") {
		t.Fatalf("supporting docs displaced the scope of the implementation: %#v", record.Candidates)
	}
}

func TestFactualProviderDescribesOnlyUnambiguousCallChanges(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ZSH_GIT_GOOD_DATA_DIR", t.TempDir())
	root := t.TempDir()
	factGit(t, root, "init", "-q", "-b", "main")
	factGit(t, root, "config", "user.name", "Test")
	factGit(t, root, "config", "user.email", "test@example.invalid")
	file := filepath.Join(root, "queue.go")
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		factGit(t, root, "add", "queue.go")
	}
	write("package queue\nfunc Load() {\n    stream := queue.Open(path)\n}\n")
	factGit(t, root, "commit", "-qm", "chore: set up queue")
	settings := factualSettings()
	for _, fixture := range []struct {
		assignment string
		wantFact   bool
	}{
		{"stream, err := queue.OpenReadOnly(path)", true},
		{"different := queue.OpenReadOnly(path)", false},
		{"stream := queue.OpenReadOnly(path)\n    log := logs.New()", false},
	} {
		write("package queue\nfunc Load() {\n    " + fixture.assignment + "\n}\n")
		record, err := daemon.PrepareForEvaluation(context.Background(), settings, root, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		found := strings.Contains(record.Candidates[0].Message, "replace queue.Open with queue.OpenReadOnly")
		if found != fixture.wantFact {
			t.Fatalf("%q: primary is %q", fixture.assignment, record.Candidates[0].Message)
		}
	}
}

func TestFactualProviderAddedDeclarationsAndDeletions(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ZSH_GIT_GOOD_DATA_DIR", t.TempDir())
	root := t.TempDir()
	factGit(t, root, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "cache.go"), []byte("package cache\nfunc ClearCache() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	factGit(t, root, "add", ".")
	record, err := daemon.PrepareForEvaluation(context.Background(), factualSettings(), root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, value := range record.Candidates {
		found = found || strings.Contains(value.Message, "ClearCache declaration")
	}
	if !found {
		t.Fatalf("declaration missing: %#v", record.Candidates)
	}
}

func TestFactualProviderNamesRenamesAndDeletions(t *testing.T) {
	for _, operation := range []string{"rename", "remove"} {
		t.Run(operation, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("ZSH_GIT_GOOD_DATA_DIR", t.TempDir())
			root := t.TempDir()
			factGit(t, root, "init", "-q", "-b", "main")
			factGit(t, root, "config", "user.name", "Test")
			factGit(t, root, "config", "user.email", "test@example.invalid")
			if err := os.WriteFile(filepath.Join(root, "OldName.go"), []byte("package example\n"), 0600); err != nil {
				t.Fatal(err)
			}
			factGit(t, root, "add", ".")
			factGit(t, root, "commit", "-qm", "baseline")
			expected := "remove OldName.go"
			if operation == "rename" {
				factGit(t, root, "mv", "OldName.go", "NewName.go")
				expected = "rename NewName.go"
			} else {
				factGit(t, root, "rm", "OldName.go")
			}
			record, err := daemon.PrepareForEvaluation(context.Background(), factualSettings(), root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(record.Candidates[0].Message, expected) {
				t.Fatalf("candidate=%#v", record.Candidates)
			}
			for _, value := range record.Candidates {
				if strings.Contains(value.Message, "refine staged") || strings.Contains(value.Message, "prepare staged") {
					t.Fatalf("generic padding: %s", value.Message)
				}
			}
		})
	}
}

func factualSettings() config.Settings {
	settings := config.Default()
	settings.Provider = "deterministic"
	return settings
}
