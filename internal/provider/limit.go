package provider

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/gongahkia/zsh-git-good/internal/repoctx"
)

var (
	jsLimitLine    = regexp.MustCompile(`^if\s*\((.*)\)\s*throw new ([A-Za-z_]\w*)\((["'][A-Za-z0-9 _/-]+["'])\);?$`)
	jsArrayLimit   = regexp.MustCompile(`^([A-Za-z_]\w*)\.([A-Za-z_]\w*)\.length\s*>\s*(0|[1-9][0-9]{0,5})$`)
	jsDispatch     = regexp.MustCompile(`^if\s*\(([A-Za-z_]\w*)\.([A-Za-z_]\w*)\s*===\s*(["'][A-Za-z_]\w*["'])\)\s*\{$`)
	jsAlias        = regexp.MustCompile(`^const ([A-Za-z_]\w*)\s*=\s*([A-Za-z_]\w*)\.([A-Za-z_]\w*);?$`)
	jsField        = regexp.MustCompile(`^[A-Za-z_]\w*$`)
	jsOtherAction  = regexp.MustCompile(`^([A-Za-z_]\w*)\.([A-Za-z_]\w*)\s*===\s*(["'][A-Za-z_]\w*["'])$`)
	jsElementCheck = regexp.MustCompile(`^([A-Za-z_]\w*\.[A-Za-z_]\w*)\.some\(\s*([A-Za-z_]\w*)\s*=>\s*typeof\s+([A-Za-z_]\w*)\s*!==\s*(["']string["'])\s*\|\|\s*!/(\^\[[A-Za-z0-9_-]+\](?:\[[A-Za-z0-9_-]+\]\{[0-9]{1,3},[0-9]{1,3}\})?\$)/\.test\(\s*([A-Za-z_]\w*)\s*\)\s*\)$`)
)

type jsLimit struct {
	function, field, selector, tag string
	otherKey, otherValue           string
	errorType, message             string
	old, max                       int
	element                        *regexp.Regexp
}

func jsLimitCandidate(ctx context.Context, request Request, changes map[string]guardChanges) Candidate {
	if !strings.Contains(request.StagedPatch, ".length") || !strings.Contains(request.StagedPatch, "assert.throws(") {
		return Candidate{}
	}
	var sources, tests []guardChanges
	for _, item := range request.Evidence {
		extension := path.Ext(item.Path)
		change, ok := changes[item.Path]
		if !ok || (extension != ".js" && extension != ".mjs") {
			continue
		}
		if factType(item.Path) == "test" {
			for _, line := range change.added {
				if strings.Contains(line, "assert.throws(") {
					tests = append(tests, change)
					break
				}
			}
		} else if len(change.replaced) != 0 {
			for index := range change.replaced {
				if strings.Contains(change.added[index], ".length") &&
					jsLimitLine.MatchString(strings.TrimSpace(change.added[index])) {
					sources = append(sources, change)
					break
				}
			}
		}
	}
	if len(sources) == 0 || len(tests) == 0 {
		return Candidate{}
	}

	ctx, cancel := context.WithTimeout(ctx, guardReadTimeout)
	defer cancel()
	files := make(map[string]guardFile)
	read := func(change guardChanges) guardFile {
		name := change.evidence.Path
		if file, ok := files[name]; ok {
			return file
		}
		content := repoctx.StagedText(ctx, request.CWD, request.IndexTree, name)
		file := guardFile{guardChanges: change, raw: strings.Split(content, "\n"),
			code: guardedLines(content, path.Ext(name), true)}
		files[name] = file
		return file
	}
	var result Candidate
	firstFunction := ""
	for _, source := range sources {
		for _, limit := range read(source).jsLimits() {
			for _, test := range tests {
				if !sameTestProject(source.evidence.Path, test.evidence.Path) ||
					!read(test).jsExercisesLimit(source.evidence.Path, limit) {
					continue
				}
				label := limit.field
				if limit.tag != "" {
					label = limit.tag + "." + label
				}
				subject := fmt.Sprintf("cap %s at %d", label, limit.max)
				if len(result.EvidenceIDs) != 0 {
					if result.Subject != subject || result.EvidenceIDs[0] != source.evidence.ID || firstFunction != limit.function {
						return Candidate{}
					}
					continue
				}
				result = Candidate{Type: "chore", Scope: factScope(source.evidence.Path), Subject: subject,
					EvidenceIDs: []string{source.evidence.ID, test.evidence.ID}, EvidencePriority: 4}
				firstFunction = limit.function
			}
		}
	}
	if ctx.Err() != nil {
		return Candidate{}
	}
	return result
}

