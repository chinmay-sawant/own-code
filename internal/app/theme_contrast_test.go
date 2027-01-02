package app

import (
	"math"
	"strconv"
	"testing"
)

func contrastRatio(t *testing.T, a, b string) float64 {
	t.Helper()

	lum := func(hex string) float64 {
		var sum float64

		for i, w := range []float64{0.2126, 0.7152, 0.0722} {
			v, err := strconv.ParseUint(hex[1+i*2:3+i*2], 16, 8)
			if err != nil {
				t.Fatalf("color %q: %v", hex, err)
			}

			c := float64(v) / 255
			if c <= 0.04045 {
				c /= 12.92
			} else {
				c = math.Pow((c+0.055)/1.055, 2.4)
			}

			sum += w * c
		}

		return sum + 0.05
	}

	x, y := lum(a), lum(b)

	return max(x, y) / min(x, y)
}

// The Mono and Tide pairs keep text, syntax and terminal colors readable.
func TestNewThemePairsAreReadable(t *testing.T) {
	t.Parallel()

	found := 0

	for _, theme := range themeCatalog() {
		switch theme.ID {
		case "mono", "mono-light", "tide", "tide-light":
		default:
			continue
		}

		found++

		for _, c := range []string{theme.Text, theme.Muted, theme.Accent, theme.Keyword, theme.Type, theme.Function,
			theme.String, theme.Number, theme.Comment, theme.Operator, theme.Variable} {
			if r := contrastRatio(t, c, theme.Background); r < 4.5 {
				t.Errorf("%s: %s on the editor is %.2f", theme.ID, c, r)
			}
		}

		term := termPaletteFor(theme.ID)
		for i, c := range term.colors {
			// 0 and 8 are the dim slots of a dark terminal.
			if themeIsDark(theme.ID) && (i == 0 || i == 8) {
				continue
			}

			if r := contrastRatio(t, c, term.bg); r < 4 {
				t.Errorf("%s: terminal color %d %s is %.2f", theme.ID, i, c, r)
			}
		}
	}

	if found != 4 {
		t.Fatalf("found %d of the 4 themes", found)
	}
}
