package provider

import (
	"path"
	"regexp"
	"strings"
	"time"
)

// Verification may read several blobs through Git in a background job.
// The parent generation deadline also applies.
const guardReadTimeout = time.Second

var (
	goTestFunction      = regexp.MustCompile(`^func Test[A-Za-z0-9_]*\(([A-Za-z_]\w*) \*testing\.T\) \{$`)
	goTestCall          = regexp.MustCompile(`^(?:[A-Za-z_]\w*\s*,\s*)?([A-Za-z_]\w*)\s*:?=\s*([A-Za-z_]\w*)\(([^(),]*)\)$`)
	goTestAssertion     = regexp.MustCompile(`^if !errors\.Is\(\s*([A-Za-z_]\w*)\s*,\s*([A-Za-z_]\w*)\s*\) \{$`)
	pythonTest          = regexp.MustCompile(`^def test_[A-Za-z0-9_]+\([^)]*\)(?: -> None)?:$`)
	pythonTestCase      = regexp.MustCompile(`^class [A-Za-z_]\w*\(unittest\.TestCase\):$`)
	pythonTestAssertion = regexp.MustCompile(`^with (?:pytest\.raises\(\s*([A-Za-z_]\w*)\s*,\s*match\s*=|self\.assertRaisesRegex\(\s*([A-Za-z_]\w*)\s*,)\s*(["'][A-Za-z0-9 _/-]+["'])\s*\):$`)
	directCall          = regexp.MustCompile(`^([A-Za-z_]\w*)\(([^(),]*)\)$`)
	pythonImport        = regexp.MustCompile(`^from ([A-Za-z_][A-Za-z0-9_.]*) import ([A-Za-z_]\w*)$`)
	jsTest              = regexp.MustCompile(`^(?:test|it)\(\s*["'][^"']+["']\s*,\s*\(\)\s*=>\s*\{$`)
	jsTestAssertion     = regexp.MustCompile(`^assert\.throws\(\s*\(\)\s*=>\s*([A-Za-z_]\w*)\(([^(),]*)\)\s*,\s*\{\s*name:\s*(["'][A-Za-z_]\w*["'])\s*,\s*message:\s*(["'][A-Za-z0-9 _/-]+["'])\s*\}\s*\);?$`)
	jsImport            = regexp.MustCompile(`^import\s+\{([^{}]+)\}\s+from\s+(["'][^"']+["']);?$`)
	jsAssertionImport   = regexp.MustCompile(`^import assert from (["']node:assert(?:/strict)?["']);?$`)
	jsRunnerImport      = regexp.MustCompile(`^import (?:test|\{\s*(?:test|it)\s*\}) from (["']node:test["']);?$`)
)

func isRejectionAssertion(text, extension string) bool {
	switch extension {
	case ".go":
		return strings.HasPrefix(text, "if !errors.Is(")
	case ".py":
		return strings.HasPrefix(text, "with pytest.raises(") || strings.HasPrefix(text, "with self.assertRaisesRegex(")
	default:
		return strings.HasPrefix(text, "assert.throws(")
	}
}

func sameTestProject(source, test string) bool {
	if path.Ext(source) != path.Ext(test) {
		return false
	}
	if path.Ext(source) == ".go" {
		return path.Dir(source) == path.Dir(test)
	}
	// Common source and test layouts may use different role directories.
	// Keep the rest of the path so siblings in a monorepo stay independent.
	normalize := func(dir string) string {
		parts := strings.Split(dir, "/")
		for index, part := range parts {
			if part == "src" || part == "tests" || part == "test" || part == "__tests__" {
				return path.Join(append(parts[:index:index], parts[index+1:]...)...)
			}
		}
		return dir
	}
	return path.Clean(normalize(path.Dir(source))) == path.Clean(normalize(path.Dir(test)))
}

func (file guardFile) exercises(source string, guard testedGuard) bool {
	switch path.Ext(source) {
	case ".go":
		return file.goExercises(guard)
	case ".py":
		return file.pythonExercises(source, guard)
	default:
		return file.jsExercises(source, guard)
	}
}

func (file guardFile) goExercises(guard testedGuard) bool {
	reporter := ""
	for index, line := range file.code {
		text := strings.TrimSpace(line)
		if codeIndent(line) == 0 && text != "" {
			reporter = ""
			if match := goTestFunction.FindStringSubmatch(text); match != nil {
				reporter = match[1]
			}
		}
		if reporter == "" || index+2 >= len(file.code) {
			continue
		}
		call := goTestCall.FindStringSubmatch(text)
		if call == nil || call[2] != guard.function || !guard.matchesChangedInput(strings.TrimSpace(call[3])) {
			continue
		}
		assertion := goTestAssertion.FindStringSubmatch(strings.TrimSpace(file.code[index+1]))
		if assertion == nil || assertion[1] != call[1] || assertion[2] != guard.errorType ||
			!file.changed(index+1) || codeIndent(file.code[index+1]) != codeIndent(line) ||
			codeIndent(file.code[index+2]) <= codeIndent(line) {
			continue
		}
		failure := strings.TrimSpace(file.code[index+2])
		for _, method := range []string{".Fatal(", ".Fatalf(", ".Error(", ".Errorf("} {
			if strings.HasPrefix(failure, reporter+method) {
				return true
			}
		}
	}
	return false
}

