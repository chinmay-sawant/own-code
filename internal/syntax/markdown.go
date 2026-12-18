package syntax

import (
	"strings"
	"unicode"
)

const (
	maxHeadingLevel = 6
	minHRRunes      = 3
	markerLen       = 2
)

// ScanLineMarkdown tokenizes one line of Markdown and advances the fence/front-matter state.
func ScanLineMarkdown(li int, state LineState, line string) ([]Segment, LineState) {
	inFront := state.inFront
	inFence := state.inFence
	trimmed := strings.TrimSpace(line)

	if li == 0 && trimmed == "---" {
		inFront = true
		return FinishLine([]Segment{{Text: line, Class: ClassMeta}}), LineState{inFence: inFence, inFront: inFront}
	}

	if inFront && li > 0 && trimmed == "---" {
		inFront = false
		return FinishLine([]Segment{{Text: line, Class: ClassMeta}}), LineState{inFence: inFence, inFront: inFront}
	}

	if inFront {
		return FinishLine([]Segment{{Text: line, Class: ClassMeta}}), LineState{inFence: inFence, inFront: inFront}
	}

	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		inFence = !inFence
		return FinishLine([]Segment{{Text: line, Class: ClassMeta}}), LineState{inFence: inFence, inFront: inFront}
	}

	if inFence {
		return FinishLine([]Segment{{Text: line, Class: ClassCode}}), LineState{inFence: inFence, inFront: inFront}
	}

	return FinishLine(MarkdownLine(line)), LineState{inFence: inFence, inFront: inFront}
}

// MarkdownLine highlights one line outside a fence.
func MarkdownLine(line string) []Segment {
	var segs []Segment

	r := []rune(line)
	trimmed := strings.TrimSpace(line)

	switch {
	case trimmed == "":
		return segs
	case IsMarkdownHR(trimmed):
		return AddSeg(segs, line, ClassHR)
	}

	if level, marker := HeadingLevel(r); level > 0 {
		segs = AddSeg(segs, string(r[:marker]), ClassPunc)
		segs = AddSeg(segs, string(r[marker:]), HeadingClass(level))

		return segs
	}

	i := 0
	for i < len(r) && r[i] == ' ' {
		i++
	}
	segs = AddSeg(segs, string(r[:i]), ClassPlain)

	if i < len(r) && r[i] == '>' {
		j := i
		for j < len(r) && (r[j] == '>' || r[j] == ' ') {
			j++
		}

		segs = AddSeg(segs, string(r[i:j]), ClassPunc)
		segs = append(segs, MarkdownInline(string(r[j:]))...)

		return segs
	}

	if i < len(r) && strings.ContainsRune("-*+", r[i]) && i+1 < len(r) && r[i+1] == ' ' {
		segs = AddSeg(segs, string(r[i]), ClassPunc)
		segs = append(segs, MarkdownInline(string(r[i+1:]))...)

		return segs
	}

	if i < len(r) && unicode.IsDigit(r[i]) {
		j := i
		for j < len(r) && unicode.IsDigit(r[j]) {
			j++
		}

		if j < len(r) && r[j] == '.' && j+1 < len(r) && r[j+1] == ' ' {
			segs = AddSeg(segs, string(r[i:j+1]), ClassPunc)
			segs = append(segs, MarkdownInline(string(r[j+1:]))...)

			return segs
		}
	}

	if i < len(r) && r[i] == '|' {
		segs = append(segs, markdownTable(r[i:])...)

		return segs
	}

	segs = append(segs, MarkdownInline(string(r[i:]))...)

	return segs
}

// HeadingLevel returns the heading level and the offset after the markers.
func HeadingLevel(r []rune) (int, int) {
	n := 0

	for n < len(r) && n < maxHeadingLevel && r[n] == '#' {
		n++
	}

	if n == 0 || n >= len(r) || r[n] != ' ' {
		return 0, 0
	}

	return n, n
}

// HeadingClass maps a level to its token class.
func HeadingClass(level int) string {
	classes := [...]string{ClassH1, ClassH2, ClassH3, ClassH4, ClassH5, ClassH6}
	if level < 1 || level > len(classes) {
		return ClassH1
	}

	return classes[level-1]
}

// IsMarkdownHR reports whether a trimmed line is a thematic break.
func IsMarkdownHR(trimmed string) bool {
	if len(trimmed) < minHRRunes {
		return false
	}

	c := trimmed[0]
	if c != '-' && c != '*' && c != '_' {
		return false
	}

	for i := range len(trimmed) {
		if trimmed[i] != c {
			return false
		}
	}

	return true
}

