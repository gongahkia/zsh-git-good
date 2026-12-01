package provider

import (
	"context"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/gongahkia/zsh-git-good/internal/repoctx"
)

var (
	stagedHunk         = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
	guardFunction      = regexp.MustCompile(`^(?:func |def |(?:export )?function )([A-Za-z_]\w*)\(([A-Za-z_]\w*)(?:[ \t:][^,=()]*)?\)`)
	guardExpression    = regexp.MustCompile(`^([A-Za-z_]\w*)\s*(===|==|is|<=|<)\s*(""|''|nil|None|null|0)$`)
	goRejection        = regexp.MustCompile(`^return (?:nil,\s*)?([A-Za-z_]\w*)$`)
	goErrorDeclaration = regexp.MustCompile(`^var\s+([A-Za-z_]\w*)\s*=\s*errors\.New\("[^"\\]+"\)$`)
	typedRejection     = regexp.MustCompile(`^(?:raise |throw new )([A-Za-z_]\w*)\((["'][A-Za-z0-9 _/-]+["'])\);?$`)
)

type guardChanges struct {
	evidence repoctx.Evidence
	added    map[int]string
	removed  []string
	replaced map[int]string
}

type guardFile struct {
	guardChanges
	raw, code []string
}

func (file guardFile) changed(index int) bool {
	text, ok := file.added[index+1]
	return ok && strings.TrimSuffix(text, "\r") == strings.TrimSuffix(file.raw[index], "\r")
}

type guardCondition struct {
	parameter, operator, literal string
}

func (condition guardCondition) label() string {
	switch condition.operator {
	case "<":
		return "negative"
	case "<=":
		return "nonpositive"
	}
	switch condition.literal {
	case "''", "\"\"":
		return "empty"
	case "0":
		return "zero"
	case "None":
		return "None"
	default:
		return condition.literal
	}
}

func (condition guardCondition) matches(argument string) bool {
	if condition.operator == "<" || condition.operator == "<=" {
		number, err := strconv.ParseInt(argument, 10, 64)
		return err == nil && (number < 0 || (number == 0 && condition.operator == "<="))
	}
	if condition.label() == "empty" {
		return argument == `""` || argument == "''"
	}
	return argument == condition.literal
}

type testedGuard struct {
	function           string
	condition          guardCondition
	previous           guardCondition
	errorType, message string
}

func (guard testedGuard) matchesChangedInput(argument string) bool {
	return guard.condition.matches(argument) &&
		(guard.previous.parameter == "" || !guard.previous.matches(argument))
}

// guardCandidate uses only added lines from the bounded patch and corroborating
// code from the exact staged tree. Ambiguous or incomplete pairs stay quiet.
func guardCandidate(ctx context.Context, request Request) Candidate {
	if request.IndexTree == "" || len(request.Evidence) < 2 || !strings.Contains(request.StagedPatch, "+") {
		return Candidate{}
	}
	changes := findGuardChanges(request.StagedPatch, request.Evidence)
	var implementations, tests []guardChanges
	for _, item := range request.Evidence {
		change, ok := changes[item.Path]
		if !ok {
			continue
		}
		isTest := factType(item.Path) == "test"
		for _, text := range change.added {
			line := strings.TrimSpace(text)
			if isTest && isRejectionAssertion(line, path.Ext(item.Path)) {
				tests = append(tests, change)
				break
			}
			if !isTest && parseGuard(line, path.Ext(item.Path)).parameter != "" {
				implementations = append(implementations, change)
				break
			}
		}
	}
	if len(implementations) == 0 || len(tests) == 0 {
		return jsLimitCandidate(ctx, request, changes)
	}

	ctx, cancel := context.WithTimeout(ctx, guardReadTimeout)
	defer cancel()
	files := make(map[string]guardFile)
	load := func(change guardChanges) guardFile {
		name := change.evidence.Path
		if file, ok := files[name]; ok {
			return file
		}
		content := repoctx.StagedText(ctx, request.CWD, request.IndexTree, name)
		file := guardFile{guardChanges: change, raw: strings.Split(content, "\n"), code: guardedCodeLines(content, path.Ext(name))}
		files[name] = file
		return file
	}

	var result Candidate
	var first testedGuard
	for _, implementation := range implementations {
		source := load(implementation)
		for _, guard := range source.rejections() {
			for _, test := range tests {
				if !sameTestProject(source.evidence.Path, test.evidence.Path) ||
					!load(test).exercises(source.evidence.Path, guard) {
					continue
				}
				if len(result.EvidenceIDs) > 0 {
					if first != guard || result.EvidenceIDs[0] != source.evidence.ID {
						return Candidate{}
					}
					continue
				}
				first = guard
				result = Candidate{
					Type: "chore", Scope: factScope(source.evidence.Path),
					Subject:     "reject " + guard.condition.label() + " " + guard.condition.parameter + " in " + guard.function,
					EvidenceIDs: []string{source.evidence.ID, test.evidence.ID},
				}
			}
		}
	}
	if ctx.Err() != nil {
		return Candidate{}
	}
	if len(result.EvidenceIDs) == 0 {
		return jsLimitCandidate(ctx, request, changes)
	}
	return result
}