func (file guardFile) pythonExercises(source string, guard testedGuard) bool {
	imported, pytest, unittest := false, false, false
	for _, line := range file.code {
		pytest = pytest || line == "import pytest"
		unittest = unittest || line == "import unittest"
		if match := pythonImport.FindStringSubmatch(line); match != nil && match[2] == guard.function {
			module := strings.ReplaceAll(match[1], ".", "/") + ".py"
			if source == module || strings.HasSuffix(source, "/"+module) {
				imported = true
			}
		}
	}
	if !imported {
		return false
	}
	testIndent := -1
	testCase := false
	for index, line := range file.code {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		indent := codeIndent(line)
		if indent == 0 {
			testCase = unittest && pythonTestCase.MatchString(text)
		}
		if pythonTest.MatchString(text) {
			testIndent = indent
			continue
		}
		if indent <= testIndent {
			testIndent = -1
		}
		if testIndent == -1 || index+1 == len(file.code) || !file.changed(index) ||
			codeIndent(file.code[index+1]) <= indent {
			continue
		}
		assertion := pythonTestAssertion.FindStringSubmatch(text)
		if assertion == nil || (assertion[1] != guard.errorType && assertion[2] != guard.errorType) ||
			simpleLiteral(assertion[3]) != guard.message || (assertion[1] != "" && !pytest) ||
			(assertion[2] != "" && !testCase) {
			continue
		}
		call := directCall.FindStringSubmatch(strings.TrimSpace(file.code[index+1]))
		if call != nil && call[1] == guard.function && guard.matchesChangedInput(strings.TrimSpace(call[2])) {
			return true
		}
	}
	return false
}

func (file guardFile) jsExercises(source string, guard testedGuard) bool {
	if !file.jsGuardImports(source, guard.function) {
		return false
	}
	inTest := false
	for index, line := range file.code {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		if codeIndent(line) == 0 {
			inTest = jsTest.MatchString(line)
			continue
		}
		if !inTest || !file.changed(index) {
			continue
		}
		match := jsTestAssertion.FindStringSubmatch(text)
		if match != nil && match[1] == guard.function && guard.matchesChangedInput(strings.TrimSpace(match[2])) &&
			simpleLiteral(match[3]) == guard.errorType && simpleLiteral(match[4]) == guard.message {
			return true
		}
	}
	return false
}

func (file guardFile) jsGuardImports(source, function string) bool {
	imported, standardAssert, standardTest := false, false, false
	for _, line := range file.code {
		if match := jsAssertionImport.FindStringSubmatch(line); match != nil && simpleLiteral(match[1]) != "" {
			standardAssert = true
		}
		if match := jsRunnerImport.FindStringSubmatch(line); match != nil && simpleLiteral(match[1]) != "" {
			standardTest = true
		}
		if match := jsImport.FindStringSubmatch(line); match != nil {
			module := simpleLiteral(match[2])
			if !strings.HasPrefix(module, ".") || path.Clean(path.Join(path.Dir(file.evidence.Path), module)) != source {
				continue
			}
			for _, name := range strings.Split(match[1], ",") {
				imported = imported || strings.TrimSpace(name) == function
			}
		}
	}
	return imported && standardAssert && standardTest
}

// guardedCodeLines keeps the staged line numbers while declining lines inside
// comments, raw strings, and docstrings. Ordinary quoted literals remain visible
// so the recognizers can compare the rejection and assertion.
func guardedCodeLines(content, extension string) []string {
	return guardedLines(content, extension, false)
}

func guardedLines(content, extension string, arrayTemplates bool) []string {
	lines := strings.Split(content, "\n")
	end := ""
	for index, line := range lines {
		lines[index] = ""
		if end != "" {
			if strings.Contains(line, end) && (!arrayTemplates || end != "\x60" || jsTemplateCloses(line)) {
				end = ""
			}
			continue
		}
		line = strings.TrimRight(line, " \t\r")
		skipped := false
		for offset := 0; offset < len(line); offset++ {
			rest := line[offset:]
			block := ""
			switch {
			case extension == ".py" && (strings.HasPrefix(rest, `"""`) || strings.HasPrefix(rest, "'''")):
				block, end = rest[:3], rest[:3]
			case extension != ".py" && strings.HasPrefix(rest, "/*"):
				block, end = "/*", "*/"
			case arrayTemplates && rest[0] == 96:
				if span := jsArrayTemplate.FindStringIndex(rest); span != nil {
					offset += span[1] - 1
					continue
				}
				skipped = true
				if !jsTemplateCloses(rest[1:]) {
					end = "\x60"
				}
				offset = len(line)
			case extension != ".py" && rest[0] == 96:
				block, end = rest[:1], rest[:1]
			case extension == ".py" && rest[0] == '#', extension != ".py" && strings.HasPrefix(rest, "//"):
				line = strings.TrimRight(line[:offset], " \t")
			case rest[0] == '\'' || rest[0] == '"':
				quote := rest[0]
				offset++
				for offset < len(line) && line[offset] != quote {
					if line[offset] == '\\' {
						offset++
					}
					offset++
				}
				if offset >= len(line) {
					end = string(quote)
					skipped = true
				}
			}
			if block != "" {
				skipped = true
				if strings.Contains(rest[len(block):], end) {
					end = ""
				}
				break
			}
		}
		if !skipped {
			lines[index] = line
		}
	}
	return lines
}

func jsTemplateCloses(text string) bool {
	for index := 0; index < len(text); index++ {
		switch text[index] {
		case '\\':
			index++
		case 96:
			return true
		}
	}
	return false
}
