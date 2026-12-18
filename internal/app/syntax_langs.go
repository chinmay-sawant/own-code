package app

import "github.com/chinmay-sawant/own-code/internal/syntax"

const (
	langRust       = syntax.LangRust
	langC          = syntax.LangC
	langCpp        = syntax.LangCpp
	langJava       = syntax.LangJava
	langCSharp     = syntax.LangCSharp
	langRuby       = syntax.LangRuby
	langPHP        = syntax.LangPHP
	langSQL        = syntax.LangSQL
	langTOML       = syntax.LangTOML
	langDockerfile = syntax.LangDockerfile
	langMakefile   = syntax.LangMakefile
	langLua        = syntax.LangLua
)

var (
	extraLangs    = syntax.ExtraLangs
	extraLangInfo = syntax.ExtraLangInfo
)

func outlineExtra(lang string, lines []string, rows []symbolRow) []symbolRow {
	for _, sym := range syntax.OutlineExtra(lang, lines) {
		rows = appendSymbol(rows, sym.Name, sym.Kind, sym.Line, sym.Depth)
	}

	return rows
}