func findGuardChanges(patch string, evidence []repoctx.Evidence) map[string]guardChanges {
	changed := make(map[string]guardChanges)
	paths := make(map[string]repoctx.Evidence)
	for _, item := range evidence {
		switch path.Ext(item.Path) {
		case ".go", ".py", ".js", ".ts", ".mjs":
			if repoctx.PathClass(item.Path) == "text" {
				paths[item.Path] = item
			}
		}
	}
	var current guardChanges
	index := 0
	removedLine, removedCount, addedCount := "", 0, 0
	for _, line := range strings.Split(patch, "\n") {
		// Only pair a one-for-one replacement in the same edit run.
		if len(line) == 0 || (line[0] != '-' && line[0] != '+') {
			removedLine, removedCount, addedCount = "", 0, 0
		}
		switch {
		case strings.HasPrefix(line, "diff --git "):
			current, index = guardChanges{}, 0
		case strings.HasPrefix(line, "+++ b/") && index == 0:
			if item, ok := paths[strings.TrimPrefix(line, "+++ b/")]; ok {
				current = guardChanges{evidence: item, added: make(map[int]string)}
				if extension := path.Ext(item.Path); extension == ".js" || extension == ".mjs" {
					current.replaced = make(map[int]string)
				}
				changed[item.Path] = current
			}
		case current.evidence.ID == "":
			continue
		case strings.HasPrefix(line, "@@ "):
			index = 0
			if match := stagedHunk.FindStringSubmatch(line); match != nil {
				index, _ = strconv.Atoi(match[1])
			}
		case index > 0 && strings.HasPrefix(line, "+"):
			current.added[index] = line[1:]
			addedCount++
			switch addedCount {
			case 1:
				if removedCount == 1 && current.replaced != nil && strings.Contains(line, ".length") {
					current.replaced[index] = removedLine
				}
			case 2:
				delete(current.replaced, index-1)
			}
			index++
		case index > 0 && strings.HasPrefix(line, "-"):
			removedLine = strings.TrimRight(line[1:], "\r")
			removedCount++
			current.removed = append(current.removed, strings.TrimSpace(removedLine))
			changed[current.evidence.Path] = current
		case index > 0 && strings.HasPrefix(line, " "):
			index++
		}
	}
	return changed
}

