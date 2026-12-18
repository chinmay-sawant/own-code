package syntax

import (
	"strings"
	"unicode"
)

const cssVarPrefix = 2

// cssIsValueWord reports whether word is a CSS value keyword.
func cssIsValueWord(word string) bool {
	switch word {
	case "auto", "inherit", "initial", "none", "normal", "revert", "unset",
		"absolute", "relative", "fixed", "sticky", "block", "inline", "flex",
		"grid", "hidden", "visible", "center", "bold", "italic", "transparent":
		return true
	}

	return false
}

// cssIsRuleAtRule reports whether word is an at-rule whose block holds nested
// rules rather than declarations.
func cssIsRuleAtRule(word string) bool {
	switch word {
	case "@media", "@supports", "@keyframes", "@layer", "@container", "@scope", "@document":
		return true
	}

	return false
}

// ScanLineCSS highlights one line of CSS given the current scanner mode and comment state.
func ScanLineCSS(state LineState, line string) ([]Segment, LineState) {
	inComment := state.inComment
	mode := state.mode
	if mode == "" {
		mode = "selector"
	}
	container := state.container

	r := []rune(line)
	var segs []Segment

	i := 0
lineLoop:
	for i < len(r) {
		if inComment {
			end := IndexRunes(r, i, "*/", false)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassCom)

				break lineLoop
			}

			segs = AddSeg(segs, string(r[i:end+len("*/")]), ClassCom)
			i = end + len("*/")
			inComment = false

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
		case HasRunes(r, i, "/*"):
			end := IndexRunes(r, i+len("/*"), "*/", false)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassCom)
				inComment = true

				break lineLoop
			}

			segs = AddSeg(segs, string(r[i:end+len("*/")]), ClassCom)
			i = end + len("*/")
		case c == '"' || c == '\'':
			end := IndexRunes(r, i+1, string(c), true)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassStr)

				break lineLoop
			}

			segs = AddSeg(segs, string(r[i:end+1]), ClassStr)
			i = end + 1
		case mode == "value":
			switch {
			case c == ';':
				segs = AddSeg(segs, ";", ClassPunc)
				mode = "prop"
				i++
			case c == '}':
				segs = AddSeg(segs, "}", ClassPunc)
				mode = "selector"
				i++
			case c == '#':
				j := i + 1
				for j < len(r) && isHexRune(r[j]) {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassNum)
				i = j
			case c == '!' && HasRunes(r, i, "!important"):
				segs = AddSeg(segs, "!important", ClassKw)
				i += len("!important")
			case c == '-' && i+1 < len(r) && r[i+1] == '-':
				j := scanCSSVar(r, i)
				segs = AddSeg(segs, string(r[i:j]), ClassVar)
				i = j
			case unicode.IsDigit(c) || (c == '.' && i+1 < len(r) && unicode.IsDigit(r[i+1])):
				j := scanCSSNumber(r, i)
				segs = AddSeg(segs, string(r[i:j]), ClassNum)
				i = j
			case IsIdentStart(c):
				j := i + 1
				for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-') {
					j++
				}

				word := string(r[i:j])
				class := ClassPlain

				if j < len(r) && r[j] == '(' {
					class = ClassFn
				} else if cssIsValueWord(word) {
					class = ClassKw
				}

				segs = AddSeg(segs, word, class)
				i = j
			case strings.ContainsRune("(),/+*", c):
				segs = AddSeg(segs, string(c), ClassPunc)
				i++
			default:
				segs = AddSeg(segs, string(c), ClassPlain)
				i++
			}
		case mode == "prop":
			switch {
			case c == ':':
				segs = AddSeg(segs, ":", ClassPunc)
				mode = "value"
				i++
			case c == ';':
				segs = AddSeg(segs, ";", ClassPunc)
				i++
			case c == '}':
				segs = AddSeg(segs, "}", ClassPunc)
				mode = "selector"
				i++
			case c == '{':
				segs = AddSeg(segs, "{", ClassPunc)
				i++
			case IsIdentStart(c) || (c == '-' && i+1 < len(r) && r[i+1] == '-') || c == '-':
				j := i + 1
				for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-') {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassAttr)
				i = j
			case unicode.IsSpace(c):
				segs = AddSeg(segs, string(c), ClassPlain)
				i++
			default:
				segs = AddSeg(segs, string(c), ClassPunc)
				i++
			}
		default: // selector
			switch {
			case c == '@':
				j := i + 1
				for j < len(r) && IsIdentRune(r[j]) {
					j++
				}

				word := string(r[i:j])
				segs = AddSeg(segs, word, ClassKw)
				container = cssIsRuleAtRule(word)
				i = j
			case c == '{':
				segs = AddSeg(segs, "{", ClassPunc)
				if container {
					mode = "selector"
				} else {
					mode = "prop"
				}

				container = false
				i++
			case c == '}':
				segs = AddSeg(segs, "}", ClassPunc)
				mode = "selector"
				i++
			case c == ';':
				segs = AddSeg(segs, ";", ClassPunc)
				i++
			case c == '.' || c == '#' || c == ':' || c == '[':
				j := i + 1
				for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-' || r[j] == ']' || r[j] == '"' || r[j] == '\'') {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassTag)
				i = j
			case c == '>' || c == '+' || c == '~' || c == '*':
				segs = AddSeg(segs, string(c), ClassOp)
				i++
			case c == ',' || c == '(' || c == ')':
				segs = AddSeg(segs, string(c), ClassPunc)
				i++
			case IsIdentStart(c):
				j := i + 1
				for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-') {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassTag)
				i = j
			default:
				segs = AddSeg(segs, string(c), ClassPlain)
				i++
			}
		}
	}

	return FinishLine(segs), LineState{inComment: inComment, mode: mode, container: container}
}

