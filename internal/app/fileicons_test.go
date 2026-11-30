package app

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestFileIconSet(t *testing.T) {
	t.Parallel()

	cases := map[string]fileIcon{
		"main.go":              {langGo, "Go"},
		"src/lib.rs":           {langRust, "Rs"},
		"LICENSE":              {"license", "Li"},
		"go.sum":               {"mod", "Mo"},
		"a/.gitignore":         {"git", "Gt"},
		".env.local":           {"env", "En"},
		"yarn.lock":            {"lock", "Lk"},
		"build.log":            {"log", "Lg"},
		"data/rows.csv":        {"csv", "Cv"},
		"dist/app.tar.gz":      {"archive", "Zp"},
		"notes.txt":            {langPlain, "Tx"},
		"unknown.zzz":          {langPlain, "Tx"},
		"Dockerfile":           {langDockerfile, "Dk"},
		"docs/manual.pdf":      {"pdf", "Pd"},
		"web/fonts/inter.woff": {"font", "Ft"},
	}

	for path, want := range cases {
		if got := iconFor(path, languageOf(path)); got != want {
			t.Errorf("iconFor(%s) = %+v, want %+v", path, got, want)
		}
	}
}

// TestEveryIconKeyHasAColor keeps the set consistent: a key without a
// .lang-<key> rule would draw an unstyled badge.
func TestEveryIconKeyHasAColor(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("../../components/css/base.css")
	if err != nil {
		t.Fatal(err)
	}

	css := string(raw)

	keys := map[string]bool{langPlain: true, langImage: true}
	for _, l := range []string{langGo, langPython, langJS, langMarkdown, langCSS, langJSON, langHTML, langYAML, langShell} {
		keys[l] = true
	}

	for _, l := range extraLangs {
		keys[l] = true
	}

	for _, icon := range iconByName {
		keys[icon.Key] = true
	}

	for _, icon := range iconByExt {
		keys[icon.Key] = true
	}

	for key := range keys {
		if !regexp.MustCompile(`\.lang-` + regexp.QuoteMeta(key) + `[ ,{]`).MatchString(css) {
			t.Errorf("no .lang-%s rule in base.css", key)
		}
	}

	for lang, info := range extraLangInfo {
		if len([]rune(info.Badge)) > 2 || strings.TrimSpace(info.Badge) == "" {
			t.Errorf("%s badge %q must be one or two characters", lang, info.Badge)
		}
	}
}

func TestLightThemesStyleEveryIconKey(t *testing.T) {
	t.Parallel()

	css := lightIconCSS()

	for _, c := range lightIconColors {
		if !strings.Contains(css, ".lang-"+c.key+" {") {
			t.Errorf("light css misses %s", c.key)
		}
	}

	for _, key := range append([]string{"license", "mod", "git", "env", "config", "lock", "log", "xml", "csv", "archive", "pdf", "bin", "font", "media"}, extraLangs...) {
		found := false

		for _, c := range lightIconColors {
			found = found || c.key == key
		}

		if !found {
			t.Errorf("icon key %s has no light-theme color", key)
		}
	}
}
