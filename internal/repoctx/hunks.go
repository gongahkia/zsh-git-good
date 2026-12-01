package repoctx

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Hunk is a complete block from a bounded, redacted unified patch.
type Hunk struct {
	Path     string
	Header   string
	OldStart int
	NewStart int
	Lines    []string
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// Hunks omits incomplete blocks and paths whose literal header is unavailable.
func Hunks(patch string) []Hunk {
	var result []Hunk
	var hunk Hunk
	var file string
	var oldLeft, newLeft int
	var invalid bool
	flush := func() {
		if hunk.Path != "" && oldLeft == 0 && newLeft == 0 && !invalid {
			result = append(result, hunk)
		}
		hunk, invalid = Hunk{}, false
	}
	// A Git diff ends with a newline even for files lacking one. A capped
	// read can end mid-line, which cannot complete its hunk.
	for _, line := range strings.SplitAfter(patch, "\n") {
		if !strings.HasSuffix(line, "\n") {
			break
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			file = ""
		case strings.HasPrefix(line, "@@ "):
			flush()
			if span := hunkHeader.FindStringSubmatch(line); span != nil {
				oldStart, oldErr := strconv.Atoi(span[1])
				newStart, newErr := strconv.Atoi(span[3])
				if oldErr != nil || newErr != nil {
					continue
				}
				oldLeft, newLeft = hunkCount(span[2]), hunkCount(span[4])
				hunk = Hunk{Path: file, Header: line, OldStart: oldStart, NewStart: newStart}
			}
		case hunk.Path == "" && strings.HasPrefix(line, "+++ b/"):
			file = strings.TrimPrefix(line, "+++ b/")
		case hunk.Path != "":
			if line == "" {
				invalid = true
				continue
			}
			switch line[0] {
			case ' ':
				oldLeft--
				newLeft--
			case '-':
				oldLeft--
			case '+':
				newLeft--
			case '\\':
				invalid = invalid || line != `\ No newline at end of file`
			default:
				invalid = true
			}
			hunk.Lines = append(hunk.Lines, line)
		}
	}
	// The partial last line, if present, is part of the current hunk.
	if strings.HasSuffix(patch, "\n") {
		flush()
	}
	return result
}

func hunkCount(raw string) int {
	if raw == "" {
		return 1
	}
	count, err := strconv.Atoi(raw)
	if err != nil {
		return -1
	}
	return count
}

const maxLocalHunks = 96

type localHunk struct {
	Evidence
	text, compact, related string
	test                   bool
	terms                  map[string]bool
	calls                  []string
	bytes                  int
}

var (
	localTestPath    = regexp.MustCompile(`(^|/)(tests?|__tests__)/|(^|/)test_|_test\.|\.test\.|\.spec\.`)
	localWord        = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{3,}`)
	localDeclaration = regexp.MustCompile(`^(?:(?:export|default|async)[ \t]+)*(?:function|func|def)[ \t]+([A-Za-z_]\w*)[ \t]*\(`)
	localCall        = regexp.MustCompile(`(?:^|[^\w.])([A-Za-z_]\w*)[ \t]*\(`)
)

// CompactEvidence fits complete hunks and their numbered paths within a byte
// budget. A related declaration can take the place of unchanged context.
func CompactEvidence(evidence []Evidence, patch string, budget int) (string, []Evidence) {
	var text strings.Builder
	var entries []Evidence
	positions := make(map[string]int)
	add := func(item Evidence, body string) bool {
		index, known := positions[item.ID]
		if !known {
			index = len(entries)
		}
		row := localRow(item, index, body, known)
		if len(row)+text.Len() > budget {
			return false
		}
		if !known {
			positions[item.ID] = index
			entries = append(entries, item)
		}
		text.WriteString(row)
		return true
	}

	hunks := localHunks(evidence, patch, budget)
	excerpts := make(map[string]bool)
	addHunk := func(hunk localHunk) {
		key := hunk.ID + "\x00" + hunk.related
		if hunk.related != "" && !excerpts[key] {
			if add(hunk.Evidence, hunk.compact+hunk.related) {
				excerpts[key] = true
				return
			}
		}
		add(hunk.Evidence, hunk.text)
	}
	source, test := localPair(hunks, budget)
	for _, index := range []int{source, test} {
		if index >= 0 {
			addHunk(hunks[index])
		}
	}
	for i, hunk := range hunks {
		if i != source && i != test {
			addHunk(hunk)
		}
	}
	if len(entries) == 0 {
		ordered := append([]Evidence(nil), evidence...)
		sort.SliceStable(ordered, func(i, j int) bool { return relevance(ordered[i].Path) > relevance(ordered[j].Path) })
		for _, item := range ordered {
			if add(item, "") && len(entries) == 3 {
				break
			}
		}
	}
	return text.String(), entries
}

func localRow(item Evidence, index int, hunk string, known bool) string {
	if known {
		return fmt.Sprintf("%d\n%s", index, hunk)
	}
	name, _ := redact(item.Path)
	return fmt.Sprintf("%d %s %q\n%s", index, item.Status, name, hunk)
}

func localHunks(evidence []Evidence, patch string, budget int) []localHunk {
	byPath := make(map[string]Evidence, len(evidence))
	for _, item := range evidence {
		byPath[item.Path] = item
	}
	var result []localHunk
	declarations := make(map[string]map[string]string)
	for _, hunk := range Hunks(patch) {
		item, ok := byPath[hunk.Path]
		if !ok {
			continue
		}
		text := hunk.Header + "\n" + strings.Join(hunk.Lines, "\n") + "\n"
		size := len(localRow(item, 0, text, false))
		test := localTestPath.MatchString(item.Path)
		if !test {
			recordDeclarations(declarations, hunk, size > budget)
		}
		if size > budget || len(result) == maxLocalHunks {
			continue
		}
		terms := make(map[string]bool)
		var calls []string
		for _, line := range hunk.Lines {
			if line[0] != '+' && line[0] != '-' {
				continue
			}
			for _, word := range localWord.FindAllString(line[1:], -1) {
				switch word {
				case "return", "true", "false", "import", "const", "function", "error", "await", "assert", "expect":
				default:
					terms[word] = true
				}
			}
			if !test && line[0] == '+' && localDeclaration.FindStringSubmatch(strings.TrimSpace(line[1:])) == nil {
				for _, match := range localCall.FindAllStringSubmatch(line[1:], -1) {
					calls = append(calls, match[1])
				}
			}
		}
		compact := ""
		if len(calls) > 0 {
			compact = changedLines(hunk)
		}
		result = append(result, localHunk{Evidence: item, text: text, compact: compact, test: test, terms: terms, calls: calls, bytes: size})
	}
	for i := range result {
		hunk := &result[i]
		for _, call := range hunk.calls {
			excerpt := declarations[hunk.Path][call]
			if excerpt == "" {
				continue
			}
			size := len(localRow(hunk.Evidence, 0, hunk.compact+excerpt, false))
			if size <= budget {
				hunk.related = excerpt
				hunk.bytes = size
				break
			}
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.test != b.test {
			return !a.test
		}
		if relevance(a.Path) != relevance(b.Path) {
			return relevance(a.Path) > relevance(b.Path)
		}
		return min(len(a.terms), 16) > min(len(b.terms), 16)
	})
	return result
}

func changedLines(hunk Hunk) string {
	_, scope, _ := strings.Cut(strings.TrimPrefix(hunk.Header, "@@ "), " @@")
	var text strings.Builder
	if scope = strings.TrimSpace(scope); scope != "" {
		text.WriteString("@@ " + scope + "\n")
	}
	changed, skipped := false, false
	for _, line := range hunk.Lines {
		switch line[0] {
		case '+', '-':
			if skipped {
				text.WriteString("...\n")
			}
			text.WriteString(line + "\n")
			changed, skipped = true, false
		case ' ':
			skipped = changed
		}
	}
	return text.String()
}

func recordDeclarations(declarations map[string]map[string]string, hunk Hunk, oversized bool) {
	for i, line := range hunk.Lines {
		if line[0] != '+' {
			continue
		}
		match := localDeclaration.FindStringSubmatch(strings.TrimSpace(line[1:]))
		if match == nil {
			continue
		}
		byName := declarations[hunk.Path]
		if byName == nil {
			byName = make(map[string]string)
			declarations[hunk.Path] = byName
		}
		name := match[1]
		_, duplicate := byName[name]
		byName[name] = ""
		if !oversized || duplicate || len(line) > 120 {
			continue
		}
		var excerpt strings.Builder
		excerpt.WriteString("related added lines:\n" + line + "\n")
		for _, next := range hunk.Lines[i+1 : min(i+3, len(hunk.Lines))] {
			if next[0] != '+' || len(next) > 120 {
				break
			}
			excerpt.WriteString(next + "\n")
		}
		byName[name] = excerpt.String()
	}
}

func localPair(hunks []localHunk, budget int) (int, int) {
	frequency := make(map[string]int)
	for _, hunk := range hunks {
		for word := range hunk.terms {
			frequency[word]++
		}
	}
	source, test, best := -1, -1, 1
	for i, change := range hunks {
		if change.test || relevance(change.Path) <= 20 {
			continue
		}
		for j, check := range hunks {
			if !check.test || change.bytes+check.bytes > budget {
				continue
			}
			score := 0
			for term := range change.terms {
				if check.terms[term] && frequency[term] <= 4 {
					score++
				}
			}
			if localStem(change.Path) == localStem(check.Path) {
				score += 6
			}
			if score > best {
				source, test, best = i, j, score
			}
		}
	}
	return source, test
}

func localStem(file string) string {
	base := path.Base(file)
	base = strings.TrimSuffix(base, path.Ext(base))
	base = strings.TrimPrefix(base, "test_")
	for _, suffix := range []string{"_test", ".test", ".spec"} {
		base = strings.TrimSuffix(base, suffix)
	}
	return base
}
