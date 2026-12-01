package provider_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gongahkia/zsh-git-good/internal/daemon"
)

func TestGuardCandidateRequiresStagedTestForTheSameRejection(t *testing.T) {
	const implementation = "package catalog\nimport \"errors\"\nvar errSize = errors.New(\"invalid size\")\nfunc validateSize(size int) error {\n\treturn nil\n}\n"
	const testFile = "package catalog\nimport (\"errors\"; \"testing\")\nfunc TestValidateSize(t *testing.T) {\n\terr := validateSize(-3)\n\tif !errors.Is(err, errSize) {\n\t\tt.Fatal(err)\n\t}\n}\n"
	for _, item := range []struct {
		name, test   string
		stage, match bool
		previous     string
	}{
		{"matching guard and assertion", testFile, true, true, ""},
		{"unstaged assertion", testFile, false, false, ""},
		{"different rejection", strings.ReplaceAll(testFile, "errSize", "errOther"), true, false, ""},
		{"input outside guard", strings.ReplaceAll(testFile, "validateSize(-3)", "validateSize(3)"), true, false, ""},
		{"wrong function", strings.ReplaceAll(testFile, "validateSize(-3)", "validateWeight(-3)"), true, false, ""},
		{"assertion inside a raw string", "package catalog\nconst fixture = `\n" + testFile + "`\n", true, false, ""},
		{"widened guard with previously rejected input", testFile, true, false, "<"},
		{"widened guard with newly rejected input", strings.ReplaceAll(testFile, "-3", "0"), true, true, "<"},
	} {
		t.Run(item.name, func(t *testing.T) {
			root := t.TempDir()
			factGit(t, root, "init", "-q", "-b", "main")
			factGit(t, root, "config", "user.name", "Test")
			factGit(t, root, "config", "user.email", "test@example.invalid")
			write := func(name, content string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			withGuard := func(operator string) string {
				return strings.Replace(implementation, "\treturn nil", "\tif size "+operator+" 0 {\n\t\treturn errSize\n\t}\n\treturn nil", 1)
			}
			before, after, want := implementation, withGuard("<"), "reject negative size in validateSize"
			if item.previous != "" {
				before, after, want = withGuard(item.previous), withGuard("<="), "reject nonpositive size in validateSize"
			}
			write("size.go", before)
			factGit(t, root, "add", "size.go")
			factGit(t, root, "commit", "-qm", "chore: start catalog")
			write("size.go", after)
			factGit(t, root, "add", "size.go")
			write("size_test.go", item.test)
			if item.stage {
				factGit(t, root, "add", "size_test.go")
			}
			record, err := daemon.PrepareForEvaluation(context.Background(), factualSettings(), root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if item.match {
				if !strings.Contains(record.Candidates[0].Message, want) || len(record.Grounding[0].EvidenceIDs) != 2 {
					t.Fatalf("primary requires both the guard and its test: %+v", record.Candidates)
				}
			} else {
				for _, candidate := range record.Candidates {
					if strings.Contains(candidate.Message, ": reject ") {
						t.Fatalf("unsupported guard claim: %q", candidate.Message)
					}
				}
			}
		})
	}
}

func TestGuardCandidatesRequireMatchingImportsAndAssertions(t *testing.T) {
	for _, fixture := range []struct {
		name, source, test, before, after, assertion, replacement, want string
	}{
		{
			name:   "Python unittest",
			source: "src/zones.py", test: "tests/test_zones.py",
			before:      "def check_zone(zone):\n    return zone\n",
			after:       "def check_zone(zone):\n    if zone == \"\":\n        raise ValueError(\"invalid zone\")\n    return zone\n",
			assertion:   "import unittest\nfrom zones import check_zone\nclass ZonesTest(unittest.TestCase):\n    def test_empty(self):\n        with self.assertRaisesRegex(ValueError, \"invalid zone\"):\n            check_zone(\"\")\n",
			replacement: "from elsewhere import check_zone",
			want:        "reject empty zone in check_zone",
		},
		{
			name:   "JavaScript Node",
			source: "src/pages.js", test: "tests/pages.test.js",
			before:      "export function parsePage(page) {\n  return page;\n}\n",
			after:       "export function parsePage(page) {\n  if (page <= 0) {\n    throw new RangeError(\"invalid page\");\n  }\n  return page;\n}\n",
			assertion:   "import assert from 'node:assert/strict';\nimport test from 'node:test';\nimport { parsePage } from '../src/pages.js';\ntest('rejects zero', () => {\n  assert.throws(() => parsePage(0), {name: 'RangeError', message: 'invalid page'});\n});\n",
			replacement: "import { parsePage } from '../src/other.js';",
			want:        "reject nonpositive page in parsePage",
		},
		{
			name:   "TypeScript Node",
			source: "src/flags.ts", test: "tests/flags.test.ts",
			before:      "export function readFlag(flag: string | null) {\n  return flag;\n}\n",
			after:       "export function readFlag(flag: string | null) {\n  if (flag === null) {\n    throw new TypeError(\"invalid flag\");\n  }\n  return flag;\n}\n",
			assertion:   "import assert from 'node:assert/strict';\nimport test from 'node:test';\nimport { readFlag } from '../src/flags.ts';\ntest('rejects null', () => {\n  assert.throws(() => readFlag(null), {name: 'TypeError', message: 'invalid flag'});\n});\n",
			replacement: "import { readFlag } from '../src/other.ts';",
			want:        "reject null flag in readFlag",
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			root := t.TempDir()
			factGit(t, root, "init", "-q", "-b", "main")
			factGit(t, root, "config", "user.name", "Test")
			factGit(t, root, "config", "user.email", "test@example.invalid")
			stage := func(name, contents string) {
				t.Helper()
				file := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
					t.Fatal(err)
				}
				factGit(t, root, "add", name)
			}
			stage(fixture.source, fixture.before)
			factGit(t, root, "commit", "-qm", "chore: initialize")
			stage(fixture.source, fixture.after)
			stage(fixture.test, fixture.assertion)
			record, err := daemon.PrepareForEvaluation(context.Background(), factualSettings(), root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(record.Candidates[0].Message, fixture.want) || len(record.Grounding[0].EvidenceIDs) != 2 {
				t.Fatalf("missing paired evidence: %+v", record.Candidates)
			}
			lines := strings.Split(fixture.assertion, "\n")
			for index, line := range lines {
				if strings.Contains(line, "import") && !strings.Contains(line, "node:") && !strings.Contains(line, "unittest") {
					lines[index] = fixture.replacement
					break
				}
			}
			stage(fixture.test, strings.Join(lines, "\n"))
			record, err = daemon.PrepareForEvaluation(context.Background(), factualSettings(), root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range record.Candidates {
				if strings.Contains(value.Message, fixture.want) {
					t.Fatalf("test from another module supported a claim: %q", value.Message)
				}
			}
		})
	}
}
