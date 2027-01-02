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

// Custom is what the user wrote for a reviewer: its name and what it looks for.
type Custom struct {
	Name  string `json:"name"`
	Focus string `json:"focus,omitempty"`
	// File holds more instructions, read when a review runs.
	File string `json:"file,omitempty"`
}

// MaxInstructionBytes caps an instructions file.
const MaxInstructionBytes = 32 << 10

// shortFocus is the longest text that still reads as one line of the prompt.
const shortFocus = 300

// Settings is what the user changed about the reviewers.
type Settings struct {
	Version int `json:"version,omitempty"`
	// Disabled names the reviewers that are off.
	Disabled []string `json:"disabled,omitempty"`
	// Edited holds the user's instructions for built-in and skill reviewers, by
	// name. An empty Focus keeps the reviewer's own text.
	Edited []Custom `json:"edited,omitempty"`
	// Custom holds the reviewers the user added.
	Custom []Custom `json:"custom,omitempty"`
}

// Reviewer is one reviewer with the user's settings beside its defaults.
type Reviewer struct {
	Lens          // as it comes, before the user's changes
	Custom Custom // what the user wrote, if anything

	Own, Edited, On bool
}

// Reviewers is every reviewer, off ones included: the defaults, then the
// user's own. Results are matched by name, so an own reviewer hides a skill
// of the same name that was installed later.
func (s Settings) Reviewers(defaults []Lens) []Reviewer {
	out := make([]Reviewer, 0, len(defaults)+len(s.Custom))
	for _, lens := range defaults {
		if slices.ContainsFunc(s.Custom, func(c Custom) bool { return strings.EqualFold(c.Name, lens.Name) }) {
			continue
		}
		r := Reviewer{Lens: lens}
		if i := IndexCustom(s.Edited, lens.Name); i >= 0 {
			r.Custom, r.Edited = s.Edited[i], true
		}
		out = append(out, r)
	}
	for _, c := range s.Custom {
		out = append(out, Reviewer{Lens: Lens{Name: c.Name, Category: CategoryQuality}, Custom: c, Own: true})
	}
	for i := range out {
		out[i].On = !slices.Contains(s.Disabled, out[i].Name)
	}
	return out
}

// IndexCustom finds name in list, or returns -1.
func IndexCustom(list []Custom, name string) int {
	return slices.IndexFunc(list, func(c Custom) bool { return c.Name == name })
}

// Default is the reviewer's own text: the skill's checklist, or the built-in
// line.
func (l Lens) Default() string {
	if l.Skill != "" {
		return strings.TrimSpace(strings.ReplaceAll(l.Skill, "\r\n", "\n"))
	}
	return l.Focus
}

// Instructions is what the reviewer is told to look for, without its file.
func (r Reviewer) Instructions() string {
	if r.Own || r.Custom.Focus != "" {
		return r.Custom.Focus
	}
	return r.Default()
}

// Configured is the lens to run. extra is the content of r.Custom.File, if it
// was read.
func (r Reviewer) Configured(extra string) Lens {
	if !r.Own && !r.Edited {
		return r.Lens
	}
	l := Lens{Name: r.Name, Category: r.Category, Focus: r.Instructions()}
	text := strings.TrimSpace(l.Focus + "\n\n" + extra)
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
