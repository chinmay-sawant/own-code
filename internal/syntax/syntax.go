// Package syntax provides lexical highlighting and incremental line-level
// token caching for source files, diffs, and markup.
package syntax

import (
	"path/filepath"
	"strings"
	"unicode"
)

// Segment is one run of source text with one highlight class. Templates print
// it as <span class="t-{{.Class}}">{{.Text}}</span>; every value is a plain
// string, so html/template escapes it. Terminal rows reuse it with LinkPath
// set for clickable file locations.
type Segment struct {
	Text     string
	Class    string
	LinkPath string
	LinkLine int
	LinkCol  int
}

const (
	ClassPlain = "plain"
	ClassKw    = "kw"
	ClassType  = "type"
	ClassFn    = "fn"
	ClassStr   = "str"
	ClassNum   = "num"
	ClassCom   = "com"
	ClassOp    = "op"
	ClassPunc  = "punc"
	ClassVar   = "var"
	ClassLit   = "lit"
	ClassDec   = "dec"
	ClassTag   = "tag"
	ClassAttr  = "attr"
	ClassVal   = "val"
	ClassMeta  = "meta"
	ClassH1    = "h1"
	ClassH2    = "h2"
	ClassH3    = "h3"
	ClassH4    = "h4"
	ClassH5    = "h5"
	ClassH6    = "h6"
	ClassBold  = "bold"
	ClassItal  = "ital"
	ClassCode  = "code"
	ClassLink  = "link"
	ClassQuote = "quote"
	ClassHR    = "hr"
)

const (
	LangGo       = "go"
	LangPython   = "python"
	LangJS       = "javascript"
	LangMarkdown = "markdown"
	LangCSS      = "css"
	LangJSON     = "json"
	LangHTML     = "html"
	LangYAML     = "yaml"
	LangShell    = "shell"
	LangPlain    = "plain"
	LangImage    = "image"
)

// LangInfo is the label and the two-letter badge for one language.
type LangInfo struct {
	Label string
	Badge string
}

// IsImagePath reports whether path names an image format supported by the viewer.
func IsImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".svg":
		return true
	default:
		return false
	}
}

// LanguageOf maps a path to the language the viewer highlights. Unknown text
// files use the plain tokenizer; binary files never reach this function.
func LanguageOf(path string) string {
	name := strings.ToLower(path)

	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}

	if lang, ok := ExtraLanguageOf(name); ok {
		return lang
	}

	switch {
	case IsImagePath(name):
		return LangImage
	case strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".mod") || strings.HasSuffix(name, ".sum"):
		if strings.HasSuffix(name, ".mod") || strings.HasSuffix(name, ".sum") {
			return LangPlain
		}

		return LangGo
	case strings.HasSuffix(name, ".py") || strings.HasSuffix(name, ".pyi"):
		return LangPython
	case strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".mjs") ||
		strings.HasSuffix(name, ".cjs") || strings.HasSuffix(name, ".jsx") ||
		strings.HasSuffix(name, ".ts") || strings.HasSuffix(name, ".tsx"):
		return LangJS
	case strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".markdown"):
		return LangMarkdown
	case strings.HasSuffix(name, ".css") || strings.HasSuffix(name, ".scss"):
		return LangCSS
	case strings.HasSuffix(name, ".json"):
		return LangJSON
	case strings.HasSuffix(name, ".html") || strings.HasSuffix(name, ".htm"):
		return LangHTML
	case strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml"):
		return LangYAML
	case strings.HasSuffix(name, ".sh") || strings.HasSuffix(name, ".bash") || name == "makefile":
		return LangShell
	default:
		return LangPlain
	}
}

// LanguageInfo is the display label and badge for a language key.
func LanguageInfo(lang string) LangInfo {
	switch lang {
	case LangGo:
		return LangInfo{Label: "Go", Badge: "Go"}
	case LangPython:
		return LangInfo{Label: "Python", Badge: "Py"}
	case LangJS:
		return LangInfo{Label: "JavaScript", Badge: "JS"}
	case LangMarkdown:
		return LangInfo{Label: "Markdown", Badge: "Md"}
	case LangCSS:
		return LangInfo{Label: "CSS", Badge: "Cs"}
	case LangJSON:
		return LangInfo{Label: "JSON", Badge: "{}"}
	case LangHTML:
		return LangInfo{Label: "HTML", Badge: "<>"}
	case LangYAML:
		return LangInfo{Label: "YAML", Badge: "Ya"}
	case LangShell:
		return LangInfo{Label: "Shell", Badge: "Sh"}
	case LangImage:
		return LangInfo{Label: "Image", Badge: "Img"}
	default:
		if info, ok := ExtraLangInfo[lang]; ok {
			return info
		}

		return LangInfo{Label: "Plain text", Badge: "Tx"}
	}
}

