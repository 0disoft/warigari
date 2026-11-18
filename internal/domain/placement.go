package domain

import "path"

// WorkspacePaths derives desired placements from an already validated catalog.
func WorkspacePaths(workspace Workspace) map[string]string {
	categories := map[string]Category{}
	result := map[string]string{}
	for _, c := range workspace.Categories {
		categories[c.ID] = c
	}
	var categoryPath func(string) string
	categoryPath = func(id string) string {
		if value, exists := result[id]; exists {
			return value
		}
		c := categories[id]
		value := c.Name
		if c.ParentID != nil {
			value = path.Join(categoryPath(*c.ParentID), value)
		}
		result[id] = value
		return value
	}
	for id := range categories {
		categoryPath(id)
	}
	for _, r := range workspace.Repositories {
		value := r.DirectoryName
		if r.CategoryID != nil {
			value = path.Join(categoryPath(*r.CategoryID), value)
		}
		result[r.ID] = value
	}
	return result
}