func (file guardFile) jsLimits() []jsLimit {
	var limits []jsLimit
	var function, argument, selector, tag, alias string
	bodyIndent, aliasIndent := 0, 0
	for index, line := range file.code {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		indent := codeIndent(line)
		if indent == 0 {
			function, argument, bodyIndent = "", "", 0
			if match := guardFunction.FindStringSubmatch(text); match != nil && !file.changed(index) &&
				strings.TrimSpace(text[len(match[0]):]) == "{" {
				function, argument = match[1], match[2]
			}
			continue
		}
		if function == "" {
			continue
		}
		if bodyIndent == 0 {
			bodyIndent = indent
		}
		if indent <= bodyIndent {
			selector, tag, alias, aliasIndent = "", "", "", 0
			if match := jsDispatch.FindStringSubmatch(text); indent == bodyIndent && match != nil && match[1] == argument && !file.changed(index) {
				selector, tag = match[2], simpleLiteral(match[3])
			}
		}
		if tag != "" && alias == "" && indent > bodyIndent {
			if match := jsAlias.FindStringSubmatch(text); match != nil && match[2] == argument && match[3] == tag && !file.changed(index) {
				alias, aliasIndent = match[1], indent
			} else {
				selector, tag = "", ""
			}
		}
		old, replaced := file.replaced[index+1]
		if !replaced || !file.changed(index) {
			continue
		}
		root, target := argument, jsLimit{function: function}
		if indent != bodyIndent {
			if alias == "" || indent != aliasIndent {
				continue
			}
			root, target.selector, target.tag = alias, selector, tag
		}
		if limit, ok := parseJSLimit(root, strings.TrimSpace(old), text, target); ok &&
			file.onlyLengthCheck(index, root+"."+limit.field+".length") {
			limits = append(limits, limit)
		}
	}
	return limits
}

func (file guardFile) onlyLengthCheck(index int, length string) bool {
	// An adjacent guard on the same field can already reject the witness.
	for _, direction := range []int{-1, 1} {
		for other := index + direction; other >= 0 && other < len(file.code); other += direction {
			line := file.code[other]
			if line == "" {
				continue
			}
			if codeIndent(line) == 0 {
				break
			}
			if strings.Contains(line, length) && strings.HasPrefix(strings.TrimSpace(line), "if") {
				return false
			}
		}
	}
	return true
}

func parseJSLimit(root, oldLine, line string, limit jsLimit) (jsLimit, bool) {
	match, old := jsLimitLine.FindStringSubmatch(line), jsLimitLine.FindStringSubmatch(oldLine)
	if match == nil || old == nil || match[2] != old[2] || match[3] != old[3] {
		return limit, false
	}
	condition := match[1]
	if choices := splitJS(condition, "?"); len(choices) == 2 {
		selector := jsOtherAction.FindStringSubmatch(choices[0])
		arms := splitJS(choices[1], ":")
		if selector == nil || selector[1] != root || len(arms) != 2 {
			return limit, false
		}
		limit.otherKey, limit.otherValue = selector[2], simpleLiteral(selector[3])
		if limit.otherValue == "" {
			return limit, false
		}
		condition = arms[1]
	}
	terms := splitJS(condition, "||")
	var lengthTerm string
	for _, term := range terms {
		if size := jsArrayLimit.FindStringSubmatch(term); size != nil && size[1] == root {
			if lengthTerm != "" {
				return limit, false
			}
			lengthTerm, limit.field = term, size[2]
			limit.max, _ = strconv.Atoi(size[3])
			// The existing comparison must differ only in its decimal limit.
			prefix := strings.TrimSuffix(term, size[3])
			start := strings.Index(match[1], term)
			if start < 0 || strings.Count(match[1], term) != 1 || !strings.HasPrefix(old[1], match[1][:start]+prefix) ||
				!strings.HasSuffix(old[1], match[1][start+len(term):]) {
				return limit, false
			}
			prior := strings.TrimPrefix(old[1], match[1][:start]+prefix)
			prior = strings.TrimSuffix(prior, match[1][start+len(term):])
			parsed := jsArrayLimit.FindStringSubmatch(prefix + prior)
			if parsed == nil {
				return limit, false
			}
			limit.old, _ = strconv.Atoi(parsed[3])
		}
	}
	if lengthTerm == "" || limit.old <= limit.max {
		return limit, false
	}
	field := root + "." + limit.field
	for _, term := range terms {
		switch term {
		case lengthTerm, "!Array.isArray(" + field + ")", "new Set(" + field + ").size !== " + field + ".length":
			continue
		}
		check := jsElementCheck.FindStringSubmatch(term)
		if check == nil || check[1] != field || check[2] != check[3] || check[2] != check[6] ||
			simpleLiteral(check[4]) != "string" || limit.element != nil {
			return limit, false
		}
		element, err := regexp.Compile(check[5])
		if err != nil {
			return limit, false
		}
		limit.element = element
	}
	limit.errorType, limit.message = match[2], simpleLiteral(match[3])
	return limit, limit.message != ""
}

// splitJS handles delimiters in the small inspected expressions. Unsupported
// quoting or unbalanced groups give the recognizer no evidence.
func splitJS(text, delimiter string) []string {
	var parts []string
	var stack []byte
	var quote byte
	start := 0
	for offset := 0; offset < len(text); offset++ {
		ch := text[offset]
		if quote != 0 {
			if ch == '\\' {
				offset++
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		if len(stack) == 0 && strings.HasPrefix(text[offset:], delimiter) {
			parts = append(parts, strings.TrimSpace(text[start:offset]))
			offset += len(delimiter) - 1
			start = offset + 1
			continue
		}
		switch ch {
		case '"', '\'', 96:
			quote = ch
		case '(':
			stack = append(stack, ')')
		case '[':
			stack = append(stack, ']')
		case '{':
			stack = append(stack, '}')
		case ')', ']', '}':
			if len(stack) == 0 || stack[len(stack)-1] != ch {
				return nil
			}
			stack = stack[:len(stack)-1]
		}
	}
	if quote != 0 || len(stack) != 0 {
		return nil
	}
	return append(parts, strings.TrimSpace(text[start:]))
}
