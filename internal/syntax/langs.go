package syntax

import (
	"regexp"
	"strings"
)

const tabWidth = 4

// Symbol is one outline entry extracted by regex rules.
type Symbol struct {
	Name  string
	Kind  string
	Line  int
	Depth int
}

// Languages added in v0.0.2. Each is one CSpec: a keyword table plus the
// comment and string rules the shared C-family scanner already understands.
const (
	LangRust       = "rust"
	LangC          = "c"
	LangCpp        = "cpp"
	LangJava       = "java"
	LangCSharp     = "csharp"
	LangRuby       = "ruby"
	LangPHP        = "php"
	LangSQL        = "sql"
	LangTOML       = "toml"
	LangDockerfile = "dockerfile"
	LangMakefile   = "makefile"
	LangLua        = "lua"
)

// ExtraLangs lists every language the table below owns.
var ExtraLangs = []string{
	LangRust, LangC, LangCpp, LangJava, LangCSharp, LangRuby, LangPHP,
	LangSQL, LangTOML, LangDockerfile, LangMakefile, LangLua,
}

// ExtraLangInfo is the label and badge for each added language.
var ExtraLangInfo = map[string]LangInfo{
	LangRust:       {Label: "Rust", Badge: "Rs"},
	LangC:          {Label: "C", Badge: "C"},
	LangCpp:        {Label: "C++", Badge: "C+"},
	LangJava:       {Label: "Java", Badge: "Jv"},
	LangCSharp:     {Label: "C#", Badge: "C#"},
	LangRuby:       {Label: "Ruby", Badge: "Rb"},
	LangPHP:        {Label: "PHP", Badge: "Ph"},
	LangSQL:        {Label: "SQL", Badge: "Sq"},
	LangTOML:       {Label: "TOML", Badge: "To"},
	LangDockerfile: {Label: "Dockerfile", Badge: "Dk"},
	LangMakefile:   {Label: "Makefile", Badge: "Mk"},
	LangLua:        {Label: "Lua", Badge: "Lu"},
}

// extraExt maps a lower-case file extension to its language.
var extraExt = map[string]string{
	".rs": LangRust,
	".c":  LangC, ".h": LangC,
	".cc": LangCpp, ".cpp": LangCpp, ".cxx": LangCpp, ".hpp": LangCpp, ".hh": LangCpp, ".hxx": LangCpp,
	".java":    LangJava,
	".cs":      LangCSharp,
	".rb":      LangRuby,
	".php":     LangPHP,
	".sql":     LangSQL,
	".toml":    LangTOML,
	".mk":      LangMakefile,
	".lua":     LangLua,
	".gemspec": LangRuby,
}

// ExtraLanguageOf resolves the added languages by file name. It runs before
// the older rules so "Makefile" and "Dockerfile" reach their own lexers.
func ExtraLanguageOf(name string) (string, bool) {
	switch {
	case name == "makefile" || name == "gnumakefile":
		return LangMakefile, true
	case name == "dockerfile" || strings.HasPrefix(name, "dockerfile.") || strings.HasSuffix(name, ".dockerfile"):
		return LangDockerfile, true
	case name == "rakefile" || name == "gemfile":
		return LangRuby, true
	}

	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		if lang, ok := extraExt[name[i:]]; ok {
			return lang, true
		}
	}

	return "", false
}

