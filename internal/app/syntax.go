package app

import "github.com/chinmay-sawant/own-code/internal/syntax"

// segment is one run of source text with one highlight class.
type segment = syntax.Segment

const (
	classPlain = syntax.ClassPlain
	classKw    = syntax.ClassKw
	classType  = syntax.ClassType
	classFn    = syntax.ClassFn
	classStr   = syntax.ClassStr
	classNum   = syntax.ClassNum
	classCom   = syntax.ClassCom
	classOp    = syntax.ClassOp
	classPunc  = syntax.ClassPunc
	classVar   = syntax.ClassVar
	classLit   = syntax.ClassLit
	classDec   = syntax.ClassDec
	classTag   = syntax.ClassTag
	classAttr  = syntax.ClassAttr
	classVal   = syntax.ClassVal
	classMeta  = syntax.ClassMeta
	classH1    = syntax.ClassH1
	classH2    = syntax.ClassH2
	classH3    = syntax.ClassH3
	classH4    = syntax.ClassH4
	classH5    = syntax.ClassH5
	classH6    = syntax.ClassH6
	classBold  = syntax.ClassBold
	classItal  = syntax.ClassItal
	classCode  = syntax.ClassCode
	classLink  = syntax.ClassLink
	classQuote = syntax.ClassQuote
	classHR    = syntax.ClassHR
)

const (
	langGo       = syntax.LangGo
	langPython   = syntax.LangPython
	langJS       = syntax.LangJS
	langMarkdown = syntax.LangMarkdown
	langCSS      = syntax.LangCSS
	langJSON     = syntax.LangJSON
	langHTML     = syntax.LangHTML
	langYAML     = syntax.LangYAML
	langShell    = syntax.LangShell
	langPlain    = syntax.LangPlain
	langImage    = syntax.LangImage
)

// langInfo is the label and the two-letter badge for one language.
type langInfo = syntax.LangInfo

func languageOf(path string) string     { return syntax.LanguageOf(path) }
func languageInfo(lang string) langInfo { return syntax.LanguageInfo(lang) }

// lineState captures the cross-line scanner continuation state.
type lineState = syntax.LineState

// syntaxCache stores line-level cached tokens and continuation states
// to allow fast incremental re-tokenization during editing.
type syntaxCache struct {
	lang       string
	lines      []string
	tokenCache [][]segment
	states     []lineState
	dirty      map[int]bool
}

func newSyntaxCache(lang string) *syntaxCache {
	return &syntaxCache{
		lang:  lang,
		dirty: make(map[int]bool),
	}
}

func (c *syntaxCache) markDirty(line int) {
	if c.dirty == nil {
		c.dirty = make(map[int]bool)
	}

	c.dirty[line] = true
}

func (c *syntaxCache) tokenize(lines []string) [][]segment {
	sc := syntax.Cache{
		Lang:       c.lang,
		Lines:      c.lines,
		TokenCache: c.tokenCache,
		States:     c.states,
		Dirty:      c.dirty,
	}
	out := sc.Tokenize(lines)
	c.lines = sc.Lines
	c.tokenCache = sc.TokenCache
	c.states = sc.States
	c.dirty = sc.Dirty

	return out
}

func scanLineWithState(lang string, state lineState, li int, line string) ([]segment, lineState) {
	return syntax.ScanLineWithState(lang, state, li, line)
}

func tokenize(lang string, lines []string) [][]segment { return syntax.Tokenize(lang, lines) }
func highlightLine(lang, text string) []segment        { return syntax.HighlightLine(lang, text) }
func addSeg(dst []segment, text, class string) []segment {
	return syntax.AddSeg(dst, text, class)
}
func finishLine(segs []segment) []segment { return syntax.FinishLine(segs) }
func isIdentRune(r rune) bool             { return syntax.IsIdentRune(r) }