func parseGuard(line, extension string) guardCondition {
	if !strings.HasPrefix(line, "if ") {
		return guardCondition{}
	}
	expression := strings.TrimSpace(line[len("if "):])
	switch extension {
	case ".go":
		if !strings.HasSuffix(expression, "{") {
			return guardCondition{}
		}
		expression = strings.TrimSpace(strings.TrimSuffix(expression, "{"))
	case ".py":
		if !strings.HasSuffix(expression, ":") {
			return guardCondition{}
		}
		expression = strings.TrimSpace(strings.TrimSuffix(expression, ":"))
	default:
		if !strings.HasSuffix(expression, "{") || !strings.HasPrefix(expression, "(") {
			return guardCondition{}
		}
		expression = strings.TrimSpace(strings.TrimSuffix(expression, "{"))
		if !strings.HasSuffix(expression, ")") {
			return guardCondition{}
		}
		expression = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(expression, "("), ")"))
	}
	match := guardExpression.FindStringSubmatch(expression)
	if match == nil {
		return guardCondition{}
	}
	condition := guardCondition{match[1], match[2], match[3]}
	switch extension {
	case ".go":
		if condition.operator == "is" || condition.operator == "===" || condition.literal == "None" || condition.literal == "null" || condition.literal == "''" {
			return guardCondition{}
		}
	case ".py":
		if condition.operator == "===" || condition.literal == "nil" || condition.literal == "null" ||
			(condition.operator == "is" && condition.literal != "None") {
			return guardCondition{}
		}
	default:
		if condition.operator == "==" || condition.operator == "is" || condition.literal == "None" || condition.literal == "nil" {
			return guardCondition{}
		}
	}
	if (condition.operator == "<" || condition.operator == "<=") && condition.literal != "0" {
		return guardCondition{}
	}
	if condition.literal == "''" {
		condition.literal = `""`
	}
	return condition
}

func (file guardFile) rejections() []testedGuard {
	extension := path.Ext(file.evidence.Path)
	function, parameter := "", ""
	bodyIndent := -1
	sentinels := make(map[string]bool)
	if extension == ".go" {
		for _, line := range file.code {
			if declaration := goErrorDeclaration.FindStringSubmatch(line); declaration != nil {
				sentinels[declaration[1]] = true
			}
		}
	}
	var guards []testedGuard
	for index, line := range file.code {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		indent := codeIndent(line)
		if indent == 0 {
			function, parameter, bodyIndent = "", "", -1
			if match := guardFunction.FindStringSubmatch(line); match != nil {
				function, parameter = match[1], match[2]
			}
			continue
		}
		if function == "" {
			continue
		}
		if bodyIndent == -1 {
			bodyIndent = indent
		}
		if indent != bodyIndent || index+1 == len(file.code) || !file.changed(index) || codeIndent(file.code[index+1]) <= indent {
			continue
		}
		condition := parseGuard(text, extension)
		if condition.parameter != parameter {
			continue
		}
		var previous guardCondition
		ambiguous := false
		for _, old := range file.removed {
			removed := parseGuard(old, extension)
			if removed.parameter != parameter {
				continue
			}
			if removed == condition || (previous.parameter != "" && previous != removed) {
				ambiguous = true
				break
			}
			previous = removed
		}
		if ambiguous {
			continue
		}
		rejection := strings.TrimSpace(file.code[index+1])
		guard := testedGuard{function: function, condition: condition, previous: previous}
		if extension == ".go" {
			match := goRejection.FindStringSubmatch(rejection)
			if match == nil || !sentinels[match[1]] {
				continue
			}
			guard.errorType = match[1]
		} else {
			prefix := "throw new "
			if extension == ".py" {
				prefix = "raise "
			}
			match := typedRejection.FindStringSubmatch(rejection)
			if !strings.HasPrefix(rejection, prefix) || match == nil {
				continue
			}
			guard.errorType, guard.message = match[1], simpleLiteral(match[2])
			if guard.message == "" {
				continue
			}
		}
		guards = append(guards, guard)
	}
	return guards
}

func codeIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func simpleLiteral(value string) string {
	if len(value) < 2 || (value[0] != '\'' && value[0] != '"') || value[len(value)-1] != value[0] {
		return ""
	}
	return value[1 : len(value)-1]
}
