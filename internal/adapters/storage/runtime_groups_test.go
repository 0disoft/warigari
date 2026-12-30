package storage

import (
	"fmt"
	"reflect"
	"testing"
)

func BenchmarkRuntimeGroups(b *testing.B) {
	for _, versions := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("pins-%d", versions), func(b *testing.B) {
			rows := make([]ProjectReadiness, restoreSelectionLimit)
			for i := range rows {
				pin := fmt.Sprintf("%d.%d.0", 18+2*(i%versions/16), i%versions%16)
				rows[i] = ProjectReadiness{ID: fmt.Sprintf("project-%d", i), Environment: &ProjectEnvironment{
					State: "inspected", Sources: []ProjectToolSource{
						{Path: "package.json", State: "declared", Tools: []ProjectTool{{Name: "node", Directive: "engines", Versions: []string{">=18 <25"}}}},
						{Path: ".node-version", State: "declared", Tools: []ProjectTool{{Name: "node", Versions: []string{pin}}}},
					},
				}}
			}
			b.ReportAllocs()
			for b.Loop() {
				groups := RuntimeGroups(rows)
				if len(groups) != versions || len(groups[0].Projects) != len(rows)/versions {
					b.Fatal("unexpected runtime grouping")
				}
			}
		})
	}
}

func TestRuntimeGroupsPreserveFirstCompatibleRangeAndPins(t *testing.T) {
	row := func(id string, specs ...string) ProjectReadiness {
		source := ProjectToolSource{State: "declared"}
		for _, spec := range specs {
			source.Tools = append(source.Tools, ProjectTool{Name: "node", Directive: "engines", Versions: []string{spec}})
		}
		return ProjectReadiness{ID: id, Environment: &ProjectEnvironment{State: "inspected", Sources: []ProjectToolSource{source}}}
	}
	groups := RuntimeGroups([]ProjectReadiness{
		row("range", "18 || 22"),
		row("first", ">=18", "22.14.0"),
		row("other-patch", ">=18", "22.14.1"),
		row("same", "22.14.0", ">=18"),
		row("either", "22.14"),
		row("old", "18.20.0"),
		row("conflict", "22.14.0", "<20"),
	})
	want := []RuntimeGroup{
		{"node", []string{"range", "first", "same", "either"}, []string{"18 || 22", ">=18", "22.14.0", "22.14"}, "compatible"},
		{"node", []string{"other-patch"}, []string{">=18", "22.14.1"}, "compatible"},
		{"node", []string{"old"}, []string{"18.20.0"}, "compatible"},
		{"node", []string{"conflict"}, []string{"22.14.0", "<20"}, "conflict"},
	}
	if !reflect.DeepEqual(groups, want) {
		t.Fatalf("unexpected groups: %+v", groups)
	}
}
