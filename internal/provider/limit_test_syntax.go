package provider

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	jsLimitAssert   = regexp.MustCompile(`^assert\.throws\(\s*\(\)\s*=>\s*([A-Za-z_]\w*)\((.*)\)\s*,\s*\{\s*name:\s*(["'][A-Za-z_]\w*["'])\s*,\s*message:\s*(["'][A-Za-z0-9 _/-]+["'])\s*\}\s*\);?$`)
	jsLimitTable    = regexp.MustCompile(`^for\s*\(\s*const\s+([A-Za-z_]\w*)\s+of\s+\[(.*)\]\s*\)\s*assert\.throws\(\s*\(\)\s*=>\s*([A-Za-z_]\w*)\((.*)\)\s*\);?$`)
	jsLimitBase     = regexp.MustCompile(`^const\s+([A-Za-z_]\w*)\s*=\s*(\{.*\});?$`)
	jsLimitAccepts  = regexp.MustCompile(`^assert\.equal\(\s*([A-Za-z_]\w*)\((.*)\)(?:\.[A-Za-z_]\w*)?\s*,\s*(?:[0-9]+|true)\s*\);?$`)
	jsArrayFrom     = regexp.MustCompile(`^Array\.from\(\s*\{\s*length:\s*(0|[1-9][0-9]{0,2})\s*\}\s*,\s*\(\s*[A-Za-z_]\w*\s*,\s*([A-Za-z_]\w*)\s*\)\s*=>\s*(.*)\)$`)
	jsArrayTemplate = regexp.MustCompile("^\x60([A-Za-z0-9_-]*)\\$\\{([A-Za-z_]\\w*)\\}\\x60")
	jsArrayConcat   = regexp.MustCompile(`^(["'][A-Za-z0-9_-]*["'])\s*\+\s*([A-Za-z_]\w*)$`)
	jsArrayValue    = regexp.MustCompile(`^[A-Za-z0-9 _/-]+$`)
)

func (file guardFile) jsExercisesLimit(source string, limit jsLimit) bool {
	if !file.jsGuardImports(source, limit.function) {
		return false
	}
	inTest, bodyIndent, statements := false, 0, 0
	for index, line := range file.code {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		indent := codeIndent(line)
		if indent == 0 {
			inTest, bodyIndent, statements = jsTest.MatchString(line), 0, 0
			continue
		}
		if !inTest {
			continue
		}
		if bodyIndent == 0 {
			bodyIndent = indent
		}
		statements++
		if indent != bodyIndent || !file.changed(index) {
			continue
		}
		if statements == 1 && limit.directWitness(text) && !limit.hasPreviousWitness(file.removed, false) {
			return true
		}
		if statements == 3 && index >= 2 && codeIndent(file.code[index-1]) == indent && codeIndent(file.code[index-2]) == indent &&
			limit.tableWitness(text, file.code[index-1], file.code[index-2]) &&
			!limit.hasPreviousWitness(file.removed, true) {
			return true
		}
	}
	return false
}

func (limit jsLimit) directWitness(assertion string) bool {
	match := jsLimitAssert.FindStringSubmatch(assertion)
	if match == nil || match[1] != limit.function || simpleLiteral(match[3]) != limit.errorType || simpleLiteral(match[4]) != limit.message {
		return false
	}
	fields, ok := limit.input(match[2])
	if !ok {
		return false
	}
	values := jsProperties(fields)
	return limit.inBoundedArm(values) && limit.newlyRejected(values[limit.field])
}

func (limit jsLimit) tableWitness(assertion, accepts, setup string) bool {
	table := jsLimitTable.FindStringSubmatch(assertion)
	base := jsLimitBase.FindStringSubmatch(strings.TrimSpace(setup))
	happy := jsLimitAccepts.FindStringSubmatch(strings.TrimSpace(accepts))
	if table == nil || base == nil || happy == nil || table[3] != limit.function || happy[1] != limit.function {
		return false
	}
	testInput, testOK := limit.input(table[4])
	acceptedInput, acceptedOK := limit.input(happy[2])
	if !testOK || !acceptedOK || acceptedInput != base[1] {
		return false
	}
	object, ok := jsInterior(testInput, '{', '}')
	spreads := splitJS(object, ",")
	if !ok || len(spreads) != 2 || spreads[0] != "..."+base[1] || spreads[1] != "..."+table[1] {
		return false
	}
	values := jsProperties(base[2])
	size := limit.arraySize(values[limit.field])
	return limit.inBoundedArm(values) && size >= 0 && size <= limit.max && limit.changedRow(table[2])
}

