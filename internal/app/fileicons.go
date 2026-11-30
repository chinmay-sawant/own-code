package app

import "strings"

// The file-type icon set. Every row that shows a file (explorer, tabs, quick
// open, changed files) draws the same two-letter badge, colored by the .lang-*
// rule of its key. A file with a language keeps that language's badge; plain
// files are told apart by name or extension so a lockfile, a license and a
// log do not all read as "Tx".

// fileIcon is the key (the CSS class suffix) and the badge text of one file.
type fileIcon struct {
	Key   string
	Badge string
}

// iconByName covers well-known file names (lower-case).
var iconByName = map[string]fileIcon{
	"license": {"license", "Li"}, "licence": {"license", "Li"}, "copying": {"license", "Li"}, "notice": {"license", "Li"},
	"go.mod": {"mod", "Mo"}, "go.sum": {"mod", "Mo"}, "go.work": {"mod", "Mo"},
	".gitignore": {"git", "Gt"}, ".gitattributes": {"git", "Gt"}, ".gitmodules": {"git", "Gt"}, ".gitkeep": {"git", "Gt"},
	".editorconfig": {"config", "Cf"}, ".prettierrc": {"config", "Cf"}, ".eslintrc": {"config", "Cf"},
	"codeowners": {"config", "Cf"},
}

// iconByExt covers extensions of files that have no highlighter.
var iconByExt = map[string]fileIcon{
	".lock": {"lock", "Lk"}, ".log": {"log", "Lg"}, ".txt": {langPlain, "Tx"},
	".ini": {"config", "Cf"}, ".cfg": {"config", "Cf"}, ".conf": {"config", "Cf"}, ".properties": {"config", "Cf"},
	".xml": {"xml", "Xm"}, ".csv": {"csv", "Cv"}, ".tsv": {"csv", "Cv"},
	".zip": {"archive", "Zp"}, ".tar": {"archive", "Zp"}, ".gz": {"archive", "Zp"}, ".tgz": {"archive", "Zp"}, ".7z": {"archive", "Zp"}, ".rar": {"archive", "Zp"},
	".pdf": {"pdf", "Pd"},
	".exe": {"bin", "Bn"}, ".dll": {"bin", "Bn"}, ".so": {"bin", "Bn"}, ".bin": {"bin", "Bn"}, ".o": {"bin", "Bn"},
	".ttf": {"font", "Ft"}, ".otf": {"font", "Ft"}, ".woff": {"font", "Ft"}, ".woff2": {"font", "Ft"},
	".mp3": {"media", "Md"}, ".wav": {"media", "Md"}, ".mp4": {"media", "Mv"}, ".mov": {"media", "Mv"},
}

// iconFor returns the icon of a file. lang is its highlight language; pass
// languageOf(path) when only the path is known.
func iconFor(path, lang string) fileIcon {
	if lang != "" && lang != langPlain {
		return fileIcon{Key: lang, Badge: languageInfo(lang).Badge}
	}

	name := strings.ToLower(path)
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}

	if icon, ok := iconByName[name]; ok {
		return icon
	}

	if name == ".env" || strings.HasPrefix(name, ".env.") {
		return fileIcon{Key: "env", Badge: "En"}
	}

	if i := strings.LastIndexByte(name, '.'); i > 0 {
		if icon, ok := iconByExt[name[i:]]; ok {
			return icon
		}
	}

	return fileIcon{Key: langPlain, Badge: languageInfo(langPlain).Badge}
}

// lightIconColors are the badge colors of the icon keys added in v0.0.2 for
// the light themes (the dark colors live in base.css). The themes already
// override the older keys by hand.
var lightIconColors = []struct{ key, bg, fg string }{
	{langRust, "#f7e1d3", "#8a3d12"}, {langC, "#dbe8f6", "#1f5a96"}, {langCpp, "#dbe4f6", "#2a4a96"},
	{langJava, "#f7e6d0", "#7d4a0a"}, {langCSharp, "#e8e0f7", "#5b3796"}, {langRuby, "#f9dcdf", "#9b2a38"},
	{langPHP, "#e3e5f8", "#3d4796"}, {langSQL, "#d8efee", "#14625c"}, {langTOML, "#f5ebc9", "#6b5200"},
	{langDockerfile, "#d8eaf5", "#14577a"}, {langMakefile, "#e5eed9", "#466420"}, {langLua, "#dce4f6", "#24448f"},
	{"license", "#f5ebc9", "#6b5200"}, {"mod", "#d5eef2", "#075c70"}, {"git", "#fae0d9", "#9b3c25"},
	{"env", "#e5eed9", "#466420"}, {"config", "#e4e7eb", "#485464"}, {"lock", "#f7e7ce", "#795000"},
	{"log", "#e4e7eb", "#485464"}, {"xml", "#fae3d6", "#8a4417"}, {"csv", "#d8efe8", "#146451"},
	{"archive", "#fde3ee", "#8a3a5a"}, {"pdf", "#f9dcdf", "#9b2a38"}, {"bin", "#e4e7eb", "#485464"},
	{"font", "#eae0f7", "#663994"}, {"media", "#fde3ee", "#8a3a5a"},
}

// lightIconCSS returns the light-theme rules for the icon keys above.
func lightIconCSS() string {
	var b strings.Builder

	for _, c := range lightIconColors {
		b.WriteString("\n.lang-" + c.key + " { background:" + c.bg + " !important; color:" + c.fg + " !important; }")
	}

	return b.String()
}
