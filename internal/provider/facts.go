package provider

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/gongahkia/zsh-git-good/internal/candidate"
	"github.com/gongahkia/zsh-git-good/internal/config"
	"github.com/gongahkia/zsh-git-good/internal/repoctx"
)

var declaration = regexp.MustCompile(`^(?:func\s+(?:\([^)]*\)\s+)?|(?:export\s+)?(?:async\s+)?(?:function|class|def)\s+|(?:pub\s+)?(?:async\s+)?fn\s+)([A-Za-z_][A-Za-z0-9_]*)`)
var dependency = regexp.MustCompile(`^\s*"([a-zA-Z0-9._/-]+)"\s*:\s*"([0-9][a-zA-Z0-9._-]*)"\s*,?\s*$`)
var goDependency = regexp.MustCompile(`^\s*(?:require\s+)?([a-zA-Z0-9._/-]+)\s+(v[0-9][a-zA-Z0-9._-]*)\s*$`)
var qualifiedAssignment = regexp.MustCompile(`^(?:(?:let|const|var)\s+)?([A-Za-z_]\w*)(?:\s*,\s*[A-Za-z_]\w*)*\s*:?=\s*([A-Za-z_]\w*(?:\.[A-Za-z_]\w*)+)\(`)

// factualCandidates reads only compiler-redacted staged evidence. The original
// metadata generator remains unchanged as a reproducible comparison baseline.
func factualCandidates(evidence []repoctx.Evidence, patch string, baseline []Candidate, guard Candidate, behaviors []Candidate) []Candidate {
	if len(evidence) == 0 {
		return baseline
	}
	var result []Candidate
	add := func(value Candidate) {
		if value.Scope != "" && len(value.Scope) > 40 {
			value.Scope = ""
		}
		if _, err := (Response{Candidates: []Candidate{value}}).ToCandidates(); err != nil {
			return
		}
		for _, existing := range result {
			if existing.Type == value.Type && existing.Scope == value.Scope && existing.Subject == value.Subject {
				return
			}
		}
		result = append(result, value)
	}
	focus := make(map[string]bool)
	best := 0
	for _, item := range evidence {
		relevance := factPathRelevance(item.Path)
		if relevance > best {
			clear(focus)
			best = relevance
		}
		if relevance == best {
			focus[item.ID] = true
		}
	}
	if len(guard.EvidenceIDs) != 0 {
		guard.EvidencePriority = max(guard.EvidencePriority, 2)
		if len(focus) == 1 && focus[guard.EvidenceIDs[0]] {
			guard.EvidencePriority = 5
		}
		add(guard)
	}
	if len(behaviors) == 1 && focus[behaviors[0].EvidenceIDs[0]] {
		behavior := behaviors[0]
		behavior.EvidencePriority = 4
		add(behavior)
	}
	facts := patchFacts(patch, evidence)
	for _, fact := range facts {
		id := fact.EvidenceIDs[0]
		for _, item := range evidence {
			if item.ID != id {
				continue
			}
			fact.Scope = factScope(item.Path)
			fact.EvidencePriority = 1
			if focus[id] {
				fact.EvidencePriority = 2
				if len(facts) == 1 && len(focus) == 1 && (item.Status == "A" ||
					fact.Type == "build" || strings.HasPrefix(fact.Subject, "replace ")) {
					fact.EvidencePriority = 4
				}
			}
			break
		}
		add(fact)
	}
	var primary []repoctx.Evidence
	for _, item := range evidence {
		if focus[item.ID] {
			primary = append(primary, item)
		}
	}
	if len(primary) > 1 {
		value := baseline[0]
		operation, kind := factVerb(primary[0].Status), factType(primary[0].Path)
		scopes := make(map[string]int)
		scope := ""
		for _, item := range primary {
			if factVerb(item.Status) != operation {
				operation = "update"
			}
			if factType(item.Path) != kind {
				kind = "chore"
			}
			if component := factScope(item.Path); component != "" {
				scopes[component]++
				if scopes[component] > scopes[scope] || (scopes[component] == scopes[scope] && component < scope) {
					scope = component
				}
			}
		}
		value.Type, value.Scope, value.EvidencePriority = kind, scope, 3
		value.EvidenceIDs = make([]string, 0, min(len(primary), 8))
		for _, item := range primary[:min(len(primary), 8)] {
			value.EvidenceIDs = append(value.EvidenceIDs, item.ID)
		}
		if len(primary) > 2 && scopes[scope] == len(primary) && scope != "src" && scope != "internal" && scope != "cmd" &&
			scope != "tests" && scope != "docs" {
			value.Subject = operation + " " + scope + " files"
		} else {
			value.Subject = operation + " " + path.Base(primary[0].Path) + " and " + path.Base(primary[1].Path)
			if len(primary) > 2 {
				value.Subject += fmt.Sprintf(" and %d more files", len(primary)-2)
			}
		}
		if len(value.FormatSubject(config.ConventionConventional)) <= 120 {
			add(value)
		}
	}
	for _, item := range evidence {
		name := path.Base(item.Path)
		if len(name) > 60 {
			continue
		}
		priority := 1
		if focus[item.ID] {
			priority = 3
			if len(primary) > 1 {
				priority = 2
			}
		}
		add(Candidate{Type: factType(item.Path), Scope: factScope(item.Path), Subject: factVerb(item.Status) + " " + name, EvidenceIDs: []string{item.ID}, EvidencePriority: priority})
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].EvidencePriority > result[j].EvidencePriority })
	// Keep a neutral alternative for restricted policy and filenames that are
	// unsafe or mention an unverified issue. The old template remains a control.
	neutral := baseline[0]
	switch neutral.Type {
	case "test":
		neutral.Subject = "update staged files"
	case "build":
		neutral.Subject = "update build files"
	}
	if len(result) >= candidate.MaxCandidates {
		result = result[:candidate.MaxCandidates-1]
	}
	add(neutral)
	return result
}

