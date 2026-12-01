package repoctx

import (
	"strings"
	"testing"
)

func TestCompactEvidencePairsWholeImplementationAndTestHunks(t *testing.T) {
	implementation := "@@ -8 +8 @@\n-return lookup(oldKey)\n+return lookup(newKey)\n"
	test := "@@ -10,0 +11 @@\n+assert.equal(lookup(newKey), expected)\n"
	patch := "diff --git a/src/a.go b/src/a.go\n+++ b/src/a.go\n@@ -1 +1 @@\n-oldNoise\n+newNoise\n" +
		"diff --git a/src/cache.js b/src/cache.js\n+++ b/src/cache.js\n" + implementation +
		"diff --git a/test/cache.test.js b/test/cache.test.js\n+++ b/test/cache.test.js\n" + test +
		"diff --git a/z.go b/z.go\n+++ b/z.go\n@@ -1,1 +1,2 @@\n-old\n+TRUNCATED"
	evidence := []Evidence{
		{ID: "change:0", Path: "src/a.go", Status: "M"},
		{ID: "change:1", Path: "src/cache.js", Status: "M"},
		{ID: "change:2", Path: "test/cache.test.js", Status: "M"},
		{ID: "change:3", Path: "z.go", Status: "M"},
	}
	budget := len(localRow(evidence[1], 0, implementation, false)) + len(localRow(evidence[2], 1, test, false))
	content, chosen := CompactEvidence(evidence, patch, budget)
	if len(content) > budget || !strings.Contains(content, implementation) || !strings.Contains(content, test) ||
		strings.Contains(content, "TRUNCATED") || len(chosen) != 2 || chosen[0] != evidence[1] || chosen[1] != evidence[2] {
		t.Fatalf("context=%q chosen=%+v budget=%d", content, chosen, budget)
	}
}

func TestHunksKeepsNoNewlineMarkerAndDropsIncompleteBlock(t *testing.T) {
	patch := "diff --git a/example b/example\n+++ b/example\n" +
		"@@ -2 +2 @@\n-old\n+new\n\\ No newline at end of file\n" +
		"@@ -5,2 +5,2 @@\n-old\n+incomplete\n"
	hunks := Hunks(patch)
	if len(hunks) != 1 || hunks[0].OldStart != 2 || hunks[0].NewStart != 2 || len(hunks[0].Lines) != 3 {
		t.Fatalf("hunks=%+v", hunks)
	}
}

func TestCompactEvidenceRetainsRelatedAddedImplementation(t *testing.T) {
	patch := "diff --git a/src/schedule.js b/src/schedule.js\n+++ b/src/schedule.js\n" +
		"@@ -3,0 +4,6 @@\n+function nextWindow(queue) {\n+  const open = queue.firstAvailable();\n" +
		"+  return open || " + strings.Repeat("opaqueFallback", 40) + ";\n+}\n+\n+// end\n" +
		"@@ -30,3 +36,3 @@ function choose(queue) {\n unchangedContext();\n" +
		"-  return previousWindow(queue);\n+  return nextWindow(queue);\n }\n" +
		"diff --git a/test/schedule.test.js b/test/schedule.test.js\n+++ b/test/schedule.test.js\n" +
		"@@ -10 +10 @@\n-assert.equal(choose(queue), closed);\n+assert.equal(choose(queue), open);\n"
	evidence := []Evidence{
		{ID: "change:2", Path: "src/schedule.js", Status: "M"},
		{ID: "change:7", Path: "test/schedule.test.js", Status: "M"},
	}
	const budget = 430
	content, chosen := CompactEvidence(evidence, patch, budget)
	for _, part := range []string{"-  return previousWindow(queue);", "+  return nextWindow(queue);",
		"function nextWindow(queue)", "queue.firstAvailable()", "assert.equal(choose(queue), open)"} {
		if !strings.Contains(content, part) {
			t.Fatalf("missing %q in %q", part, content)
		}
	}
	if len(content) > budget || len(chosen) != 2 || chosen[0] != evidence[0] ||
		strings.Contains(content, "unchangedContext") || strings.Contains(content, "opaqueFallback") {
		t.Fatalf("context=%q chosen=%+v budget=%d", content, chosen, budget)
	}

	unrelated := strings.Replace(patch, "+  return nextWindow(queue);", "+  return cachedWindow(queue);", 1)
	content, _ = CompactEvidence(evidence, unrelated, budget)
	if strings.Contains(content, "function nextWindow") || !strings.Contains(content, "unchangedContext") {
		t.Fatalf("irrelevant declaration replaced complete hunk: %q", content)
	}
}
