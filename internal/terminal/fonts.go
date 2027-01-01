package terminal

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SymbolFonts returns at most one installed font that draws the Powerline and
// icon characters of themed shell prompts, which the renderer's bundled faces
// lack. A Nerd Font wins; JetBrains Mono, which has the Powerline separators
// only, is the fallback. It returns nil when neither is installed.
func SymbolFonts() []string {
	home, _ := os.UserHomeDir()
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		dirs = []string{
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Windows", "Fonts"),
			filepath.Join(os.Getenv("WINDIR"), "Fonts"),
		}
	case "darwin":
		dirs = []string{filepath.Join(home, "Library", "Fonts"), "/Library/Fonts"}
	default:
		dirs = []string{
			filepath.Join(home, ".local", "share", "fonts"),
			filepath.Join(home, ".fonts"),
			"/usr/local/share/fonts",
			"/usr/share/fonts",
		}
		// Under WSL the prompt font is usually installed on the Windows side.
		wsl, _ := filepath.Glob("/mnt/c/Users/*/AppData/Local/Microsoft/Windows/Fonts")
		dirs = append(append(dirs, wsl...), "/mnt/c/Windows/Fonts")
	}
	return symbolFontsIn(dirs)
}

// symbolFontsIn searches dirs in order and stops at the first Nerd Font.
func symbolFontsIn(dirs []string) []string {
	fallback := ""
	for _, dir := range dirs {
		best, bestScore := "", 0
		_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil // an unreadable or missing folder is not an error
			}
			switch score := symbolFontScore(entry.Name()); {
			case score > bestScore:
				best, bestScore = path, score
			case score < 0 && fallback == "":
				fallback = path
			}
			return nil
		})
		if best != "" {
			return []string{resolveFont(best)}
		}
	}
	if fallback != "" {
		return []string{resolveFont(fallback)}
	}
	return nil
}

// resolveFont follows symlinks: the renderer re-parses a linked font on every
// layout, but caches a regular file.
func resolveFont(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// symbolFontScore ranks a font file by name: positive for a regular Nerd Font
// (higher is better), -1 for the Powerline-only fallback, 0 for anything else.
// Only .ttf is considered; the renderer cannot read CFF outlines.
func symbolFontScore(file string) int {
	name := strings.ToLower(file)
	if !strings.HasSuffix(name, ".ttf") {
		return 0
	}
	name = strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.TrimSuffix(name, ".ttf"))
	for _, style := range []string{"bold", "italic", "oblique", "light", "thin", "medium", "black", "retina", "propo"} {
		if strings.Contains(name, style) {
			return 0
		}
	}
	nerd := strings.Contains(name, "nerd") || strings.Contains(name, "nfmono") ||
		strings.Contains(name, "nfregular") || strings.HasSuffix(name, "nf")
	if !nerd {
		if strings.HasPrefix(name, "jetbrainsmono") {
			return -1
		}
		return 0
	}
	score := 1
	if strings.Contains(name, "mono") { // single-cell icons
		score += 2
	}
	if strings.HasPrefix(name, "symbols") {
		score++
	}
	return score
}