func factVerb(status string) string {
	switch {
	case status == "A":
		return "add"
	case status == "D":
		return "remove"
	case strings.HasPrefix(status, "R"):
		return "rename"
	case strings.HasPrefix(status, "C"):
		return "copy"
	default:
		return "update"
	}
}

func factType(file string) string {
	lower := strings.ToLower(file)
	base := path.Base(lower)
	switch {
	case strings.HasPrefix(lower, ".github/workflows/"):
		return "ci"
	case strings.HasSuffix(lower, ".md"), strings.HasPrefix(lower, "docs/"):
		return "docs"
	case strings.HasPrefix(base, "test_"), strings.Contains(base, "_test."), strings.Contains(base, ".test."), strings.Contains(base, ".spec."),
		strings.Contains("/"+lower, "/tests/"), strings.Contains("/"+lower, "/testdata/"):
		return "test"
	case repoctx.PathClass(file) == "lockfile", base == "go.mod", base == "package.json", base == "cargo.toml", base == "pyproject.toml":
		return "build"
	default:
		return "chore"
	}
}

func factPathRelevance(file string) int {
	switch repoctx.PathClass(file) {
	case "generated", "lockfile", "binary":
		return 1
	}
	switch factType(file) {
	case "docs":
		return 2
	case "test", "build":
		return 3
	default:
		return 4
	}
}