// scanCSSVar returns the end of one custom property name.
func scanCSSVar(r []rune, i int) int {
	j := i + cssVarPrefix

	for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-') {
		j++
	}

	return j
}

// scanCSSNumber returns the end of one number plus its unit or percent.
func scanCSSNumber(r []rune, i int) int {
	j := i

	for j < len(r) && (unicode.IsDigit(r[j]) || r[j] == '.' || r[j] == '_') {
		j++
	}

	for j < len(r) && (unicode.IsLetter(r[j]) || r[j] == '%') {
		j++
	}

	return j
}

// isHexRune reports whether r is a hex digit.
func isHexRune(r rune) bool {
	return unicode.IsDigit(r) || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}

// TokenizeJSON highlights keys, strings, numbers, and literals.
func TokenizeJSON(lines []string) [][]Segment {
	out := make([][]Segment, len(lines))

	for li, line := range lines {
		r := []rune(line)
		var segs []Segment

		i := 0
		for i < len(r) {
			c := r[i]

			switch {
			case unicode.IsSpace(c):
				j := i + 1
				for j < len(r) && unicode.IsSpace(r[j]) {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassPlain)
				i = j
			case c == '"':
				end := IndexRunes(r, i+1, "\"", true)
				if end < 0 {
					end = len(r) - 1
				}

				text := string(r[i : end+1])
				k := end + 1
				for k < len(r) && unicode.IsSpace(r[k]) {
					k++
				}

				class := ClassStr
				if k < len(r) && r[k] == ':' {
					class = ClassAttr
				}

				segs = AddSeg(segs, text, class)
				i = end + 1
			case c == '-':
				segs = AddSeg(segs, "-", ClassOp)
				i++
			case unicode.IsDigit(c):
				j := ScanNumber(r, i)
				segs = AddSeg(segs, string(r[i:j]), ClassNum)
				i = j
			case IsIdentStart(c):
				j := i + 1
				for j < len(r) && IsIdentRune(r[j]) {
					j++
				}

				word := string(r[i:j])
				class := ClassPlain
				if word == "true" || word == "false" || word == "null" {
					class = ClassLit
				}

				segs = AddSeg(segs, word, class)
				i = j
			case strings.ContainsRune("{}[],:", c):
				segs = AddSeg(segs, string(c), ClassPunc)
				i++
			default:
				segs = AddSeg(segs, string(c), ClassPlain)
				i++
			}
		}

		out[li] = FinishLine(segs)
	}

	return out
}

