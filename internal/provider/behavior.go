package provider

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/gongahkia/zsh-git-good/internal/repoctx"
)

var defaultLiteral = regexp.MustCompile(`^(?:(export )?(const|let|var)\s+)?([A-Za-z_]\w*)\s*=\s*(true|false|True|False|-?(?:0|[1-9][0-9]{0,7})|"[A-Za-z0-9_/-]+"|'[A-Za-z0-9_/-]+');?$`)
var defaultClaim = regexp.MustCompile(`(?i)\bdefault ([a-z0-9_ ]+?) (?:from ([a-z0-9_/-]+) )?to ([a-z0-9_/-]+)$`)

type defaultChange struct {
	beforeLine, afterLine int
	before, after         string
	value                 literalDefault
}

type literalDefault struct {
	name, before, after   string
	beforeBool, afterBool bool
}

func (value literalDefault) subject() string {
	return "set default " + value.name + " to " + value.after
}

func (value literalDefault) contradicts(subject string) bool {
	parts := defaultClaim.FindStringSubmatch(strings.TrimSpace(subject))
	if parts == nil || !strings.EqualFold(parts[1], value.name) {
		return false
	}
	matches := func(claim, actual string, boolean bool) bool {
		if boolean {
			return strings.EqualFold(claim, actual)
		}
		return claim == actual
	}
	return (parts[2] != "" && !matches(parts[2], value.before, value.beforeBool)) ||
		!matches(parts[3], value.after, value.afterBool)
}

type behaviorFact struct {
	Candidate
	setting literalDefault
}

func (fact behaviorFact) evidenceText() string {
	if fact.setting.name == "" {
		return fact.Subject
	}
	return fmt.Sprintf("default %s: %s -> %s", fact.setting.name, fact.setting.before, fact.setting.after)
}

