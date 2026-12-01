package provider_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gongahkia/zsh-git-good/internal/daemon"
)

func TestDeterministicBehaviorFactsUseBothGitSnapshots(t *testing.T) {
	const goBefore = "package cache\nimport (\n \"errors\"\n \"io/fs\"\n)\nfunc clear(err error) error {\n return err\n}\n"
	const handle = " if errors.Is(err, fs.ErrNotExist) {\n  return nil\n }\n"
	goAfter := strings.Replace(goBefore, " return err", handle+" return err", 1)
	for _, test := range []struct {
		name, file, before, after, wanted string
	}{
		{"Go default", "cache.go", "package cache\nconst defaultRetryLimit = 3\n", "package cache\nconst defaultRetryLimit = 4\n", "set default retry limit to 4"},
		{"Python default", "client.py", "DEFAULT_MODE = 'fast'\n", "DEFAULT_MODE = 'safe'\n", "set default mode to safe"},
		{"JavaScript default", "settings.mjs", "export const defaultPageSize = 8;\n", "export const defaultPageSize = 12;\n", "set default page size to 12"},
		{"default name alone", "settings.mjs", "const defaultable = 8;\n", "const defaultable = 12;\n", ""},
		{"quoted example", "settings.mjs", "const example = `\nconst defaultMode = 'fast';\n`;\n", "const example = `\nconst defaultMode = 'safe';\n`;\n", ""},
		{"changed old role", "client.py", "example = \"\"\"\nDEFAULT_MODE = 'fast'\n\"\"\"\n", "example = ''\nDEFAULT_MODE = 'safe'\n# end\n", ""},
		{"ambiguity", "client.py", "DEFAULT_LIMIT = 4\n\ndef example():\n    pass\n\nDEFAULT_MODE = 'fast'\n", "DEFAULT_LIMIT = 8\n\ndef example():\n    pass\n\nDEFAULT_MODE = 'safe'\n", ""},
		{"new Go handling", "cache.go", goBefore, goAfter, "handle fs.ErrNotExist in clear"},
		{"already handled", "cache.go", goAfter, strings.Replace(goAfter, handle, "\n"+handle, 1), ""},
		{"returns the error", "cache.go", goBefore, strings.Replace(goAfter, "return nil", "return err", 1), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			factGit(t, root, "init", "-q", "-b", "main")
			factGit(t, root, "config", "user.name", "Test")
			factGit(t, root, "config", "user.email", "test@example.invalid")
			write := func(contents string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, test.file), []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write(test.before)
			factGit(t, root, "add", test.file)
			factGit(t, root, "commit", "-qm", "Start fixture")
			write(test.after)
			factGit(t, root, "add", test.file)
			write(test.before)
			record, err := daemon.PrepareForEvaluation(context.Background(), factualSettings(), root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if test.wanted != "" {
				if !strings.HasSuffix(record.Candidates[0].Message, test.wanted) || len(record.Grounding[0].EvidenceIDs) != 1 {
					t.Fatalf("missing behavior fact: %#v", record.Candidates)
				}
				return
			}
			for _, candidate := range record.Candidates {
				if strings.Contains(candidate.Message, ": set default ") || strings.Contains(candidate.Message, ": handle ") {
					t.Fatalf("unsupported behavior fact: %q", candidate.Message)
				}
			}
		})
	}
}
