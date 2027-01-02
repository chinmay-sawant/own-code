package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/codereview"
)

// TestMain keeps the tests away from the developer's own reviewers and skills.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mcp-home")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("HOME", dir)
	_ = os.Setenv("XDG_CONFIG_HOME", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestReviewChangesUsesSavedReviewers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	config, err := codereview.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	save := func(body string) {
		t.Helper()
		if err := os.MkdirAll(config, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(config, codereview.SettingsFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want, not []string) {
		t.Helper()
		var b strings.Builder
		writeReviewers(&b, t.TempDir(), []change{{path: "a.go"}})
		for _, w := range want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("missing %q in:\n%s", w, b.String())
			}
		}
		for _, n := range not {
			if strings.Contains(b.String(), n) {
				t.Errorf("unwanted %q in:\n%s", n, b.String())
			}
		}
	}
	save(`{"version":1,"disabled":["Tests"],"edited":[{"name":"Concurrency","focus":"only channel misuse"}],
		"custom":[{"name":"Naming","focus":"unclear names"},{"name":"Docs","file":"missing.md"}]}`)
	check([]string{"only channel misuse", "- Naming: unclear names", "left out: reviewer Docs", "- Error handling:"},
		[]string{"- Tests:", "- Docs:", "data races"})
	save("{")
	check([]string{"saved reviewers were not used", "data races"}, []string{"Naming"})
}