// LineState captures the cross-line scanner continuation state.
type LineState struct {
	// C-family (Go, Python, JS)
	inBlock   bool
	inString  string
	pending   string
	funcAwait bool
	paren     int

	// Markdown
	inFence bool
	inFront bool

	// CSS
	mode      string
	container bool

	// HTML & CSS
	inComment  bool
	inTag      bool
	htmlRawTag string
}

// InitialLineState returns the starting scanner state for a language.
func InitialLineState(lang string) LineState {
	if lang == LangCSS {
		return LineState{mode: "selector"}
	}

	return LineState{}
}

// Cache stores line-level cached tokens and continuation states
// to allow fast incremental re-tokenization during editing.
type Cache struct {
	Lang       string
	Lines      []string
	TokenCache [][]Segment
	States     []LineState
	Dirty      map[int]bool
}

// NewCache constructs an empty Cache for a language.
func NewCache(lang string) *Cache {
	return &Cache{
		Lang:  lang,
		Dirty: make(map[int]bool),
	}
}

// MarkDirty records that a source line has been edited.
func (c *Cache) MarkDirty(line int) {
	if c.Dirty == nil {
		c.Dirty = make(map[int]bool)
	}

	c.Dirty[line] = true
}

// Tokenize tokenizes lines incrementally, reusing cached tokens for lines that
// did not change and whose starting state was not altered by earlier edits.
func (c *Cache) Tokenize(lines []string) [][]Segment {
	n := len(lines)
	if n == 0 {
		c.Lines = nil
		c.TokenCache = nil
		c.States = nil
		c.Dirty = make(map[int]bool)

		return nil
	}

	// Line count changed: reuse common clean prefix and tokenize suffix.
	if len(c.Lines) != n {
		firstDiff := 0
		for firstDiff < len(c.Lines) && firstDiff < n && c.Lines[firstDiff] == lines[firstDiff] {
			firstDiff++
		}

		newLines := make([]string, n)
		copy(newLines, lines)
		newTokenCache := make([][]Segment, n)
		newStates := make([]LineState, n)

		if firstDiff > 0 {
			copy(newTokenCache[:firstDiff], c.TokenCache[:firstDiff])
			copy(newStates[:firstDiff], c.States[:firstDiff])
		}

		st := InitialLineState(c.Lang)
		if firstDiff > 0 {
			prev := firstDiff - 1
			if prev < len(lines) && prev < len(c.States) {
				st = c.States[prev]
				_, st = ScanLineWithState(c.Lang, st, prev, lines[prev])
			}
		}

		for i := firstDiff; i < n; i++ {
			newStates[i] = st
			segs, next := ScanLineWithState(c.Lang, st, i, lines[i])
			newTokenCache[i] = segs
			st = next
		}

		c.Lines = newLines
		c.TokenCache = newTokenCache
		c.States = newStates
		c.Dirty = make(map[int]bool)

		out := make([][]Segment, n)
		copy(out, c.TokenCache)

		return out
	}

	// Same line count: find first dirty or modified line.
	firstDirty := -1
	for i, line := range lines {
		if (c.Dirty != nil && c.Dirty[i]) || line != c.Lines[i] {
			firstDirty = i

			break
		}
	}

	if firstDirty < 0 {
		// Fast path: entire file matches cache.
		out := make([][]Segment, n)
		copy(out, c.TokenCache)

		return out
	}

	// Incremental re-tokenization starting at firstDirty. Clean lines whose
	// starting state still matches the cached state keep their tokens, and
	// scanning continues past them: a later non-contiguous dirty line must
	// still be rescanned even when an earlier dirty run has resynced.
	st := c.States[firstDirty]
	for i := firstDirty; i < n; i++ {
		isDirty := (c.Dirty != nil && c.Dirty[i]) || lines[i] != c.Lines[i] || c.States[i] != st
		if !isDirty {
			// Clean line: advance to the next line's cached starting
			// state, or scan for the end state on the last line.
			if i+1 < n {
				st = c.States[i+1]
			} else {
				_, st = ScanLineWithState(c.Lang, st, i, lines[i])
			}

			continue
		}

		c.States[i] = st
		c.Lines[i] = lines[i]
		segs, next := ScanLineWithState(c.Lang, st, i, lines[i])
		c.TokenCache[i] = segs
		st = next
	}

	c.Dirty = make(map[int]bool)

	out := make([][]Segment, n)
	copy(out, c.TokenCache)

	return out
}