// ScanLineHTML colours one line of HTML given the active tag and comment continuation state.
func ScanLineHTML(state LineState, line string) ([]Segment, LineState) {
	inComment := state.inComment && state.htmlRawTag == ""
	inTag := state.inTag

	r := []rune(line)
	var segs []Segment

	i := 0
htmlLoop:
	for i < len(r) {
		if state.htmlRawTag != "" && !inTag {
			end := htmlRawEnd(r, i, state.htmlRawTag)
			if end > i {
				var embedded []Segment
				tag := state.htmlRawTag
				if tag == "style" {
					embedded, state = ScanLineCSS(state, string(r[i:end]))
				} else {
					embedded, state = ScanLineC(CSpecFor(LangJS), state, string(r[i:end]))
				}
				state.htmlRawTag = tag
				segs = append(segs, embedded...)
			}
			i = end
			if i == len(r) {
				break
			}
			state = LineState{}
		}

		if inComment {
			end := IndexRunes(r, i, "-->", false)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassCom)

				break htmlLoop
			}

			segs = AddSeg(segs, string(r[i:end+len("-->")]), ClassCom)
			i = end + len("-->")
			inComment = false

			continue
		}

		c := r[i]

		switch {
		case HasRunes(r, i, "<!--") && !inTag:
			end := IndexRunes(r, i+len("<!--"), "-->", false)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassCom)
				inComment = true

				break htmlLoop
			}

			segs = AddSeg(segs, string(r[i:end+len("-->")]), ClassCom)
			i = end + len("-->")
		case !inTag && (c == '<' && i+1 < len(r) && (IsIdentStart(r[i+1]) || r[i+1] == '/' || r[i+1] == '!')):
			inTag = true
			j := i + 1
			if j < len(r) && r[j] == '/' {
				j++
			}

			segs = AddSeg(segs, string(r[i:j]), ClassPunc)
			i = j

			if i < len(r) && r[i] == '!' {
				j = i + 1
				for j < len(r) && unicode.IsLetter(r[j]) {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassMeta)
				i = j
			} else if i < len(r) && IsIdentStart(r[i]) {
				j := i + 1
				for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-') {
					j++
				}

				name := string(r[i:j])
				segs = AddSeg(segs, name, ClassTag)
				if r[i-1] == '<' {
					switch tag := strings.ToLower(name); tag {
					case "script", "style":
						state = LineState{htmlRawTag: tag}
					}
				}
				i = j
			}
		case inTag:
			switch {
			case c == '>':
				segs = AddSeg(segs, ">", ClassPunc)
				inTag = false
				i++
			case c == '/' && i+1 < len(r) && r[i+1] == '>':
				segs = AddSeg(segs, "/>", ClassPunc)
				state = LineState{}
				inTag = false
				i += 2
			case c == '=':
				segs = AddSeg(segs, "=", ClassOp)
				i++
			case c == '"' || c == '\'':
				end := IndexRunes(r, i+1, string(c), false)
				if end < 0 {
					segs = AddSeg(segs, string(r[i:]), ClassStr)

					break htmlLoop
				}

				segs = AddSeg(segs, string(r[i:end+1]), ClassStr)
				i = end + 1
			case unicode.IsSpace(c):
				j := i + 1
				for j < len(r) && unicode.IsSpace(r[j]) {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassPlain)
				i = j
			case IsIdentStart(c):
				j := i + 1
				for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-' || r[j] == ':') {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassAttr)
				i = j
			default:
				segs = AddSeg(segs, string(c), ClassVal)
				i++
			}
		default:
			j := i + 1
			for j < len(r) && r[j] != '<' {
				j++
			}

			segs = AddSeg(segs, string(r[i:j]), ClassPlain)
			i = j
		}
	}

	if state.htmlRawTag == "" {
		state.inComment = inComment
	}
	state.inTag = inTag

	return FinishLine(segs), state
}

// htmlRawEnd finds a closing script or style tag, or the end of this line.
func htmlRawEnd(line []rune, start int, tag string) int {
	prefix := "</" + tag
	for i := start; i+len(prefix) <= len(line); i++ {
		if line[i] != '<' || !strings.EqualFold(string(line[i:i+len(prefix)]), prefix) {
			continue
		}

		if i+len(prefix) == len(line) {
			return i
		}

		next := line[i+len(prefix)]
		if next == '>' || next == '/' || unicode.IsSpace(next) {
			return i
		}
	}

	return len(line)
}

// TokenizeYAML colours mapping keys, comments, anchors, and scalars.
func TokenizeYAML(lines []string) [][]Segment {
	out := make([][]Segment, len(lines))

	for li, line := range lines {
		r := []rune(line)
		var segs []Segment

		i := 0
		for i < len(r) && r[i] == ' ' {
			i++
		}
		segs = AddSeg(segs, string(r[:i]), ClassPlain)

		if i >= len(r) {
			out[li] = FinishLine(segs)

			continue
		}

		switch {
		case r[i] == '#':
			segs = AddSeg(segs, string(r[i:]), ClassCom)
		case HasRunes(r, i, "---") || HasRunes(r, i, "..."):
			segs = AddSeg(segs, string(r[i:]), ClassMeta)
		case r[i] == '-':
			segs = AddSeg(segs, "-", ClassPunc)
			i++
			segs = append(segs, tokenizeYAMLValue(r, i, true)...)
		case r[i] == '&' || r[i] == '*':
			j := i + 1
			for j < len(r) && (IsIdentRune(r[j]) || r[j] == '-') {
				j++
			}

			segs = AddSeg(segs, string(r[i:j]), ClassVar)
			segs = append(segs, tokenizeYAMLValue(r, j, false)...)
		default:
			key := scanYAMLKey(r, i)
			if key > i && key < len(r) && r[key] == ':' {
				segs = AddSeg(segs, string(r[i:key]), ClassAttr)
				segs = AddSeg(segs, ":", ClassPunc)
				segs = append(segs, tokenizeYAMLValue(r, key+1, false)...)
			} else {
				segs = append(segs, tokenizeYAMLValue(r, i, true)...)
			}
		}

		out[li] = FinishLine(segs)
	}

	return out
}