// markdownTable highlights pipes and a separator row.
func markdownTable(r []rune) []Segment {
	var segs []Segment

	separator := true

	for _, c := range r {
		if c != '|' && c != '-' && c != ':' && c != ' ' {
			separator = false

			break
		}
	}

	for i := 0; i < len(r); i++ {
		if r[i] == '|' {
			segs = AddSeg(segs, "|", ClassPunc)
		} else {
			class := ClassPlain
			if separator && r[i] == '-' {
				class = ClassPunc
			}

			segs = AddSeg(segs, string(r[i]), class)
		}
	}

	return segs
}

// MarkdownInline highlights code spans, emphasis, and links inside one line.
func MarkdownInline(text string) []Segment {
	var segs []Segment

	r := []rune(text)
	i := 0
	for i < len(r) {
		c := r[i]

		switch {
		case c == '\\' && i+1 < len(r):
			segs = AddSeg(segs, string(r[i:i+2]), ClassPlain)
			i += 2
		case c == '`':
			end := IndexRunes(r, i+1, "`", false)
			if end < 0 {
				segs = AddSeg(segs, string(r[i:]), ClassPlain)
				i = len(r)

				break
			}

			segs = AddSeg(segs, string(r[i:end+1]), ClassCode)
			i = end + 1
		case HasRunes(r, i, "**") || HasRunes(r, i, "__"):
			marker := string(r[i : i+2])
			end := IndexRunes(r, i+markerLen, marker, false)
			if end < 0 {
				segs = AddSeg(segs, string(c), ClassPlain)
				i++

				break
			}

			segs = AddSeg(segs, string(r[i:end+2]), ClassBold)
			i = end + markerLen
		case c == '[' || (c == '!' && i+1 < len(r) && r[i+1] == '['):
			open := i
			if c == '!' {
				open = i + 1
			}

			closeIdx := IndexRunes(r, open+1, "](", false)
			if closeIdx >= 0 {
				if end := IndexRunes(r, closeIdx+markerLen, ")", false); end >= 0 {
					segs = AddSeg(segs, string(r[i:end+1]), ClassLink)
					i = end + 1

					break
				}
			}

			segs = AddSeg(segs, string(c), ClassPlain)
			i++
		case c == '<':
			if end := IndexRunes(r, i, ">", false); end >= 0 {
				segs = AddSeg(segs, string(r[i:end+1]), ClassLink)
				i = end + 1
			} else {
				segs = AddSeg(segs, "<", ClassPlain)
				i++
			}
		case c == 'h' && (HasRunes(r, i, "http://") || HasRunes(r, i, "https://")):
			j := i
			for j < len(r) && !unicode.IsSpace(r[j]) {
				j++
			}

			segs = AddSeg(segs, string(r[i:j]), ClassLink)
			i = j
		case c == '*' || c == '_':
			end := IndexRunes(r, i+1, string(c), false)
			if end <= i+1 || !emphasisOpen(r, i) || !emphasisClose(r, end) {
				segs = AddSeg(segs, string(c), ClassPlain)
				i++

				break
			}

			segs = AddSeg(segs, string(r[i:end+1]), ClassItal)
			i = end + 1
		default:
			j := i + 1
			for j < len(r) && !isMarkdownInlineStart(r, j) {
				j++
			}

			segs = AddSeg(segs, string(r[i:j]), ClassPlain)
			i = j
		}
	}

	return segs
}

// emphasisOpen reports whether the marker at i starts at a word boundary.
func emphasisOpen(r []rune, i int) bool {
	if i == 0 {
		return true
	}

	return unicode.IsSpace(r[i-1]) || strings.ContainsRune("([{>", r[i-1])
}

// emphasisClose reports whether the marker at i ends at a word boundary.
func emphasisClose(r []rune, i int) bool {
	if i+1 >= len(r) {
		return true
	}

	return unicode.IsSpace(r[i+1]) || strings.ContainsRune(".,;:!?)]}", r[i+1])
}

// isMarkdownInlineStart reports whether r[i] may open an inline token.
func isMarkdownInlineStart(r []rune, i int) bool {
	c := r[i]

	if c == '`' || c == '[' || c == '!' || c == '*' || c == '_' || c == '<' || c == '\\' {
		return true
	}

	return c == 'h' && (HasRunes(r, i, "http://") || HasRunes(r, i, "https://"))
}
