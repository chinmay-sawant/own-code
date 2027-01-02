package app

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/chinmay-sawant/blinkless/layout"
	"github.com/chinmay-sawant/ownframe"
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

func TestLightThemeFileIconsRenderWithContrast(t *testing.T) {
	app := newTestApp(t)
	ctx := context.Background()

	// Open sample files whose icons span lightIconColors (Makefile -> Mk) and
	// built-in light icon overrides (README.md -> Md, paste.txt -> Tx).
	for _, path := range []string{"Makefile", "README.md", "paste.txt"} {
		app.openFile(path)
	}

	type badgeSample struct {
		fgLum float64
		bgLum float64
	}

	collectBadges := func(themeID string) map[string][]badgeSample {
		t.Helper()

		if err := app.onClick(ctx, ownframe.Box{Action: "theme:" + themeID}); err != nil {
			t.Fatal(err)
		}
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := png.Decode(bytes.NewReader(app.Page().Probe().PNG())); err != nil {
			t.Fatalf("theme %s PNG decode: %v", themeID, err)
		}

		d := app.Page().Probe().Display()
		if d == nil {
			t.Fatalf("theme %s: nil display", themeID)
		}

		out := map[string][]badgeSample{}
		for i := range d.Ops {
			op := d.Ops[i]
			if op.Kind != layout.DisplayOpText || op.Opacity() <= 0 || op.W <= 0 || op.H <= 0 {
				continue
			}
			if op.Text != "Mk" && op.Text != "Md" && op.Text != "Tx" && op.Text != "Go" && op.Text != "Cs" {
				continue
			}

			owner := -1
			if i < len(d.OpOwners) {
				owner = d.OpOwners[i]
			}
			if owner < 0 || owner >= len(d.Boxes) {
				continue
			}

			box := d.Boxes[owner]
			if box.W <= 0 || box.H <= 0 {
				continue
			}
			spanBox := box
			if box.ParentIndex >= 0 && box.ParentIndex < len(d.Boxes) && d.Boxes[box.ParentIndex].Tag == "span" {
				spanBox = d.Boxes[box.ParentIndex]
			}
			if spanBox.W < 15 || spanBox.H < 15 {
				t.Errorf("theme %s badge %q span box too small: %.1fx%.1f", themeID, op.Text, spanBox.W, spanBox.H)
				continue
			}

			// Find the badge background fill op: either owned by the same box (or
			// parent box) or the tightest DisplayOpFillRect enclosing the glyph box.
			var bgOp *layout.DisplayOp
			bestArea := math.MaxFloat64
			for j := range d.Ops {
				cand := &d.Ops[j]
				if cand.Kind != layout.DisplayOpFillRect || cand.Opacity() <= 0 || cand.W <= 0 || cand.H <= 0 {
					continue
				}
				sameOwner := j < len(d.OpOwners) && (d.OpOwners[j] == owner || d.OpOwners[j] == box.ParentIndex)
				encloses := op.X >= cand.X-1 && op.X+op.W <= cand.X+cand.W+1 &&
					op.Y-op.H >= cand.Y-2 && op.Y <= cand.Y+cand.H+2
				if sameOwner || (encloses && cand.W <= 40 && cand.H <= 40) {
					area := cand.W * cand.H
					if area < bestArea {
						bestArea = area
						bgOp = cand
					}
				}
			}
			if bgOp == nil {
				continue
			}

			out[op.Text] = append(out[op.Text], badgeSample{
				fgLum: relLuminance(op.R, op.G, op.B),
				bgLum: relLuminance(bgOp.R, bgOp.G, bgOp.B),
			})
		}

		return out
	}

	darkBadges := collectBadges("midnight")

	for _, themeID := range []string{"light", "solarized", "ember-light", "mono-light", "tide-light"} {
		lightBadges := collectBadges(themeID)

		for _, label := range []string{"Mk", "Md", "Tx", "Go", "Cs"} {
			samples := lightBadges[label]
			if len(samples) == 0 {
				t.Fatalf("theme %s: missing rendered file icon %q in display ops", themeID, label)
			}

			for idx, s := range samples {
				if s.bgLum <= 0.55 {
					t.Errorf("theme %s badge %q[%d] background luminance %.3f is not light", themeID, label, idx, s.bgLum)
				}
				if s.fgLum >= 0.25 {
					t.Errorf("theme %s badge %q[%d] foreground luminance %.3f is not dark", themeID, label, idx, s.fgLum)
				}
				contrast := (s.bgLum + 0.05) / (s.fgLum + 0.05)
				if contrast < 4.5 {
					t.Errorf("theme %s badge %q[%d] contrast %.2f < 4.5 (bg=%.3f fg=%.3f)", themeID, label, idx, contrast, s.bgLum, s.fgLum)
				}
			}

			if len(darkBadges[label]) > 0 && samples[0].bgLum <= darkBadges[label][0].bgLum {
				t.Errorf("theme %s badge %q bg luminance %.3f <= dark theme %.3f", themeID, label, samples[0].bgLum, darkBadges[label][0].bgLum)
			}
		}
	}
}

func relLuminance(r, g, b float64) float64 {
	lin := func(c float64) float64 {
		if c <= 0.03928 {
			return c / 12.92
		}

		return math.Pow((c+0.055)/1.055, 2.4)
	}

	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}