// behaviorFacts checks statements against the staged tree and its parent.
// Missing, redacted, or ambiguous evidence leaves the path summary available.
func behaviorFacts(ctx context.Context, request Request) ([]behaviorFact, error) {
	if request.Head == "" || request.IndexTree == "" || request.StagedPatch == "" {
		return nil, nil
	}
	patches := make(map[string][]repoctx.Hunk)
	for _, hunk := range repoctx.Hunks(request.StagedPatch) {
		patches[hunk.Path] = append(patches[hunk.Path], hunk)
	}
	ctx, cancel := context.WithTimeout(ctx, guardReadTimeout)
	defer cancel()
	var facts []behaviorFact
	for _, item := range request.Evidence {
		if item.Status != "M" || factType(item.Path) != "chore" {
			continue
		}
		extension := path.Ext(item.Path)
		switch extension {
		case ".go", ".js", ".ts", ".mjs", ".py":
		default:
			continue
		}
		defaults, added := inspectBehaviorHunks(patches[item.Path], extension)
		if len(defaults) == 0 && len(added) == 0 {
			continue
		}
		before := repoctx.StagedText(ctx, request.CWD, request.Head, item.Path)
		after := repoctx.StagedText(ctx, request.CWD, request.IndexTree, item.Path)
		if before == "" || after == "" {
			continue
		}
		addFact := func(subject string, setting literalDefault) {
			facts = append(facts, behaviorFact{
				Candidate: Candidate{Type: "chore", Scope: factScope(item.Path), Subject: subject, EvidenceIDs: []string{item.ID}},
				setting:   setting,
			})
		}
		if len(defaults) > 0 {
			js := extension == ".js" || extension == ".mjs" || extension == ".ts"
			oldCode, nextCode := guardedLines(before, extension, js), guardedLines(after, extension, js)
			for _, change := range defaults {
				if exactLine(oldCode, change.beforeLine, change.before) && exactLine(nextCode, change.afterLine, change.after) {
					addFact(change.value.subject(), change.value)
				}
			}
		}
		if len(added) > 0 {
			for _, subject := range handledErrors(before, after, added) {
				addFact(subject, literalDefault{})
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return facts, nil
}

func inspectBehaviorHunks(hunks []repoctx.Hunk, extension string) ([]defaultChange, map[int]string) {
	var defaults []defaultChange
	added := make(map[int]string)
	hasErrorBranch := false
	for _, hunk := range hunks {
		oldLine, nextLine := hunk.OldStart, hunk.NewStart
		for i, line := range hunk.Lines {
			switch line[0] {
			case '-':
				// Match one replaced declaration between unchanged lines.
				if i+1 < len(hunk.Lines) && hunk.Lines[i+1][0] == '+' &&
					(i == 0 || hunk.Lines[i-1][0] == ' ') &&
					(i+2 == len(hunk.Lines) || hunk.Lines[i+2][0] == ' ') {
					before, after := strings.TrimRight(line[1:], " \t\r"), strings.TrimRight(hunk.Lines[i+1][1:], " \t\r")
					if value, ok := changedDefault(before, after, extension); ok {
						defaults = append(defaults, defaultChange{oldLine, nextLine, before, after, value})
					}
				}
				oldLine++
			case '+':
				if extension == ".go" {
					added[nextLine] = line[1:]
					hasErrorBranch = hasErrorBranch || strings.HasPrefix(strings.TrimSpace(line[1:]), "if errors.Is(")
				}
				nextLine++
			case ' ':
				oldLine++
				nextLine++
			}
		}
	}
	if !hasErrorBranch {
		added = nil
	}
	return defaults, added
}

func changedDefault(before, after, extension string) (literalDefault, bool) {
	old, next := defaultLiteral.FindStringSubmatch(before), defaultLiteral.FindStringSubmatch(after)
	if old == nil || next == nil || old[1] != next[1] || old[2] != next[2] || old[3] != next[3] {
		return literalDefault{}, false
	}
	if (extension == ".py") != (next[2] == "") {
		return literalDefault{}, false
	}
	name := strings.TrimPrefix(next[3], "_")
	if len(name) <= len("default") || !strings.EqualFold(name[:len("default")], "default") {
		return literalDefault{}, false
	}
	name = name[len("default"):]
	if name[0] != '_' && !unicode.IsUpper(rune(name[0])) {
		return literalDefault{}, false
	}
	name = strings.Trim(name, "_")
	var words strings.Builder
	for i, r := range name {
		if r == '_' || (i > 0 && unicode.IsUpper(r) && unicode.IsLower(rune(name[i-1]))) {
			words.WriteByte(' ')
		}
		if r != '_' {
			words.WriteRune(unicode.ToLower(r))
		}
	}
	oldValue, nextValue := strings.Trim(old[4], `"'`), strings.Trim(next[4], `"'`)
	if words.Len() == 0 || oldValue == nextValue {
		return literalDefault{}, false
	}
	boolean := func(raw string) bool {
		return strings.EqualFold(raw, "true") || strings.EqualFold(raw, "false")
	}
	return literalDefault{words.String(), oldValue, nextValue, boolean(old[4]), boolean(next[4])}, true
}

func exactLine(lines []string, index int, text string) bool {
	return index > 0 && index <= len(lines) && strings.TrimRight(lines[index-1], " \t\r") == strings.TrimRight(text, " \t\r")
}

func handledErrors(before, after string, added map[int]string) []string {
	files := token.NewFileSet()
	old, oldErr := parser.ParseFile(files, "parent.go", before, 0)
	next, nextErr := parser.ParseFile(files, "staged.go", after, 0)
	if oldErr != nil || nextErr != nil {
		return nil
	}
	imported := make(map[string]bool)
	importsErrors := false
	for _, item := range next.Imports {
		importsErrors = importsErrors || (item.Name == nil && item.Path.Value == `"errors"`)
		name, _ := strconv.Unquote(item.Path.Value)
		if item.Name != nil {
			name = item.Name.Name
		}
		imported[path.Base(name)] = true
	}
	if !importsErrors {
		return nil
	}
	prior := make(map[string]map[string]bool)
	for _, declaration := range old.Decls {
		fn, ok := declaration.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil {
			continue
		}
		prior[fn.Name.Name] = make(map[string]bool)
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			if branch, ok := node.(*ast.IfStmt); ok {
				prior[fn.Name.Name][errorSentinel(branch.Cond)] = true
			}
			return true
		})
	}
	lines := strings.Split(after, "\n")
	var subjects []string
	for _, declaration := range next.Decls {
		fn, ok := declaration.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil || prior[fn.Name.Name] == nil ||
			fn.Type.Results.NumFields() != 1 || !isGoName(fn.Type.Results.List[0].Type, "error") {
			continue
		}
		for _, statement := range fn.Body.List {
			branch, ok := statement.(*ast.IfStmt)
			if !ok || branch.Init != nil || len(branch.Body.List) != 1 {
				continue
			}
			sentinel := errorSentinel(branch.Cond)
			owner, _, _ := strings.Cut(sentinel, ".")
			result, ok := branch.Body.List[0].(*ast.ReturnStmt)
			if !imported[owner] || prior[fn.Name.Name][sentinel] || !ok || len(result.Results) != 1 || !isGoName(result.Results[0], "nil") {
				continue
			}
			guardLine, returnLine := files.Position(branch.Pos()).Line, files.Position(result.Pos()).Line
			if exactLine(lines, guardLine, added[guardLine]) && exactLine(lines, returnLine, added[returnLine]) {
				subjects = append(subjects, "handle "+sentinel+" in "+fn.Name.Name)
			}
		}
	}
	return subjects
}

func errorSentinel(condition ast.Expr) string {
	call, ok := condition.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return ""
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Is" || !isGoName(method.X, "errors") {
		return ""
	}
	pkg, _ := method.X.(*ast.Ident)
	_, variable := call.Args[0].(*ast.Ident)
	sentinel, ok := call.Args[1].(*ast.SelectorExpr)
	if !variable || pkg.Obj != nil || !ok || !strings.HasPrefix(sentinel.Sel.Name, "Err") {
		return ""
	}
	if owner, ok := sentinel.X.(*ast.Ident); ok && owner.Obj == nil {
		return owner.Name + "." + sentinel.Sel.Name
	}
	return ""
}

func isGoName(expression ast.Expr, name string) bool {
	item, ok := expression.(*ast.Ident)
	return ok && item.Name == name && item.Obj == nil
}