func patchFacts(patch string, evidence []repoctx.Evidence) []Candidate {
	// Parse only literal unified-diff file sections. Quoted/ambiguous headers are
	// ignored; filenames remain untrusted and pass shell validation later.
	byPath := map[string]repoctx.Evidence{}
	for _, item := range evidence {
		byPath[item.Path] = item
	}
	var result []Candidate
	current := ""
	dependencySection := false
	added, removed := map[string]string{}, map[string]string{}
	addedDecl, removedDecl := map[string]bool{}, map[string]bool{}
	var beforeCalls, afterCalls [][]string
	var replacements [][2]string
	changedLines := 0
	flushHunk := func() {
		if len(beforeCalls) == 1 && len(afterCalls) == 1 {
			old, next := beforeCalls[0], afterCalls[0]
			if old[1] == next[1] && old[2] != next[2] {
				replacements = append(replacements, [2]string{old[2], next[2]})
			}
		}
		beforeCalls, afterCalls = nil, nil
	}
	flush := func() {
		flushHunk()
		item, ok := byPath[current]
		if !ok {
			return
		}
		names := make([]string, 0, len(added))
		for name := range added {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if old, ok := removed[name]; ok && old != added[name] {
				result = append(result, Candidate{Type: "build", Subject: fmt.Sprintf("update %s from %s to %s in %s", name, old, added[name], path.Base(item.Path)), EvidenceIDs: []string{item.ID}})
			}
		}
		// A short patch with a single paired assignment supports a literal
		// call replacement without guessing what the new call does.
		if len(replacements) == 1 && changedLines <= 12 {
			change := replacements[0]
			result = append(result, Candidate{Type: factType(item.Path), Subject: "replace " + change[0] + " with " + change[1] + " in " + path.Base(item.Path), EvidenceIDs: []string{item.ID}})
		}
		names = nil
		for name := range addedDecl {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if !removedDecl[name] {
				result = append(result, Candidate{Type: factType(item.Path), Subject: "add " + name + " declaration in " + path.Base(item.Path), EvidenceIDs: []string{item.ID}})
			}
		}
	}
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			flush()
			current = ""
			dependencySection = false
			added, removed = map[string]string{}, map[string]string{}
			addedDecl, removedDecl = map[string]bool{}, map[string]bool{}
			replacements, changedLines = nil, 0
		}
		if strings.HasPrefix(line, "@@ ") {
			dependencySection = false
			flushHunk()
		}
		if strings.HasPrefix(line, "+++ b/") {
			current = strings.TrimPrefix(line, "+++ b/")
			continue
		}
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") || len(line) < 2 {
			continue
		}
		if len(line) > 1 && (line[0] == ' ' || line[0] == '+' || line[0] == '-') && strings.Contains(line, `": {`) {
			text := strings.TrimSpace(line[1:])
			dependencySection = strings.HasPrefix(text, `"dependencies":`) || strings.HasPrefix(text, `"devDependencies":`) || strings.HasPrefix(text, `"peerDependencies":`) || strings.HasPrefix(text, `"optionalDependencies":`)
		}
		if len(line) > 1 && strings.HasPrefix(strings.TrimSpace(line[1:]), "}") {
			dependencySection = false
		}
		if line[0] != '+' && line[0] != '-' {
			continue
		}
		text := strings.TrimSpace(line[1:])
		changedLines++
		if match := qualifiedAssignment.FindStringSubmatch(text); match != nil {
			if line[0] == '+' {
				afterCalls = append(afterCalls, match)
			} else {
				beforeCalls = append(beforeCalls, match)
			}
		}
		if match := declaration.FindStringSubmatch(text); match != nil {
			if line[0] == '+' {
				addedDecl[match[1]] = true
			} else {
				removedDecl[match[1]] = true
			}
		}
		base := path.Base(current)
		if (base != "package.json" && base != "go.mod") || (base == "package.json" && !dependencySection) {
			continue
		}
		pattern := dependency
		if base == "go.mod" {
			pattern = goDependency
		}
		if match := pattern.FindStringSubmatch(text); match != nil {
			if line[0] == '+' {
				added[match[1]] = match[2]
			} else {
				removed[match[1]] = match[2]
			}
		}
	}
	flush()
	return result
}

func factScope(file string) string {
	first, _, _ := strings.Cut(strings.TrimPrefix(file, "./"), "/")
	first = strings.Trim(strings.ToLower(first), "-.")
	if messageScope.MatchString(first) {
		return first
	}
	return ""
}