// BuildExtraSpec returns the lexical profile of one added language.
func BuildExtraSpec(lang string) CSpec {
	spec := CSpec{Lang: lang, Quotes: []string{"\"", "'"}}

	switch lang {
	case LangRust:
		spec.Keywords = KeywordSet(
			"as", "async", "await", "break", "const", "continue", "crate", "dyn",
			"else", "enum", "extern", "fn", "for", "if", "impl", "in", "let",
			"loop", "match", "mod", "move", "mut", "pub", "ref", "return",
			"self", "Self", "static", "struct", "super", "trait", "type",
			"unsafe", "use", "where", "while",
		)
		spec.Types = KeywordSet("bool", "char", "f32", "f64", "i8", "i16", "i32", "i64", "i128", "isize", "str", "u8", "u16", "u32", "u64", "u128", "usize", "String", "Vec", "Option", "Result", "Box")
		spec.Constants = KeywordSet("true", "false", "None", "Some", "Ok", "Err")
		spec.LineComment = "//"
		spec.BlockComment = true
		spec.Quotes = []string{"\""} // a quote also starts lifetimes ('a), so chars stay plain
		spec.CapTypes = true
		spec.Defs = map[string]string{"fn": ClassFn, "struct": ClassType, "enum": ClassType, "trait": ClassType, "type": ClassType, "mod": ClassType}
		spec.Decorators = true
	case LangC, LangCpp:
		spec.Keywords = KeywordSet(
			"auto", "break", "case", "const", "continue", "default", "do", "else",
			"enum", "extern", "for", "goto", "if", "inline", "register", "return",
			"sizeof", "static", "struct", "switch", "typedef", "union", "volatile", "while",
		)
		spec.Types = KeywordSet("char", "double", "float", "int", "long", "short", "signed", "unsigned", "void", "size_t", "bool", "int8_t", "int16_t", "int32_t", "int64_t", "uint8_t", "uint16_t", "uint32_t", "uint64_t")
		spec.Constants = KeywordSet("NULL", "true", "false")
		spec.LineComment = "//"
		spec.BlockComment = true
		spec.Preproc = true
		spec.Defs = map[string]string{"struct": ClassType, "enum": ClassType, "union": ClassType}

		if lang == LangCpp {
			for _, w := range []string{"catch", "class", "constexpr", "delete", "explicit", "friend", "namespace", "new", "noexcept", "operator", "override", "private", "protected", "public", "template", "this", "throw", "try", "typename", "using", "virtual"} {
				spec.Keywords[w] = true
			}

			spec.Types["string"] = true
			spec.Constants["nullptr"] = true
			spec.Defs["class"] = ClassType
			spec.Defs["namespace"] = ClassType
		}
	case LangJava:
		spec.Keywords = KeywordSet(
			"abstract", "assert", "break", "case", "catch", "class", "continue",
			"default", "do", "else", "enum", "extends", "final", "finally", "for",
			"if", "implements", "import", "instanceof", "interface", "native", "new",
			"package", "private", "protected", "public", "record", "return", "static",
			"super", "switch", "synchronized", "this", "throw", "throws", "try",
			"var", "volatile", "while",
		)
		spec.Types = KeywordSet("boolean", "byte", "char", "double", "float", "int", "long", "short", "void", "String", "Object", "Integer", "List", "Map")
		spec.Constants = KeywordSet("true", "false", "null")
		spec.LineComment = "//"
		spec.BlockComment = true
		spec.Decorators = true
		spec.CapTypes = true
		spec.Defs = map[string]string{"class": ClassType, "interface": ClassType, "enum": ClassType, "record": ClassType}
	case LangCSharp:
		spec.Keywords = KeywordSet(
			"abstract", "as", "async", "await", "base", "break", "case", "catch",
			"class", "const", "continue", "default", "do", "else", "enum", "event",
			"finally", "for", "foreach", "get", "if", "in", "interface", "internal",
			"is", "lock", "namespace", "new", "operator", "out", "override", "params",
			"partial", "private", "protected", "public", "readonly", "ref", "return",
			"sealed", "set", "static", "struct", "switch", "this", "throw", "try",
			"using", "var", "virtual", "void", "while", "yield",
		)
		spec.Types = KeywordSet("bool", "byte", "char", "decimal", "double", "float", "int", "long", "object", "short", "string", "uint", "ulong", "Task", "List", "Dictionary")
		spec.Constants = KeywordSet("true", "false", "null")
		spec.LineComment = "//"
		spec.BlockComment = true
		spec.Preproc = true
		spec.CapTypes = true
		spec.Defs = map[string]string{"class": ClassType, "interface": ClassType, "enum": ClassType, "struct": ClassType, "namespace": ClassType}
	case LangRuby:
		spec.Keywords = KeywordSet(
			"alias", "and", "begin", "break", "case", "class", "def", "defined?",
			"do", "else", "elsif", "end", "ensure", "for", "if", "in", "module",
			"next", "not", "or", "redo", "rescue", "retry", "return", "self",
			"super", "then", "undef", "unless", "until", "when", "while", "yield",
			"require", "require_relative", "attr_accessor", "attr_reader", "attr_writer",
		)
		spec.Constants = KeywordSet("true", "false", "nil")
		spec.HashComment = true
		spec.AtVars = true
		spec.CapTypes = true
		spec.Defs = map[string]string{"def": ClassFn, "class": ClassType, "module": ClassType}
	case LangPHP:
		spec.Keywords = KeywordSet(
			"abstract", "and", "array", "as", "break", "case", "catch", "class",
			"clone", "const", "continue", "declare", "default", "do", "echo", "else",
			"elseif", "extends", "final", "finally", "fn", "for", "foreach", "function",
			"global", "if", "implements", "include", "include_once", "instanceof",
			"interface", "namespace", "new", "or", "private", "protected", "public",
			"require", "require_once", "return", "static", "switch", "throw", "trait",
			"try", "use", "var", "while", "yield",
		)
		spec.Types = KeywordSet("int", "float", "string", "bool", "array", "object", "mixed", "void", "callable", "iterable")
		spec.Constants = KeywordSet("true", "false", "null", "TRUE", "FALSE", "NULL")
		spec.LineComment = "//"
		spec.HashComment = true
		spec.BlockComment = true
		spec.VarSigil = true
		spec.Defs = map[string]string{"function": ClassFn, "class": ClassType, "interface": ClassType, "trait": ClassType}
	case LangSQL:
		spec.FoldCase = true
		spec.Keywords = KeywordSet(
			"add", "all", "alter", "and", "as", "asc", "begin", "between", "by",
			"case", "check", "column", "commit", "constraint", "create", "cross",
			"database", "default", "delete", "desc", "distinct", "drop", "else",
			"end", "exists", "foreign", "from", "full", "function", "group",
			"having", "if", "in", "index", "inner", "insert", "into", "is", "join",
			"key", "left", "like", "limit", "not", "offset", "on", "or", "order",
			"outer", "primary", "procedure", "references", "returns", "right",
			"rollback", "select", "set", "table", "then", "transaction", "trigger",
			"union", "unique", "update", "values", "view", "when", "where", "with",
		)
		spec.Types = KeywordSet("int", "integer", "bigint", "smallint", "serial", "text", "varchar", "char", "boolean", "bool", "date", "time", "timestamp", "numeric", "decimal", "float", "double", "real", "json", "jsonb", "uuid", "blob")
		spec.Constants = KeywordSet("null", "true", "false")
		spec.LineComment = "--"
		spec.BlockComment = true
		spec.Backtick = true
	case LangTOML:
		spec.Constants = KeywordSet("true", "false", "inf", "nan")
		spec.HashComment = true
		spec.Triple = true
	case LangDockerfile:
		spec.FoldCase = true
		spec.Keywords = KeywordSet(
			"add", "arg", "cmd", "copy", "entrypoint", "env", "expose", "from",
			"healthcheck", "label", "maintainer", "onbuild", "run", "shell",
			"stopsignal", "user", "volume", "workdir", "as",
		)
		spec.HashComment = true
		spec.VarSigil = true
	case LangMakefile:
		spec.Keywords = KeywordSet(
			"define", "else", "endef", "endif", "export", "ifdef", "ifeq", "ifndef",
			"ifneq", "include", "-include", "sinclude", "override", "unexport", "vpath",
		)
		spec.Constants = KeywordSet(".PHONY", ".DEFAULT", ".SUFFIXES", ".PRECIOUS")
		spec.HashComment = true
		spec.VarSigil = true
		spec.Quotes = []string{"\"", "'"}
	case LangLua:
		spec.Keywords = KeywordSet(
			"and", "break", "do", "else", "elseif", "end", "for", "function", "goto",
			"if", "in", "local", "not", "or", "repeat", "return", "then", "until", "while",
		)
		spec.Types = KeywordSet("string", "table", "math", "os", "io")
		spec.Constants = KeywordSet("nil", "true", "false")
		spec.LineComment = "--"
		spec.Defs = map[string]string{"function": ClassFn}
	}

	return spec
}

