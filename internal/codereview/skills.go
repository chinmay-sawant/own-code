package codereview

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxSkills     = 3
	maxSkillBytes = 8 << 10
	preferred     = "ponytail-review"
)

// Skill is a review skill the user has installed.
type Skill struct{ Name, Body string }

// SkillDirs lists where skills are configured, project folders first.
func SkillDirs(project, home string) []string {
	var out []string
	for _, root := range []struct {
		base string
		subs []string
	}{
		{project, []string{".claude/skills", ".agents/skills", "skills"}},
		{home, []string{".claude/skills", ".agents/skills", ".own-code/skills"}},
	} {
		if root.base == "" {
			continue
		}
		for _, sub := range root.subs {
			out = append(out, filepath.Join(root.base, filepath.FromSlash(sub)))
		}
	}
	return out
}

// ReviewSkills returns the installed skills that review code: those with
// "review" in their folder name. The first folder holding a name wins.
func ReviewSkills(dirs []string) []Skill {
	found := map[string]string{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if _, seen := found[name]; seen || !strings.Contains(strings.ToLower(name), "review") {
				continue
			}
			// Open follows symlinks: skill folders are commonly linked.
			f, err := os.Open(filepath.Join(dir, name, "SKILL.md"))
			if err != nil {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(f, maxSkillBytes))
			_ = f.Close()
			if err == nil && len(strings.TrimSpace(string(data))) > 0 {
				found[name] = strings.ToValidUTF8(string(data), "")
			}
		}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == preferred) != (names[j] == preferred) {
			return names[i] == preferred
		}
		return names[i] < names[j]
	})
	out := make([]Skill, 0, maxSkills)
	for _, name := range names[:min(len(names), maxSkills)] {
		out = append(out, Skill{Name: name, Body: found[name]})
	}
	return out
}