// scanYAMLKey returns the end of a plain mapping key.
func scanYAMLKey(r []rune, i int) int {
	j := i

	for j < len(r) && r[j] != ':' && r[j] != '#' {
		j++
	}

	for j > i && unicode.IsSpace(r[j-1]) {
		j--
	}

	return j
}

// tokenizeYAMLValue colours a scalar, a quoted string, or an inline comment.
func tokenizeYAMLValue(r []rune, i int, trim bool) []Segment {
	var segs []Segment

	if trim {
		if i < len(r) && r[i] == '#' {
			return AddSeg(segs, string(r[i:]), ClassCom)
		}
	}

	j := i
	for j < len(r) && r[j] != '#' {
		j++
	}

	value := r[i:j]
	if len(value) == 0 {
		return segs
	}

	segs = AddSeg(segs, string(value), ClassVal)

	if j < len(r) && r[j] == '#' {
		segs = AddSeg(segs, string(r[j:]), ClassCom)
	}

	return segs
}

// TokenizeShell colours keywords, variables, strings, and comments.
func TokenizeShell(lines []string) [][]Segment {
	out := make([][]Segment, len(lines))
	keywords := KeywordSet(
		"case", "do", "done", "elif", "else", "esac", "fi", "for", "function",
		"if", "in", "local", "return", "select", "then", "until", "while",
		"export", "readonly", "shift", "source", "set", "unset",
	)

	for li, line := range lines {
		r := []rune(line)
		var segs []Segment

		i := 0
	shellLoop:
		for i < len(r) {
			c := r[i]

			switch {
			case unicode.IsSpace(c):
				j := i + 1
				for j < len(r) && unicode.IsSpace(r[j]) {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassPlain)
				i = j
			case c == '#' && (i == 0 || unicode.IsSpace(r[i-1])):
				segs = AddSeg(segs, string(r[i:]), ClassCom)

				break shellLoop
			case c == '"' || c == '\'':
				end := IndexRunes(r, i+1, string(c), c == '"')
				if end < 0 {
					end = len(r) - 1
				}

				segs = AddSeg(segs, string(r[i:end+1]), ClassStr)
				i = end + 1
			case c == '$':
				j := i + 1
				if j < len(r) && r[j] == '{' {
					for j < len(r) && r[j] != '}' {
						j++
					}

					if j < len(r) {
						j++
					}
				} else {
					for j < len(r) && (IsIdentRune(r[j]) || r[j] == '?' || r[j] == '#' || unicode.IsDigit(r[j])) {
						j++
					}
				}

				segs = AddSeg(segs, string(r[i:j]), ClassVar)
				i = j
			case unicode.IsDigit(c):
				j := i + 1
				for j < len(r) && (unicode.IsDigit(r[j]) || r[j] == '.') {
					j++
				}

				segs = AddSeg(segs, string(r[i:j]), ClassNum)
				i = j
			case IsIdentStart(c):
				j := i + 1
				for j < len(r) && IsIdentRune(r[j]) {
					j++
				}

				word := string(r[i:j])
				class := ClassPlain
				if keywords[word] {
					class = ClassKw
				}

				segs = AddSeg(segs, word, class)
				i = j
			case strings.ContainsRune("|&;><="+`+*[](){}!`, c):
				segs = AddSeg(segs, string(c), ClassOp)
				i++
			default:
				segs = AddSeg(segs, string(c), ClassPlain)
				i++
			}
		}

		out[li] = FinishLine(segs)
	}

	return out
}

// ScanLineJSON highlights one line of JSON.
func ScanLineJSON(line string) []Segment {
	out := TokenizeJSON([]string{line})
	if len(out) > 0 {
		return out[0]
	}
	return FinishLine([]Segment{{Text: line, Class: ClassPlain}})
}

// ScanLineYAML highlights one line of YAML.
func ScanLineYAML(line string) []Segment {
	out := TokenizeYAML([]string{line})
	if len(out) > 0 {
		return out[0]
	}
	return FinishLine([]Segment{{Text: line, Class: ClassPlain}})
}

// ScanLineShell highlights one line of shell.
func ScanLineShell(line string) []Segment {
	out := TokenizeShell([]string{line})
	if len(out) > 0 {
		return out[0]
	}
	return FinishLine([]Segment{{Text: line, Class: ClassPlain}})
}