// ScanLineTOML colors a [table] header as one unit and sends everything else
// through the shared scanner.
func ScanLineTOML(spec CSpec, state LineState, line string) ([]Segment, LineState) {
	trimmed := strings.TrimLeft(line, " \t")
	if state.inString == "" && strings.HasPrefix(trimmed, "[") {
		indent := line[:len(line)-len(trimmed)]
		body, comment := trimmed, ""

		if i := strings.Index(trimmed, "#"); i >= 0 {
			body, comment = trimmed[:i], trimmed[i:]
		}

		var segs []Segment
		segs = AddSeg(segs, indent, ClassPlain)
		segs = AddSeg(segs, strings.TrimRight(body, " "), ClassType)
		segs = AddSeg(segs, body[len(strings.TrimRight(body, " ")):], ClassPlain)
		segs = AddSeg(segs, comment, ClassCom)

		return FinishLine(segs), state
	}

	return ScanLineC(spec, state, line)
}

// extraOutlineRules are the definition patterns the Outline panel shows for
// the added languages: the first capture group is the symbol name.
var extraOutlineRules = map[string][]struct {
	re   *regexp.Regexp
	kind string
}{
	LangRust: {
		{regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+|unsafe\s+|const\s+)*fn\s+(\w+)`), "fn"},
		{regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:struct|enum|trait|type|mod)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s*impl(?:<[^>]*>)?\s+(?:\w+(?:<[^>]*>)?\s+for\s+)?(\w+)`), "type"},
	},
	LangC: {
		{regexp.MustCompile(`^(?:struct|enum|union)\s+(\w+)\s*\{?`), "type"},
		{regexp.MustCompile(`^[A-Za-z_][\w\s\*]*?\b(\w+)\s*\([^;]*\)\s*\{?\s*$`), "fn"},
	},
	LangJava: {
		{regexp.MustCompile(`^\s*(?:(?:public|private|protected|abstract|final|static|sealed)\s+)*(?:class|interface|enum|record)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s+(?:(?:public|private|protected|static|final|abstract|synchronized)\s+)+[\w<>\[\],\s]+?\s(\w+)\s*\([^;]*\)\s*(?:throws [\w,\s.]+)?\{?\s*$`), "fn"},
	},
	LangCSharp: {
		{regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|abstract|sealed|static|partial)\s+)*(?:class|interface|enum|struct|record)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s+(?:(?:public|private|protected|internal|static|virtual|override|async)\s+)+[\w<>\[\],\s?]+?\s(\w+)\s*\([^;]*\)\s*\{?\s*$`), "fn"},
	},
	LangRuby: {
		{regexp.MustCompile(`^\s*(?:class|module)\s+([\w:]+)`), "type"},
		{regexp.MustCompile(`^\s*def\s+(?:self\.)?([\w?!=]+)`), "fn"},
	},
	LangPHP: {
		{regexp.MustCompile(`^\s*(?:abstract\s+|final\s+)?(?:class|interface|trait)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|abstract|final)\s+)*function\s+&?(\w+)`), "fn"},
	},
	LangSQL: {
		{regexp.MustCompile(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:temp(?:orary)?\s+)?(?:table|view|materialized\s+view)\s+(?:if\s+not\s+exists\s+)?([\w."]+)`), "type"},
		{regexp.MustCompile(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:function|procedure|trigger|index)\s+(?:if\s+not\s+exists\s+)?([\w."]+)`), "fn"},
	},
	LangDockerfile: {
		{regexp.MustCompile(`(?i)^\s*from\s+\S+(?:\s+as\s+(\w+))`), "type"},
	},
	LangMakefile: {
		{regexp.MustCompile(`^([A-Za-z0-9_.%/-]+)\s*:(?:[^=]|$)`), "fn"},
	},
	LangLua: {
		{regexp.MustCompile(`^\s*(?:local\s+)?function\s+([\w.:]+)`), "fn"},
	},
	LangTOML: {
		{regexp.MustCompile(`^\s*\[\[?([^\]]+)\]\]?`), "type"},
	},
}

// IndentDepth counts the leading indent in units of width spaces. A tab counts
// as tabWidth (4) so tab-indented files depth like their expanded form.
func IndentDepth(line string, width int) int {
	if width < 1 {
		width = tabWidth
	}

	cells := 0
	for _, r := range line {
		switch r {
		case ' ':
			cells++
		case '\t':
			cells += tabWidth
		default:
			return cells / width
		}
	}

	return cells / width
}

// OutlineExtra lists definitions for the added languages with the patterns
// above. C++ shares the C rules plus classes and namespaces.
func OutlineExtra(lang string, lines []string) []Symbol {
	rules := extraOutlineRules[lang]

	if lang == LangCpp {
		rules = append(append(rules, extraOutlineRules[LangC]...), struct {
			re   *regexp.Regexp
			kind string
		}{regexp.MustCompile(`^\s*(?:class|namespace)\s+(\w+)`), "type"})
	}

	var out []Symbol
	for i, line := range lines {
		for _, rule := range rules {
			if m := rule.re.FindStringSubmatch(line); len(m) > 1 && m[1] != "" {
				out = append(out, Symbol{
					Name:  m[1],
					Kind:  rule.kind,
					Line:  i,
					Depth: IndentDepth(line, tabWidth),
				})

				break
			}
		}
	}

	return out
}
