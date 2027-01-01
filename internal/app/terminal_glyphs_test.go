package app

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/terminal"
	"github.com/chinmay-sawant/ownframe"
)

// With a symbol font installed, a Powerline separator must no longer paint the
// same picture as "?".
func TestPromptSymbolsUseInstalledFont(t *testing.T) {
	fonts := terminal.SymbolFonts()
	if len(fonts) == 0 {
		t.Skip("no Nerd Font or JetBrains Mono installed")
	}
	t.Log("font:", fonts[0])
	draw := func(text string, paths []string) []byte {
		page, err := ownframe.New(ownframe.Config{
			HTML:      `<body style="margin:0;background:#000;color:#fff;font:32px monospace">` + text,
			Width:     240,
			Height:    48,
			FontPaths: paths,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := page.Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}
		out := page.Testing().PNGWithContext(context.Background())
		if len(out) == 0 {
			t.Fatal("no picture")
		}
		return out
	}
	const symbols = "&#xe0b0;&#xe0b1;&#xe0a0;"
	got := draw(symbols, fonts)
	if bytes.Equal(got, draw("???", fonts)) || bytes.Equal(got, draw(symbols, nil)) {
		t.Fatal("prompt symbols still paint as missing glyphs")
	}
	if !bytes.Equal(draw("code()", fonts), draw("code()", nil)) {
		t.Fatal("the symbol font changed ordinary monospace text")
	}
	if path := os.Getenv("GLYPH_PNG"); path != "" {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
