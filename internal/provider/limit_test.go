package provider_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gongahkia/zsh-git-good/internal/daemon"
)

func TestStagedArrayLimitCandidate(t *testing.T) {
	const source = `export function validate(packet) {
  if (packet.kind === "dispatch") {
    const task = packet.dispatch;
    if (!task || typeof task !== "object") throw new Error("Invalid task");
    if (task.mode === "inspect" ? task.labels !== undefined : !Array.isArray(task.labels) || task.labels.length > 8 || new Set(task.labels).size !== task.labels.length || task.labels.some(label => typeof label !== "string" || !/^[a-z][a-z0-9-]{0,20}$/.test(label))) throw new Error("Invalid labels");
  }
  return {version: 1};
}
`
	const preamble = `import assert from "node:assert/strict";
import { test } from "node:test";
import { validate } from "../src/dispatch.mjs";

test("dispatch labels", () => {
  const task = {mode: "start", labels: ["first"]};
  assert.equal(validate({kind: "dispatch", dispatch: task}).version, 1);
`
	const row = `{labels: Array.from({length: 5}, (_, i) => "label-" + i)}`
	const others = `{labels: ["bad", "bad"]}, {mode: "inspect"}`
	assertion := func(row string) string {
		return preamble + "  for (const invalid of [" + row + ", " + others + `]) assert.throws(() => validate({kind: "dispatch", dispatch: {...task, ...invalid}}));
});
`
	}
	const want = "chore(app): cap dispatch.labels at 4"
	for _, tc := range []struct {
		name, next, beforeTest, nextTest string
		match, unstaged                  bool
	}{
		{"independent mixed diff", "", "", assertion(row), true, false},
		{"old limit already rejects", "", "", assertion(strings.Replace(row, "length: 5", "length: 9", 1)), false, false},
		{"new limit still accepts", "", "", assertion(strings.Replace(row, "length: 5", "length: 4", 1)), false, false},
		{"duplicates are already invalid", "", "", assertion(`{labels: ["x", "x", "x", "x", "x"]}`), false, false},
		{"other validation rejects the values", "", "", assertion(strings.Replace(row, "label-", "BAD-", 1)), false, false},
		{"wrong route", "", "", strings.ReplaceAll(assertion(row), `kind: "dispatch"`, `kind: "preview"`), false, false},
		{"same witness predates patch", "", assertion(row), strings.Replace(assertion(row), `mode: "inspect"`, `mode: "unknown"`, 1), false, false},
		{"changed test uses a constant mapper", "", "", assertion(strings.Replace(row, `"label-" + i`, `"label"`, 1)), false, false},
		{"unstaged test", "", "", assertion(row), false, true},
		{"comparison nested in conjunction", strings.Replace(source, "task.labels.length > 8", "task.labels.length > 4 && task.mode === 'locked'", 1), "", assertion(row), false, false},
		{"formatting only", strings.Replace(source, "labels.length > 8", "labels.length >  8", 1), "", assertion(row), false, false},
		{"assertion in template fixture", "", "", "const example = `\n" + assertion(row) + "`;\n", false, false},
		{"escaped template delimiter", "", "", "const example = `\n ignore \\`\n" + assertion(row) + "`;\n", false, false},
		{"wrong module", "", "", strings.Replace(assertion(row), "src/dispatch.mjs", "src/other.mjs", 1), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := tc.next
			if next == "" {
				next = strings.Replace(source, "labels.length > 8", "labels.length > 4", 1)
			}
			checkArrayLimitCandidate(t, source, next, tc.beforeTest, tc.nextTest, tc.unstaged, tc.match, want)
		})
	}
	t.Run("another length check already rejects the witness", func(t *testing.T) {
		before := strings.Replace(source, "    if (task.mode", "    if (task.labels.length > 3) throw new Error(\"Invalid labels\");\n    if (task.mode", 1)
		after := strings.Replace(before, "labels.length > 8", "labels.length > 4", 1)
		checkArrayLimitCandidate(t, before, after, "", assertion(row), false, false, want)
	})
	t.Run("dispatch changes alongside the limit", func(t *testing.T) {
		before := strings.Replace(source, "packet.kind === \"dispatch\"", "packet.kind === \"inspect\"", 1)
		after := strings.Replace(source, "labels.length > 8", "labels.length > 4", 1)
		checkArrayLimitCandidate(t, before, after, "", assertion(row), false, false, want)
	})
}

func TestStagedArrayLimitWithDirectAssertion(t *testing.T) {
	const before = `export function validate(options) {
  if (options.colors.length > 9) throw new RangeError("Too many colors");
  return options;
}
`
	const assertion = `import assert from "node:assert/strict";
import test from "node:test";
import { validate } from "../src/dispatch.mjs";
test("limits palette colors", () => {
  assert.throws(() => validate({ colors: ["red", "green", "blue", "teal"] }), { name: "RangeError", message: "Too many colors" });
});
`
	after := strings.Replace(before, "> 9", "> 3", 1)
	const want = "chore(app): cap colors at 3"
	checkArrayLimitCandidate(t, before, after, "", assertion, false, true, want)
	checkArrayLimitCandidate(t, before, after, "", strings.Replace(assertion, "Too many colors", "Wrong colors", 1), false, false, want)
	checkArrayLimitCandidate(t, before, after, "", strings.Replace(assertion, "  assert.throws", "  const validate = () => { throw new RangeError(\"Too many colors\"); };\n  assert.throws", 1), false, false, want)
}

func checkArrayLimitCandidate(t *testing.T, before, after, beforeTest, afterTest string, unstaged, match bool, want string) {
	t.Helper()
	root := t.TempDir()
	factGit(t, root, "init", "-q", "-b", "main")
	factGit(t, root, "config", "user.name", "Test")
	factGit(t, root, "config", "user.email", "test@example.invalid")
	write := func(name, content string, stage bool) {
		t.Helper()
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if stage {
			factGit(t, root, "add", name)
		}
	}
	const source, testFile = "app/src/dispatch.mjs", "app/tests/dispatch.test.mjs"
	write(source, before, true)
	write("ui/dispatch.ts", "export const selection = 0;\n", true)
	if beforeTest != "" {
		write(testFile, beforeTest, true)
	}
	factGit(t, root, "commit", "-qm", "chore: start application")
	write(source, after, true)
	write("ui/dispatch.ts", "export const selection = 1;\n", true)
	write(testFile, afterTest, !unstaged)
	// The working tree need not reflect the committed/staged implementation.
	write(source, before, false)
	record, err := daemon.PrepareForEvaluation(context.Background(), factualSettings(), root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if match {
		if record.Candidates[0].Message != want || len(record.Grounding[0].EvidenceIDs) != 2 {
			t.Fatalf("primary must identify the verified limit: %+v", record.Candidates)
		}
		return
	}
	for _, value := range record.Candidates {
		if strings.Contains(value.Message, ": cap ") {
			t.Fatalf("unsupported numeric limit: %q", value.Message)
		}
	}
}
