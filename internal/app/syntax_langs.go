package app

import (
	"regexp"
	"strings"
)

// Languages added in v0.0.2. Each is one cSpec: a keyword table plus the
// comment and string rules the shared C-family scanner already understands.
const (
	langRust       = "rust"
	langC          = "c"
	langCpp        = "cpp"
	langJava       = "java"
	langCSharp     = "csharp"
	langRuby       = "ruby"
	langPHP        = "php"
	langSQL        = "sql"
	langTOML       = "toml"
	langDockerfile = "dockerfile"
	langMakefile   = "makefile"
	langLua        = "lua"
)

// extraLangs lists every language the table below owns.
var extraLangs = []string{
	langRust, langC, langCpp, langJava, langCSharp, langRuby, langPHP,
	langSQL, langTOML, langDockerfile, langMakefile, langLua,
}

// extraLangInfo is the label and badge for each added language.
var extraLangInfo = map[string]langInfo{
	langRust:       {Label: "Rust", Badge: "Rs"},
	langC:          {Label: "C", Badge: "C"},
	langCpp:        {Label: "C++", Badge: "C+"},
	langJava:       {Label: "Java", Badge: "Jv"},
	langCSharp:     {Label: "C#", Badge: "C#"},
	langRuby:       {Label: "Ruby", Badge: "Rb"},
	langPHP:        {Label: "PHP", Badge: "Ph"},
	langSQL:        {Label: "SQL", Badge: "Sq"},
	langTOML:       {Label: "TOML", Badge: "To"},
	langDockerfile: {Label: "Dockerfile", Badge: "Dk"},
	langMakefile:   {Label: "Makefile", Badge: "Mk"},
	langLua:        {Label: "Lua", Badge: "Lu"},
}

// extraExt maps a lower-case file extension to its language.
var extraExt = map[string]string{
	".rs": langRust,
	".c":  langC, ".h": langC,
	".cc": langCpp, ".cpp": langCpp, ".cxx": langCpp, ".hpp": langCpp, ".hh": langCpp, ".hxx": langCpp,
	".java":    langJava,
	".cs":      langCSharp,
	".rb":      langRuby,
	".php":     langPHP,
	".sql":     langSQL,
	".toml":    langTOML,
	".mk":      langMakefile,
	".lua":     langLua,
	".gemspec": langRuby,
}

// extraLanguageOf resolves the added languages by file name. It runs before
// the older rules so "Makefile" and "Dockerfile" reach their own lexers.
func extraLanguageOf(name string) (string, bool) {
	switch {
	case name == "makefile" || name == "gnumakefile":
		return langMakefile, true
	case name == "dockerfile" || strings.HasPrefix(name, "dockerfile.") || strings.HasSuffix(name, ".dockerfile"):
		return langDockerfile, true
	case name == "rakefile" || name == "gemfile":
		return langRuby, true
	}

	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		if lang, ok := extraExt[name[i:]]; ok {
			return lang, true
		}
	}

	return "", false
}

