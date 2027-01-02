package codereview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewerInstructions(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("review.md", "- check names\n")
	write(".env", "TOKEN=x")
	write("big.md", strings.Repeat("a", MaxInstructionBytes+1))
	text, err := ReadInstructions(root, root, "~/review.md")
	if err != nil {
		t.Fatal(err)
	}
	lens := Reviewer{Lens: Lens{Name: "Naming"}, Custom: Custom{Focus: "names"}, Own: true}.Configured(text)
	if !strings.Contains(lens.Skill, "names") || !strings.Contains(lens.Skill, "check names") {
		t.Fatalf("lens = %+v", lens)
	}
	for _, bad := range []string{".env", "big.md", "missing.md", "."} {
		if _, err := ReadInstructions(root, root, bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}
