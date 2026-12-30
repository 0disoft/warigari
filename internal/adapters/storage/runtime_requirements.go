package storage

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

var lockManagers = map[string]string{"bun.lock": "bun", "bun.lockb": "bun", "package-lock.json": "npm", "pnpm-lock.yaml": "pnpm", "yarn.lock": "yarn"}
var runtimeFiles = map[string]string{".nvmrc": "node", ".node-version": "node", ".java-version": "java", ".python-version": "python", "rust-toolchain.toml": "rust"}

func (check projectToolCheck) runtimeDeclaration(source *ProjectToolSource, data []byte) {
	value := strings.TrimSpace(string(data))
	switch source.Path {
	case "rust-toolchain.toml":
		var doc struct {
			Toolchain struct {
				Channel string `toml:"channel"`
			} `toml:"toolchain"`
		}
		if toml.Unmarshal(data, &doc) != nil {
			source.State = "review"
			return
		}
		value = doc.Toolchain.Channel
	case "pyproject.toml":
		var doc struct {
			Project struct {
				Python *string `toml:"requires-python"`
			} `toml:"project"`
		}
		if toml.Unmarshal(data, &doc) != nil {
			source.State = "review"
			return
		}
		if doc.Project.Python == nil {
			return
		}
		check.addRequirement(source, "requires-python", "python", pythonRange(*doc.Project.Python))
		return
	}
	if !check.addDeclaration(source, runtimeFiles[source.Path], []string{value}) {
		source.State = "review"
	}
}

// Translate only stable release comparisons whose semantics are unambiguous.
func pythonRange(raw string) string {
	var terms []string
	for term := range strings.SplitSeq(raw, ",") {
		term = strings.TrimSpace(term)
		spec := strings.TrimLeft(term, "<>=")
		op := strings.TrimSuffix(term, spec)
		spec = strings.TrimSpace(spec)
		if !engineVersion.MatchString(spec) || !slices.Contains([]string{">=", ">", "<", "<=", "=="}, op) {
			return ""
		}
		if op == "==" {
			op = "="
		}
		parts := versionParts(spec)
		terms = append(terms, fmt.Sprintf("%s%d.%d.%d", op, parts[0], parts[1], parts[2]))
	}
	result := strings.Join(terms, " ")
	if len(terms) > 8 || len(result) > 71 {
		return ""
	}
	return result
}

type RuntimeGroup struct {
	Tool         string   `json:"tool"`
	Projects     []string `json:"projects"`
	Requirements []string `json:"requirements"`
	State        string   `json:"state"`
}

// Resolve a project's constraints together before sharing a compatible install.
func RuntimeGroups(rows []ProjectReadiness) []RuntimeGroup {
	var groups = []RuntimeGroup{}
	for _, row := range rows {
		for _, next := range projectGroups([]ProjectReadiness{row}) {
			merged := false
			if next.State == "compatible" {
				pin := slices.IndexFunc(next.Requirements, exactVersion)
				for i, g := range groups {
					if g.Tool != next.Tool || g.State != "compatible" {
						continue
					}
					// Compatible groups with different exact pins cannot intersect.
					if pin >= 0 {
						if existing := slices.IndexFunc(g.Requirements, exactVersion); existing >= 0 && g.Requirements[existing] != next.Requirements[pin] {
							continue
						}
					}
					specs := g.Requirements
					for _, spec := range next.Requirements {
						if !slices.Contains(specs, spec) {
							specs = append(specs, spec)
						}
					}
					if len(specs) != len(g.Requirements) && !compatibleRanges(specs) {
						continue
					}
					groups[i].Requirements = specs
					groups[i].Projects = append(groups[i].Projects, row.ID)
					merged = true
					break
				}
			}
			if !merged {
				groups = append(groups, next)
			}
		}
	}
	slices.SortStableFunc(groups, func(a, b RuntimeGroup) int { return strings.Compare(a.Tool, b.Tool) })
	return groups
}

func projectGroups(rows []ProjectReadiness) []RuntimeGroup {
	groups := map[string]*RuntimeGroup{}
	for _, row := range rows {
		if row.Environment == nil {
			continue
		}
		for _, source := range row.Environment.Sources {
			for _, tool := range source.Tools {
				name := projectCommands[tool.Name]
				if name == "" {
					name = tool.Name
				}
				group := groups[name]
				if group == nil {
					group = &RuntimeGroup{Tool: name, State: "compatible", Requirements: []string{}}
					groups[name] = group
				}
				if len(group.Projects) == 0 || group.Projects[len(group.Projects)-1] != row.ID {
					group.Projects = append(group.Projects, row.ID)
				}
				constraint, ok := runtimeConstraint(tool)
				if !ok || source.State == "review" {
					group.State = "review"
					continue
				}
				if !slices.Contains(group.Requirements, constraint) {
					group.Requirements = append(group.Requirements, constraint)
				}
			}
		}
	}
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	slices.Sort(names)
	result := make([]RuntimeGroup, 0, len(names))
	for _, name := range names {
		group := groups[name]
		if !compatibleRanges(group.Requirements) {
			group.State = "conflict"
		}
		result = append(result, *group)
	}
	return result
}

func runtimeConstraint(tool ProjectTool) (string, bool) {
	if len(tool.Versions) != 1 {
		return "", false
	}
	spec := tool.Versions[0]
	switch tool.Directive {
	case "go", "toolchain":
		spec = ">=" + strings.TrimPrefix(spec, "go")
	case "":
		spec = strings.TrimPrefix(strings.TrimPrefix(spec, "prefix:"), "v")
	case "packageManager":
		if strings.Count(spec, ".") != 2 {
			return "", false
		}
	}
	_, ok := engineMatches("0.0.0", spec)
	return spec, ok
}

// Every solution begins at zero or a lower bound of one alternative.
// Testing the union of endpoints avoids a Cartesian product of ranges.
func compatibleRanges(specs []string) bool {
	candidates := map[[3]int]bool{{}: true}
	for _, spec := range specs {
		if _, ok := engineMatches("0.0.0", spec); !ok {
			return false
		}
		for part := range strings.SplitSeq(spec, "||") {
			var lower [3]int
			for term := range strings.FieldsSeq(part) {
				if term == "*" || strings.HasPrefix(term, "<") {
					continue
				}
				value := strings.TrimLeft(term, ">=^~")
				parts := versionParts(value)
				if strings.HasPrefix(term, ">") && !strings.HasPrefix(term, ">=") {
					parts[strings.Count(value, ".")]++
				}
				if slices.Compare(parts[:], lower[:]) > 0 {
					lower = parts
				}
			}
			candidates[lower] = true
		}
	}
next:
	for parts := range candidates {
		candidate := fmt.Sprintf("%d.%d.%d", parts[0], parts[1], parts[2])
		for _, spec := range specs {
			if matches, _ := engineMatches(candidate, spec); !matches {
				continue next
			}
		}
		return true
	}
	return false
}
