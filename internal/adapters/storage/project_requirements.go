package storage

import (
	"encoding/json"
	"go/version"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"warigari/internal/domain"
)

var engineVersion = regexp.MustCompile("^(0|[1-9][0-9]{0,7})([.](0|[1-9][0-9]{0,7})){0,2}$")
var displayEngineRange = regexp.MustCompile("^[0-9vVxX.*~^<>=| -]{1,71}$")
var pinnedPackageManager = regexp.MustCompile("^([a-z][a-z0-9_-]{0,31})@([0-9][0-9.]{0,29})(?:-(?:alpha|beta|rc)(?:[.][0-9]{1,8})?)?(?:[+]sha(224|256|384|512)[.][a-fA-F0-9]{32,128})?$")

func (check projectToolCheck) packageDeclarations(source *ProjectToolSource, data []byte) {
	var manifest map[string]json.RawMessage
	if _, err := domain.Parse(data); err != nil || json.Unmarshal(data, &manifest) != nil || manifest == nil {
		source.State = "review"
		return
	}
	if raw, exists := manifest["engines"]; exists {
		var engines map[string]json.RawMessage
		if json.Unmarshal(raw, &engines) != nil || engines == nil {
			source.State = "review"
		}
		keys := make([]string, 0, len(engines))
		for key := range engines {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, name := range keys {
			var value string
			_ = json.Unmarshal(engines[name], &value)
			if !displayEngineRange.MatchString(value) {
				value = ""
			}
			check.addRequirement(source, "engines", name, value)
		}
	}
	if raw, exists := manifest["packageManager"]; exists {
		var value string
		_ = json.Unmarshal(raw, &value)
		if match := pinnedPackageManager.FindStringSubmatch(value); match != nil {
			version, _, _ := strings.Cut(strings.TrimPrefix(value, match[1]+"@"), "+")
			if version != match[2] {
				version = ""
			}
			check.addRequirement(source, "packageManager", match[1], version)
		} else {
			source.State = "review"
		}
	}
}

func (check projectToolCheck) goDeclarations(source *ProjectToolSource, data []byte) {
	inBlock := false
	seen := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		line, _, _ = strings.Cut(line, "//")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if inBlock {
			inBlock = fields[0] != ")"
			continue
		}
		directive := fields[0]
		if directive != "go" && directive != "toolchain" {
			inBlock = slices.Equal(fields[1:], []string{"("})
			continue
		}
		if seen[directive] || len(fields) != 2 {
			source.State = "review"
			continue
		}
		seen[directive] = true
		declared := fields[1]
		if directive == "go" {
			declared = "go" + declared
		} else if declared == "default" {
			continue
		}
		if !version.IsValid(declared) || len(declared) > 30 {
			declared = ""
		}
		check.addRequirement(source, directive, "go", declared)
	}
	if inBlock {
		source.State = "review"
	}
}

func (check projectToolCheck) addRequirement(source *ProjectToolSource, directive, name, value string) {
	if len(source.Tools) >= projectToolLimit || !staticToolName.MatchString(name) {
		source.State = "review"
		return
	}
	tool := ProjectTool{Name: name, Directive: directive, Versions: []string{}, Command: check.command(name)}
	if value != "" {
		tool.Versions = append(tool.Versions, value)
	} else {
		source.State = "review"
	}
	source.Tools = append(source.Tools, tool)
}

// A bounded subset of npm ranges covers stable numeric comparisons. Unknown
// forms are reported for manual review and never interpreted as a mismatch.
// Each alternative must be understood, even when an earlier one matches.
func engineMatches(installed, condition string) (bool, bool) {
	if !engineVersion.MatchString(installed) || len(condition) > 71 {
		return false, false
	}
	alternatives := strings.Split(condition, "||")
	if len(alternatives) > 8 {
		return false, false
	}
	anyMatch := false
	for _, part := range alternatives {
		match, ok := matchInterval(installed, strings.TrimSpace(part))
		if !ok {
			return false, false
		}
		anyMatch = anyMatch || match
	}
	return anyMatch, true
}

func matchInterval(installed, condition string) (bool, bool) {
	if condition == "*" {
		return true, true
	}
	current := versionParts(installed)
	matches := true
	terms := strings.Fields(condition)
	if len(terms) == 0 || len(terms) > 8 {
		return false, false
	}
	for _, term := range terms {
		spec := strings.TrimLeft(term, "<>=^~")
		op := strings.TrimSuffix(term, spec)
		if !engineVersion.MatchString(spec) {
			return false, false
		}
		parts := versionParts(spec)
		width := strings.Count(spec, ".") + 1
		cmp := slices.Compare(current[:], parts[:])
		var pass bool
		switch op {
		case "", "=":
			pass = slices.Equal(current[:width], parts[:width])
		case ">=":
			pass = cmp >= 0
		case "<":
			pass = cmp < 0
		case ">", "<=":
			cmp = slices.Compare(current[:width], parts[:width])
			pass = (op == ">" && cmp > 0) || (op == "<=" && cmp <= 0)
		case "^", "~":
			significant := 1
			if op == "~" && width > 1 {
				significant = 2
			} else if op == "^" {
				for significant < width && parts[significant-1] == 0 {
					significant++
				}
			}
			pass = cmp >= 0 && slices.Equal(current[:significant], parts[:significant])
		default:
			return false, false
		}
		matches = matches && pass
	}
	return matches, true
}

func versionParts(value string) [3]int {
	var parts [3]int
	for i, term := range strings.Split(value, ".") {
		parts[i], _ = strconv.Atoi(term)
	}
	return parts
}

func requirementMatches(tool ProjectTool, installed string) (bool, bool) {
	if len(tool.Versions) != 1 {
		return false, false
	}
	requirement := tool.Versions[0]
	switch tool.Directive {
	case "engines", "requires-python":
		return engineMatches(installed, requirement)
	case "packageManager":
		return installed == requirement, engineVersion.MatchString(requirement) && strings.Count(requirement, ".") == 2
	case "go", "toolchain":
		return version.Compare("go"+installed, requirement) >= 0, version.IsValid(requirement)
	}
	return false, false
}

func requirementAction(tool ProjectTool) string {
	if tool.VersionCheck != nil {
		switch tool.VersionCheck.State {
		case "match":
			return ""
		case "mismatch":
			if tool.Directive == "toolchain" {
				return "review-toolchain"
			}
			return "use-compatible-version"
		case "missing":
			return "install-tool"
		}
	}
	if tool.Command == "missing" {
		return "install-tool"
	}
	return "review-declaration"
}
