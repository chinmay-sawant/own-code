package codereview

// Which reviewers run, and how much each may read.

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/sensitive"
)

// Custom is a reviewer the user wrote: its name and what it looks for.
type Custom struct {
	Name  string `json:"name"`
	Focus string `json:"focus"`
	// File holds more instructions, read when a review runs.
	File string `json:"file,omitempty"`
}

// MaxInstructionBytes caps an instructions file.
const MaxInstructionBytes = 32 << 10

// shortFocus is the longest text that still reads as one line of the prompt.
const shortFocus = 300

// Lens is the reviewer for c. extra is the content of c.File, if it was read.
func (c Custom) Lens(extra string) Lens {
	l := Lens{Name: c.Name, Category: CategoryQuality, Focus: c.Focus}
	text := strings.TrimSpace(c.Focus + "\n\n" + extra)
	if extra != "" || len(text) > shortFocus || strings.Contains(text, "\n") {
		l.Focus, l.Skill = "follow the checklist below", text
	}
	return l
}

// InstructionsPath is where file points: ~ is home, and a relative path starts
// at root. Files that look like secrets are refused, also through a link.
func InstructionsPath(root, home, file string) (string, error) {
	if rest, ok := strings.CutPrefix(file, "~/"); ok {
		file = filepath.Join(home, rest)
	} else if !filepath.IsAbs(file) && !remote.IsRemotePath(file) {
		file = filepath.Join(root, file)
	}
	real, err := remote.EvalSymlinks(file)
	if err != nil {
		return "", errors.New("the instructions file was not found")
	}
	if sensitive.Path(file) || sensitive.Path(real) {
		return "", errors.New("that file may hold secrets, so it is not sent to a model")
	}
	return real, nil
}

// ReadInstructions reads a reviewer's instructions file.
func ReadInstructions(root, home, file string) (string, error) {
	path, err := InstructionsPath(root, home, file)
	if err != nil {
		return "", err
	}
	info, err := remote.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("the instructions path is not a file")
	}
	if info.Size() > MaxInstructionBytes {
		return "", fmt.Errorf("the instructions file is over %d KB", MaxInstructionBytes>>10)
	}
	data, err := remote.ReadFile(path)
	if err != nil || !utf8.Valid(data) || strings.TrimSpace(string(data)) == "" {
		return "", errors.New("the instructions file has no readable text")
	}
	return string(data), nil
}

// Configure appends the custom reviewers to lenses and drops the disabled ones.
func Configure(lenses []Lens, disabled []string, custom []Custom) []Lens {
	for _, c := range custom {
		lenses = append(lenses, c.Lens(""))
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
