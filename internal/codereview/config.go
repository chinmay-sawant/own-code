package codereview

// Which reviewers run, and how much each may read.

import (
	"path"
	"slices"
	"strings"
)

// Custom is a reviewer the user wrote: its name and what it looks for.
type Custom struct {
	Name  string `json:"name"`
	Focus string `json:"focus"`
}

// Configure appends the custom reviewers to lenses and drops the disabled ones.
func Configure(lenses []Lens, disabled []string, custom []Custom) []Lens {
	for _, c := range custom {
		lenses = append(lenses, Lens{Name: c.Name, Category: CategoryQuality, Focus: c.Focus})
	}
	return slices.DeleteFunc(lenses, func(l Lens) bool { return slices.Contains(disabled, l.Name) })
}

// Applicable splits lenses into those worth running on changes and the names
// of those that are not: a change of only documentation and dependency lists
// has no code to race, to fail, to test or to slow down.
func Applicable(lenses []Lens, changes Changes) (run []Lens, skipped []string) {
	code := false
	for _, file := range changes.Files {
		code = code || !proseOrManifest(file.Path)
	}
	for _, lens := range lenses {
		switch {
		case code || lens.Category == CategoryEdgeCase || lens.Category == CategoryQuality:
			run = append(run, lens)
		default:
			skipped = append(skipped, lens.Name)
		}
	}
	return run, skipped
}

func proseOrManifest(file string) bool {
	switch path.Base(file) {
	case "go.mod", "go.sum", "go.work", "go.work.sum", "package.json", "package-lock.json",
		"yarn.lock", "pnpm-lock.yaml", "Cargo.toml", "Cargo.lock", "requirements.txt", "LICENSE":
		return true
	}
	switch strings.ToLower(path.Ext(file)) {
	case ".md", ".rst", ".adoc", ".txt":
		return true
	}
	return false
}

// ToolBudget is how many tool calls one reviewer gets: a few for a small
// change, more as the change grows.
func ToolBudget(changes Changes) int {
	lines := 0
	for _, file := range changes.Files {
		lines += file.Lines
	}
	return min(3+len(changes.Files)+lines/80, 24)
}