// ScanLineWithState highlights one line in any supported language given its continuation state.
func ScanLineWithState(lang string, state LineState, li int, line string) ([]Segment, LineState) {
	switch lang {
	case LangGo, LangPython, LangJS:
		return ScanLineC(CSpecFor(lang), state, line)
	case LangTOML:
		return ScanLineTOML(CSpecFor(lang), state, line)
	case LangRust, LangC, LangCpp, LangJava, LangCSharp, LangRuby, LangPHP, LangSQL, LangDockerfile, LangMakefile, LangLua:
		return ScanLineC(CSpecFor(lang), state, line)
	case LangMarkdown:
		return ScanLineMarkdown(li, state, line)
	case LangCSS:
		return ScanLineCSS(state, line)
	case LangHTML:
		return ScanLineHTML(state, line)
	case LangJSON:
		return ScanLineJSON(line), LineState{}
	case LangYAML:
		return ScanLineYAML(line), LineState{}
	case LangShell:
		return ScanLineShell(line), LineState{}
	default:
		return FinishLine([]Segment{{Text: line, Class: ClassPlain}}), LineState{}
	}
}

// Tokenize splits every line into highlighted segments. Each call tokenizes
// from scratch with a fresh cache, so concurrent callers share no state.
func Tokenize(lang string, lines []string) [][]Segment {
	return NewCache(lang).Tokenize(lines)
}

// HighlightLine tokenizes one line on its own. Diff rows use it because a
// unified diff interleaves lines from different sides of the file.
func HighlightLine(lang, text string) []Segment {
	if text == "" {
		return []Segment{{Text: " ", Class: ClassPlain}}
	}

	segs, _ := ScanLineWithState(lang, InitialLineState(lang), 0, text)

	return FinishLine(segs)
}

// AddSeg appends text with a class, merging with the previous run when the
// class matches. A trailing space moves to the next run: the shaper trims a
// space at the end of a run, so "Service string" would print as
// "Servicestring" when the type starts a new run.
func AddSeg(dst []Segment, text, class string) []Segment {
	if text == "" {
		return dst
	}

	if n := len(dst); n > 0 && dst[n-1].Class == class {
		dst[n-1].Text += text

		return dst
	}

	if n := len(dst); n > 0 {
		text = ShiftTrailing(dst, n-1, text)
	}

	return append(dst, Segment{Text: text, Class: class})
}

// ShiftTrailing moves the spaces at the end of segment i to the front of the
// next text. It returns the next text with the spaces prepended.
func ShiftTrailing(segs []Segment, i int, next string) string {
	text := segs[i].Text
	trimmed := strings.TrimRight(text, " ")
	if trimmed == text {
		return next
	}

	segs[i].Text = trimmed

	return text[len(trimmed):] + next
}

// ShiftAll applies the trailing-space shift rule between every pair of runs.
func ShiftAll(segs []Segment) []Segment {
	for i := 0; i+1 < len(segs); i++ {
		segs[i+1].Text = ShiftTrailing(segs, i, segs[i+1].Text)
	}

	return segs
}

// FinishLine keeps an empty line visible with one space.
func FinishLine(segs []Segment) []Segment {
	if len(segs) == 0 {
		return []Segment{{Text: " ", Class: ClassPlain}}
	}

	return segs
}

// KeywordSet builds a lookup from a list, so no package-level map is needed.
func KeywordSet(words ...string) map[string]bool {
	set := make(map[string]bool, len(words))

	for _, word := range words {
		set[word] = true
	}

	return set
}

// CSpec is the shared lexical profile for C-family and scripting languages.
type CSpec struct {
	Lang         string
	Keywords     map[string]bool
	Types        map[string]bool
	Constants    map[string]bool
	LineComment  string
	BlockComment bool
	Quotes       []string
	Backtick     bool
	Triple       bool
	HashComment  bool
	Decorators   bool
	FoldCase     bool              // keywords match case-insensitively (SQL, Dockerfile)
	Preproc      bool              // a leading # line is a preprocessor directive
	VarSigil     bool              // $name and $(NAME) are variables
	AtVars       bool              // @name is an instance variable, not an annotation
	CapTypes     bool              // Capitalized identifiers read as types
	Defs         map[string]string // keyword -> class of the name that follows
}

