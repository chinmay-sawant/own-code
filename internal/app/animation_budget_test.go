package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const animationLimitMS = 260

// TestAnimationBudget enforces documentation/animation-budget.md on the stylesheets.
func TestAnimationBudget(t *testing.T) {
	files, err := filepath.Glob("../../components/css/*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("no stylesheets found: %v", err)
	}

	durRE := regexp.MustCompile(`(\d+(?:\.\d+)?)(ms|s)\b`)
	declRE := regexp.MustCompile(`(?m)(transition|animation)\s*:\s*([^;}]*)`)

	var infinite []string

	all := ""

	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // repository stylesheet
		if err != nil {
			t.Fatal(err)
		}

		all += string(raw)

		for _, m := range declRE.FindAllStringSubmatch(string(raw), -1) {
			value := m[2]
			if strings.TrimSpace(value) == "none" {
				continue
			}

			// The caret blink is the one infinite animation; its period is not a
			// duration the 260 ms limit applies to (checked separately below).
			if m[1] == "animation" && strings.Contains(value, "infinite") {
				infinite = append(infinite, strings.TrimSpace(value))

				continue
			}

			for _, d := range durRE.FindAllStringSubmatch(value, -1) {
				ms, _ := strconv.ParseFloat(d[1], 64)
				if d[2] == "s" {
					ms *= 1000
				}

				if ms > animationLimitMS {
					t.Errorf("%s: %s of %v ms exceeds the %d ms budget: %s", filepath.Base(f), m[1], ms, animationLimitMS, strings.TrimSpace(m[0]))
				}
			}
		}
	}

	if len(infinite) != 1 || !strings.HasPrefix(infinite[0], "edit-blink") {
		t.Errorf("exactly one infinite animation (edit-blink) is allowed, found %v", infinite)
	}

	reduced := all[strings.Index(all, "prefers-reduced-motion"):]

	for _, selector := range []string{".welcome-card", ".edit-caret", ".details", ".toast"} {
		if !strings.Contains(reduced, selector) {
			t.Errorf("%s has no prefers-reduced-motion override", selector)
		}
	}
}