func (limit jsLimit) hasPreviousWitness(removed []string, table bool) bool {
	for _, line := range removed {
		if !table && limit.directWitness(line) {
			return true
		}
		if match := jsLimitTable.FindStringSubmatch(line); table && match != nil && match[3] == limit.function && limit.changedRow(match[2]) {
			return true
		}
	}
	return false
}

func (limit jsLimit) input(argument string) (string, bool) {
	argument = strings.TrimSpace(argument)
	if limit.tag == "" {
		return argument, true
	}
	fields := jsProperties(argument)
	if len(fields) != 2 || simpleLiteral(fields[limit.selector]) != limit.tag {
		return "", false
	}
	return fields[limit.tag], fields[limit.tag] != ""
}

func (limit jsLimit) inBoundedArm(fields map[string]string) bool {
	if len(fields) == 0 {
		return false
	}
	if limit.otherKey == "" {
		return true
	}
	value := simpleLiteral(fields[limit.otherKey])
	return value != "" && value != limit.otherValue
}

func (limit jsLimit) changedRow(table string) bool {
	for _, row := range splitJS(table, ",") {
		values := jsProperties(row)
		if len(values) == 1 && limit.newlyRejected(values[limit.field]) {
			return true
		}
	}
	return false
}

func (limit jsLimit) newlyRejected(expression string) bool {
	size := limit.arraySize(expression)
	return size > limit.max && size <= limit.old
}

func (limit jsLimit) arraySize(expression string) int {
	if array, ok := jsInterior(expression, '[', ']'); ok {
		if strings.TrimSpace(array) == "" {
			return 0
		}
		items := splitJS(array, ",")
		if items == nil {
			return -1
		}
		seen := make(map[string]bool, len(items))
		for _, item := range items {
			value := simpleLiteral(item)
			if !jsArrayValue.MatchString(value) || seen[value] || !limit.validElement(value) {
				return -1
			}
			seen[value] = true
		}
		return len(items)
	}
	generated := jsArrayFrom.FindStringSubmatch(expression)
	if generated == nil {
		return -1
	}
	item := strings.TrimSpace(generated[3])
	var prefix string
	switch {
	case strings.HasPrefix(item, "\x60"):
		template := jsArrayTemplate.FindStringSubmatch(item)
		if template == nil || template[0] != item || template[2] != generated[2] {
			return -1
		}
		prefix = template[1]
	default:
		concat := jsArrayConcat.FindStringSubmatch(item)
		if concat == nil || concat[2] != generated[2] || concat[1][0] != concat[1][len(concat[1])-1] {
			return -1
		}
		prefix = concat[1][1 : len(concat[1])-1]
	}
	size, _ := strconv.Atoi(generated[1])
	for index := 0; index < size; index++ {
		if !limit.validElement(prefix + strconv.Itoa(index)) {
			return -1
		}
	}
	return size
}

func (limit jsLimit) validElement(value string) bool {
	return limit.element == nil || limit.element.MatchString(value)
}

func jsProperties(text string) map[string]string {
	object, ok := jsInterior(text, '{', '}')
	if !ok {
		return nil
	}
	fields := make(map[string]string)
	for _, property := range splitJS(object, ",") {
		key, value, found := strings.Cut(property, ":")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !found || !jsField.MatchString(key) || value == "" || fields[key] != "" {
			return nil
		}
		fields[key] = value
	}
	return fields
}

func jsInterior(text string, left, right byte) (string, bool) {
	if len(text) < 2 || text[0] != left || text[len(text)-1] != right {
		return "", false
	}
	return text[1 : len(text)-1], true
}