// cSpecCache holds one immutable spec per C-family language.
var cSpecCache = map[string]CSpec{}

func init() {
	for _, lang := range []string{LangGo, LangPython, LangJS} {
		cSpecCache[lang] = BuildCSpec(lang)
	}

	for _, lang := range ExtraLangs {
		cSpecCache[lang] = BuildExtraSpec(lang)
	}
}

// CSpecFor returns the shared keyword sets and comment rules for one
// C-family language. Unknown languages get an empty spec.
func CSpecFor(lang string) CSpec {
	if spec, ok := cSpecCache[lang]; ok {
		return spec
	}
	return CSpec{Lang: lang}
}

// BuildCSpec constructs the keyword sets and comment rules for Go, Python, or JS.
func BuildCSpec(lang string) CSpec {
	spec := CSpec{Lang: lang}

	switch lang {
	case LangGo:
		spec.Keywords = KeywordSet(
			"break", "case", "chan", "const", "continue", "default", "defer",
			"else", "fallthrough", "for", "func", "go", "goto", "if", "import",
			"interface", "map", "package", "range", "return", "select", "struct",
			"switch", "type", "var",
		)
		spec.Types = KeywordSet(
			"any", "bool", "byte", "complex64", "complex128", "error", "float32",
			"float64", "int", "int8", "int16", "int32", "int64", "rune", "string",
			"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		)
		spec.Constants = KeywordSet("true", "false", "nil", "iota")
		spec.LineComment = "//"
		spec.BlockComment = true
		spec.Quotes = []string{"\"", "'"}
		spec.Backtick = true
	case LangPython:
		spec.Keywords = KeywordSet(
			"and", "as", "assert", "async", "await", "break", "class", "continue",
			"def", "del", "elif", "else", "except", "finally", "for", "from",
			"global", "if", "import", "in", "is", "lambda", "nonlocal", "not",
			"or", "pass", "raise", "return", "try", "while", "with", "yield",
		)
		spec.Types = KeywordSet("bool", "bytes", "dict", "float", "frozenset", "int", "list", "object", "set", "str", "tuple")
		spec.Constants = KeywordSet("None", "True", "False")
		spec.HashComment = true
		spec.Quotes = []string{"\"", "'"}
		spec.Triple = true
		spec.Decorators = true
	case LangJS:
		spec.Keywords = KeywordSet(
			"async", "await", "break", "case", "catch", "class", "const",
			"continue", "debugger", "default", "delete", "do", "else", "export",
			"extends", "finally", "for", "from", "function", "get", "if",
			"import", "in", "instanceof", "let", "new", "of", "return", "set",
			"static", "switch", "throw", "try", "typeof", "var", "void", "while",
			"with", "yield",
		)
		spec.Types = KeywordSet("Array", "Boolean", "Date", "Error", "Map", "Number", "Object", "Promise", "RegExp", "Set", "String")
		spec.Constants = KeywordSet("true", "false", "null", "undefined", "NaN", "Infinity")
		spec.LineComment = "//"
		spec.BlockComment = true
		spec.Quotes = []string{"\"", "'"}
		spec.Backtick = true
	}

	return spec
}

// cState carries the tokens that a line break does not end.
type cState struct {
	spec      CSpec
	inBlock   bool
	inString  string
	pending   string
	funcAwait bool
	paren     int
}

// ScanLineC tokenizes one line using C-family lexical rules.
func ScanLineC(spec CSpec, state LineState, line string) ([]Segment, LineState) {
	st := cState{
		spec:      spec,
		inBlock:   state.inBlock,
		inString:  state.inString,
		pending:   state.pending,
		funcAwait: state.funcAwait,
		paren:     state.paren,
	}
	segs := FinishLine(st.scanLine([]rune(line)))
	next := LineState{
		inBlock:   st.inBlock,
		inString:  st.inString,
		pending:   st.pending,
		funcAwait: st.funcAwait,
		paren:     st.paren,
	}

	return segs, next
}

// scanLine tokenizes one line and keeps block comments, multiline strings,
// and the name-after-keyword state across calls.
func (st *cState) scanLine(r []rune) []Segment {
	var segs []Segment

	i := 0
	for i < len(r) {
		if st.inString != "" {
			end := IndexRunes(r, i, st.inString, st.spec.Lang != LangGo)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassStr)

				return segs
			}

			segs = AddSeg(segs, string(r[i:end+len([]rune(st.inString))]), ClassStr)
			i = end + len([]rune(st.inString))
			st.inString = ""

			continue
		}

		if st.inBlock {
			end := IndexRunes(r, i, "*/", false)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassCom)

				return segs
			}

			segs = AddSeg(segs, string(r[i:end+len("*/")]), ClassCom)
			i = end + len("*/")
			st.inBlock = false

			continue
		}

		if delim := st.openString(r, i); delim != "" {
			segs, i = st.scanString(segs, r, i, delim)

			continue
		}

		c := r[i]

		switch {
		case unicode.IsSpace(c):
			j := i + 1
			for j < len(r) && unicode.IsSpace(r[j]) {
				j++
			}

			segs = AddSeg(segs, string(r[i:j]), ClassPlain)
			i = j
		case st.spec.LineComment != "" && HasRunes(r, i, st.spec.LineComment):
			segs = AddSeg(segs, string(r[i:]), ClassCom)

			return segs
		case st.spec.Preproc && c == '#' && strings.TrimSpace(string(r[:i])) == "":
			segs = AddSeg(segs, string(r[i:]), ClassMeta)

			return segs
		case st.spec.HashComment && c == '#':
			segs = AddSeg(segs, string(r[i:]), ClassCom)

			return segs
		case st.spec.BlockComment && HasRunes(r, i, "/*"):
			end := IndexRunes(r, i+len("/*"), "*/", false)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassCom)
				st.inBlock = true

				return segs
			}

			segs = AddSeg(segs, string(r[i:end+len("*/")]), ClassCom)
			i = end + len("*/")
		case (st.spec.Decorators || st.spec.AtVars) && c == '@':
			j := i + 1
			for j < len(r) && (IsIdentRune(r[j]) || r[j] == '.' || r[j] == '@') {
				j++
			}

			class := ClassDec
			if st.spec.AtVars {
				class = ClassVar
			}

			segs = AddSeg(segs, string(r[i:j]), class)
			i = j
		case unicode.IsDigit(c) || (c == '.' && i+1 < len(r) && unicode.IsDigit(r[i+1])):
			j := ScanNumber(r, i)
			segs = AddSeg(segs, string(r[i:j]), ClassNum)
			i = j
		case IsIdentStart(c):
			j := i + 1
			for j < len(r) && IsIdentRune(r[j]) {
				j++
			}

			word := string(r[i:j])

			if st.spec.VarSigil && word == "$" && j < len(r) && (r[j] == '(' || r[j] == '{') {
				closer := ')'
				if r[j] == '{' {
					closer = '}'
				}

				k := j + 1
				for k < len(r) && r[k] != closer {
					k++
				}

				if k < len(r) {
					k++
				}

				segs = AddSeg(segs, string(r[i:k]), ClassVar)
				i = k

				continue
			}

			segs = AddSeg(segs, word, st.classify(word))
			i = j
		case strings.ContainsRune("+-*/%=<>!&|^~?:", c):
			segs = AddSeg(segs, string(c), ClassOp)
			i++
		case strings.ContainsRune("()[]{}.,;", c):
			if st.funcAwait {
				switch c {
				case '(':
					st.paren++
				case ')':
					if st.paren > 0 {
						st.paren--
					}
				}
			}

			if strings.ContainsRune("(={[,;", c) && st.pending != "" {
				st.pending = ""
			}

			segs = AddSeg(segs, string(c), ClassPunc)
			i++
		default:
			segs = AddSeg(segs, string(c), ClassPlain)
			i++
		}
	}

	return segs
}

