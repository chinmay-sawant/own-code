package testexplorer

import (
	"regexp"
	"strings"
)

// escapeName quotes one level of a test name for go test's -run and -bench.
func escapeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '[' || r == ']' || r == '\\' || r == '^':
			b.WriteByte('\\')
			b.WriteRune(r)
		case regexp.QuoteMeta(string(r)) != string(r):
			b.WriteString("[" + string(r) + "]")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pattern matches exactly the given runtime names (and what is nested below
// them). go test splits a pattern on "/" per level and on top-level "|" into
// alternatives, so names never combine across each other.
func pattern(names []string) string {
	alts := make([]string, len(names))
	for i, name := range names {
		parts := strings.Split(name, "/")
		for j, p := range parts {
			parts[j] = "^" + escapeName(p) + "$"
		}
		alts[i] = strings.Join(parts, "/")
	}
	return strings.Join(alts, "|")
}

// Args returns the go command's arguments for one target. They are passed to
// the process directly, never through a shell, from Target.ModuleDir.
func Args(spec RunSpec, t Target) []string {
	args := []string{"test", "-json", "-p", "1", "-count=1"}
	if spec.Tags != "" {
		args = append(args, "-tags", spec.Tags)
	}
	run := t.Run
	if t.Fuzz != "" {
		if run == "" {
			run = "^$"
		}
		fuzzTime := t.FuzzTime
		if fuzzTime == "" {
			fuzzTime = "10s"
		}
		args = append(args, "-fuzz", t.Fuzz, "-fuzztime", fuzzTime)
	}
	if run != "" {
		args = append(args, "-run", run)
	}
	if t.Bench != "" {
		args = append(args, "-bench", t.Bench)
	}
	if t.CoverProfile != "" {
		args = append(args, "-coverprofile", t.CoverProfile)
	}
	return append(args, t.Patterns...)
}