// buildExtraSpec returns the lexical profile of one added language.
func buildExtraSpec(lang string) cSpec {
	spec := cSpec{lang: lang, quotes: []string{"\"", "'"}}

	switch lang {
	case langRust:
		spec.keywords = keywordSet(
			"as", "async", "await", "break", "const", "continue", "crate", "dyn",
			"else", "enum", "extern", "fn", "for", "if", "impl", "in", "let",
			"loop", "match", "mod", "move", "mut", "pub", "ref", "return",
			"self", "Self", "static", "struct", "super", "trait", "type",
			"unsafe", "use", "where", "while",
		)
		spec.types = keywordSet("bool", "char", "f32", "f64", "i8", "i16", "i32", "i64", "i128", "isize", "str", "u8", "u16", "u32", "u64", "u128", "usize", "String", "Vec", "Option", "Result", "Box")
		spec.constants = keywordSet("true", "false", "None", "Some", "Ok", "Err")
		spec.lineComment = "//"
		spec.blockComment = true
		spec.quotes = []string{"\""} // a quote also starts lifetimes ('a), so chars stay plain
		spec.capTypes = true
		spec.defs = map[string]string{"fn": classFn, "struct": classType, "enum": classType, "trait": classType, "type": classType, "mod": classType}
		spec.decorators = true
	case langC, langCpp:
		spec.keywords = keywordSet(
			"auto", "break", "case", "const", "continue", "default", "do", "else",
			"enum", "extern", "for", "goto", "if", "inline", "register", "return",
			"sizeof", "static", "struct", "switch", "typedef", "union", "volatile", "while",
		)
		spec.types = keywordSet("char", "double", "float", "int", "long", "short", "signed", "unsigned", "void", "size_t", "bool", "int8_t", "int16_t", "int32_t", "int64_t", "uint8_t", "uint16_t", "uint32_t", "uint64_t")
		spec.constants = keywordSet("NULL", "true", "false")
		spec.lineComment = "//"
		spec.blockComment = true
		spec.preproc = true
		spec.defs = map[string]string{"struct": classType, "enum": classType, "union": classType}

		if lang == langCpp {
			for _, w := range []string{"catch", "class", "constexpr", "delete", "explicit", "friend", "namespace", "new", "noexcept", "operator", "override", "private", "protected", "public", "template", "this", "throw", "try", "typename", "using", "virtual"} {
				spec.keywords[w] = true
			}

			spec.types["string"] = true
			spec.constants["nullptr"] = true
			spec.defs["class"] = classType
			spec.defs["namespace"] = classType
		}
	case langJava:
		spec.keywords = keywordSet(
			"abstract", "assert", "break", "case", "catch", "class", "continue",
			"default", "do", "else", "enum", "extends", "final", "finally", "for",
			"if", "implements", "import", "instanceof", "interface", "native", "new",
			"package", "private", "protected", "public", "record", "return", "static",
			"super", "switch", "synchronized", "this", "throw", "throws", "try",
			"var", "volatile", "while",
		)
		spec.types = keywordSet("boolean", "byte", "char", "double", "float", "int", "long", "short", "void", "String", "Object", "Integer", "List", "Map")
		spec.constants = keywordSet("true", "false", "null")
		spec.lineComment = "//"
		spec.blockComment = true
		spec.decorators = true
		spec.capTypes = true
		spec.defs = map[string]string{"class": classType, "interface": classType, "enum": classType, "record": classType}
	case langCSharp:
		spec.keywords = keywordSet(
			"abstract", "as", "async", "await", "base", "break", "case", "catch",
			"class", "const", "continue", "default", "do", "else", "enum", "event",
			"finally", "for", "foreach", "get", "if", "in", "interface", "internal",
			"is", "lock", "namespace", "new", "operator", "out", "override", "params",
			"partial", "private", "protected", "public", "readonly", "ref", "return",
			"sealed", "set", "static", "struct", "switch", "this", "throw", "try",
			"using", "var", "virtual", "void", "while", "yield",
		)
		spec.types = keywordSet("bool", "byte", "char", "decimal", "double", "float", "int", "long", "object", "short", "string", "uint", "ulong", "Task", "List", "Dictionary")
		spec.constants = keywordSet("true", "false", "null")
		spec.lineComment = "//"
		spec.blockComment = true
		spec.preproc = true
		spec.capTypes = true
		spec.defs = map[string]string{"class": classType, "interface": classType, "enum": classType, "struct": classType, "namespace": classType}
	case langRuby:
		spec.keywords = keywordSet(
			"alias", "and", "begin", "break", "case", "class", "def", "defined?",
			"do", "else", "elsif", "end", "ensure", "for", "if", "in", "module",
			"next", "not", "or", "redo", "rescue", "retry", "return", "self",
			"super", "then", "undef", "unless", "until", "when", "while", "yield",
			"require", "require_relative", "attr_accessor", "attr_reader", "attr_writer",
		)
		spec.constants = keywordSet("true", "false", "nil")
		spec.hashComment = true
		spec.atVars = true
		spec.capTypes = true
		spec.defs = map[string]string{"def": classFn, "class": classType, "module": classType}
	case langPHP:
		spec.keywords = keywordSet(
			"abstract", "and", "array", "as", "break", "case", "catch", "class",
			"clone", "const", "continue", "declare", "default", "do", "echo", "else",
			"elseif", "extends", "final", "finally", "fn", "for", "foreach", "function",
			"global", "if", "implements", "include", "include_once", "instanceof",
			"interface", "namespace", "new", "or", "private", "protected", "public",
			"require", "require_once", "return", "static", "switch", "throw", "trait",
			"try", "use", "var", "while", "yield",
		)
		spec.types = keywordSet("int", "float", "string", "bool", "array", "object", "mixed", "void", "callable", "iterable")
		spec.constants = keywordSet("true", "false", "null", "TRUE", "FALSE", "NULL")
		spec.lineComment = "//"
		spec.hashComment = true
		spec.blockComment = true
		spec.varSigil = true
		spec.defs = map[string]string{"function": classFn, "class": classType, "interface": classType, "trait": classType}
	case langSQL:
		spec.foldCase = true
		spec.keywords = keywordSet(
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
		spec.types = keywordSet("int", "integer", "bigint", "smallint", "serial", "text", "varchar", "char", "boolean", "bool", "date", "time", "timestamp", "numeric", "decimal", "float", "double", "real", "json", "jsonb", "uuid", "blob")
		spec.constants = keywordSet("null", "true", "false")
		spec.lineComment = "--"
		spec.blockComment = true
		spec.backtick = true
	case langTOML:
		spec.constants = keywordSet("true", "false", "inf", "nan")
		spec.hashComment = true
		spec.triple = true
	case langDockerfile:
		spec.foldCase = true
		spec.keywords = keywordSet(
			"add", "arg", "cmd", "copy", "entrypoint", "env", "expose", "from",
			"healthcheck", "label", "maintainer", "onbuild", "run", "shell",
			"stopsignal", "user", "volume", "workdir", "as",
		)
		spec.hashComment = true
		spec.varSigil = true
	case langMakefile:
		spec.keywords = keywordSet(
			"define", "else", "endef", "endif", "export", "ifdef", "ifeq", "ifndef",
			"ifneq", "include", "-include", "sinclude", "override", "unexport", "vpath",
		)
		spec.constants = keywordSet(".PHONY", ".DEFAULT", ".SUFFIXES", ".PRECIOUS")
		spec.hashComment = true
		spec.varSigil = true
		spec.quotes = []string{"\"", "'"}
	case langLua:
		spec.keywords = keywordSet(
			"and", "break", "do", "else", "elseif", "end", "for", "function", "goto",
			"if", "in", "local", "not", "or", "repeat", "return", "then", "until", "while",
		)
		spec.types = keywordSet("string", "table", "math", "os", "io")
		spec.constants = keywordSet("nil", "true", "false")
		spec.lineComment = "--"
		spec.defs = map[string]string{"function": classFn}
	}

	return spec
}

// scanLineTOML colors a [table] header as one unit and sends everything else
// through the shared scanner.
func scanLineTOML(spec cSpec, state lineState, line string) ([]segment, lineState) {
	trimmed := strings.TrimLeft(line, " \t")
	if state.inString == "" && strings.HasPrefix(trimmed, "[") {
		indent := line[:len(line)-len(trimmed)]
		body, comment := trimmed, ""

		if i := strings.Index(trimmed, "#"); i >= 0 {
			body, comment = trimmed[:i], trimmed[i:]
		}

		var segs []segment
		segs = addSeg(segs, indent, classPlain)
		segs = addSeg(segs, strings.TrimRight(body, " "), classType)
		segs = addSeg(segs, body[len(strings.TrimRight(body, " ")):], classPlain)
		segs = addSeg(segs, comment, classCom)

		return finishLine(segs), state
	}

	return scanLineC(spec, state, line)
}

// extraOutlineRules are the definition patterns the Outline panel shows for
// the added languages: the first capture group is the symbol name.
var extraOutlineRules = map[string][]struct {
	re   *regexp.Regexp
	kind string
}{
	langRust: {
		{regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+|unsafe\s+|const\s+)*fn\s+(\w+)`), "fn"},
		{regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:struct|enum|trait|type|mod)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s*impl(?:<[^>]*>)?\s+(?:\w+(?:<[^>]*>)?\s+for\s+)?(\w+)`), "type"},
	},
	langC: {
		{regexp.MustCompile(`^(?:struct|enum|union)\s+(\w+)\s*\{?`), "type"},
		{regexp.MustCompile(`^[A-Za-z_][\w\s\*]*?\b(\w+)\s*\([^;]*\)\s*\{?\s*$`), "fn"},
	},
	langJava: {
		{regexp.MustCompile(`^\s*(?:(?:public|private|protected|abstract|final|static|sealed)\s+)*(?:class|interface|enum|record)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s+(?:(?:public|private|protected|static|final|abstract|synchronized)\s+)+[\w<>\[\],\s]+?\s(\w+)\s*\([^;]*\)\s*(?:throws [\w,\s.]+)?\{?\s*$`), "fn"},
	},
	langCSharp: {
		{regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|abstract|sealed|static|partial)\s+)*(?:class|interface|enum|struct|record)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s+(?:(?:public|private|protected|internal|static|virtual|override|async)\s+)+[\w<>\[\],\s?]+?\s(\w+)\s*\([^;]*\)\s*\{?\s*$`), "fn"},
	},
	langRuby: {
		{regexp.MustCompile(`^\s*(?:class|module)\s+([\w:]+)`), "type"},
		{regexp.MustCompile(`^\s*def\s+(?:self\.)?([\w?!=]+)`), "fn"},
	},
	langPHP: {
		{regexp.MustCompile(`^\s*(?:abstract\s+|final\s+)?(?:class|interface|trait)\s+(\w+)`), "type"},
		{regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|abstract|final)\s+)*function\s+&?(\w+)`), "fn"},
	},
	langSQL: {
		{regexp.MustCompile(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:temp(?:orary)?\s+)?(?:table|view|materialized\s+view)\s+(?:if\s+not\s+exists\s+)?([\w."]+)`), "type"},
		{regexp.MustCompile(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:function|procedure|trigger|index)\s+(?:if\s+not\s+exists\s+)?([\w."]+)`), "fn"},
	},
	langDockerfile: {
		{regexp.MustCompile(`(?i)^\s*from\s+\S+(?:\s+as\s+(\w+))`), "type"},
	},
	langMakefile: {
		{regexp.MustCompile(`^([A-Za-z0-9_.%/-]+)\s*:(?:[^=]|$)`), "fn"},
	},
	langLua: {
		{regexp.MustCompile(`^\s*(?:local\s+)?function\s+([\w.:]+)`), "fn"},
	},
	langTOML: {
		{regexp.MustCompile(`^\s*\[\[?([^\]]+)\]\]?`), "type"},
	},
}

// outlineExtra lists definitions for the added languages with the patterns
// above. C++ shares the C rules plus classes and namespaces.
func outlineExtra(lang string, lines []string, rows []symbolRow) []symbolRow {
	rules := extraOutlineRules[lang]

	if lang == langCpp {
		rules = append(append(rules, extraOutlineRules[langC]...), struct {
			re   *regexp.Regexp
			kind string
		}{regexp.MustCompile(`^\s*(?:class|namespace)\s+(\w+)`), "type"})
	}

	for i, line := range lines {
		for _, rule := range rules {
			if m := rule.re.FindStringSubmatch(line); len(m) > 1 && m[1] != "" {
				rows = appendSymbol(rows, m[1], rule.kind, i, indentDepth(line, 4))

				break
			}
		}
	}

	return rows
}