// classify returns the class for one identifier and advances the
// name-after-keyword state.
func (st *cState) classify(word string) string {
	if st.pending != "" {
		class := st.pending
		st.pending = ""

		return class
	}

	if st.spec.VarSigil && strings.HasPrefix(word, "$") {
		return ClassVar
	}

	key := word
	if st.spec.FoldCase {
		key = strings.ToLower(word)
	}

	if st.spec.Keywords[key] {
		if class := st.spec.Defs[key]; class != "" {
			st.pending = class
		}

		switch {
		case st.spec.Lang == LangGo && word == "func":
			st.funcAwait = true
			st.paren = 0
		case st.spec.Lang == LangGo && word == "type":
			st.pending = ClassType
		case st.spec.Lang == LangPython && word == "def":
			st.pending = ClassFn
		case st.spec.Lang == LangPython && word == "class":
			st.pending = ClassType
		case st.spec.Lang == LangJS && word == "function":
			st.pending = ClassFn
		case st.spec.Lang == LangJS && word == "class":
			st.pending = ClassType
		case st.spec.Lang == LangJS && (word == "const" || word == "let" || word == "var"):
			st.pending = ClassVar
		}

		return ClassKw
	}

	if st.funcAwait && st.paren == 0 {
		st.funcAwait = false

		return ClassFn
	}

	if st.spec.Types[key] {
		return ClassType
	}

	if st.spec.Constants[key] || st.spec.Constants[word] {
		return ClassLit
	}

	if st.spec.CapTypes && isCapitalized(word) {
		return ClassType
	}

	return ClassPlain
}

// isCapitalized reports an identifier like "Parser": an upper-case first
// letter and at least one lower-case letter (so ALL_CAPS constants stay plain).
func isCapitalized(word string) bool {
	runes := []rune(word)
	if len(runes) < 2 || !unicode.IsUpper(runes[0]) {
		return false
	}

	for _, r := range runes[1:] {
		if unicode.IsLower(r) {
			return true
		}
	}

	return false
}

// scanString consumes one string that starts at i with delim. A Go raw string
// and a Python triple-quoted string can span lines; a single-quoted string
// ends at the line end.
func (st *cState) scanString(segs []Segment, r []rune, i int, delim string) ([]Segment, int) {
	multiline := delim == "`" || len(delim) > 1
	escapes := delim != "`"

	end := IndexRunes(r, i+len([]rune(delim)), delim, escapes)
	if end < 0 {
		segs = AddSeg(segs, string(r[i:]), ClassStr)
		if multiline {
			st.inString = delim
		}

		return segs, len(r)
	}

	segs = AddSeg(segs, string(r[i:end+len([]rune(delim))]), ClassStr)

	return segs, end + len([]rune(delim))
}

// openString reports the opening delimiter at i, or "" when the rune does not
// start a string. Triple quotes win over a single quote.
func (st *cState) openString(r []rune, i int) string {
	if st.spec.Backtick && r[i] == '`' {
		return "`"
	}

	if st.spec.Triple {
		for _, q := range []string{"\"\"\"", "'''"} {
			if HasRunes(r, i, q) {
				return q
			}
		}
	}

	for _, q := range st.spec.Quotes {
		if HasRunes(r, i, q) {
			return q
		}
	}

	return ""
}

// ScanNumber returns the end of one number literal.
func ScanNumber(r []rune, i int) int {
	j := i

	if r[j] == '0' && j+1 < len(r) {
		next := unicode.ToLower(r[j+1])
		if next == 'x' || next == 'b' || next == 'o' {
			j += 2
			for j < len(r) && (unicode.IsDigit(r[j]) || unicode.IsLetter(r[j]) || r[j] == '_') {
				j++
			}

			return j
		}
	}

	for j < len(r) && (unicode.IsDigit(r[j]) || r[j] == '_') {
		j++
	}

	if j < len(r) && r[j] == '.' {
		j++

		for j < len(r) && (unicode.IsDigit(r[j]) || r[j] == '_') {
			j++
		}
	}

	if j < len(r) && (r[j] == 'e' || r[j] == 'E') {
		k := j + 1
		if k < len(r) && (r[k] == '+' || r[k] == '-') {
			k++
		}

		if k < len(r) && unicode.IsDigit(r[k]) {
			j = k
			for j < len(r) && unicode.IsDigit(r[j]) {
				j++
			}
		}
	}

	for j < len(r) && (r[j] == 'i' || r[j] == 'j' || r[j] == 'n') {
		j++
	}

	return j
}

// IsIdentStart reports whether r can begin an identifier.
func IsIdentStart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

// IsIdentRune reports whether r can continue an identifier.
func IsIdentRune(r rune) bool {
	return IsIdentStart(r) || unicode.IsDigit(r)
}

// HasRunes reports whether r[i:] starts with prefix.
func HasRunes(r []rune, i int, prefix string) bool {
	p := []rune(prefix)
	if i+len(p) > len(r) {
		return false
	}

	for k, c := range p {
		if r[i+k] != c {
			return false
		}
	}

	return true
}

// IndexRunes returns the index of needle at or after start, or -1. When
// escapes is true, a backslash skips the next rune.
func IndexRunes(r []rune, start int, needle string, escapes bool) int {
	n := []rune(needle)

	for i := start; i+len(n) <= len(r); i++ {
		if escapes && r[i] == '\\' {
			i++

			continue
		}

		match := true

		for k, c := range n {
			if r[i+k] != c {
				match = false

				break
			}
		}

		if match {
			return i
		}
	}

	return -1
}
