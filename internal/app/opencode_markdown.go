package app

import (
	"html"
	"html/template"
	"strings"
	"unicode/utf8"
)

// renderOpenCodeMarkdown converts assistant text into a small, safe HTML
// subset: fenced code (syntax highlighted by fence language), headings,
// bullet and numbered items, block quotes, and paragraphs with inline bold,
// italic, `code` and link text. Every byte of input is escaped; no input HTML
// or URL is ever emitted raw (a link shows its text only). An unterminated
// fence (a stream still in progress) renders as an open code block.
func renderOpenCodeMarkdown(text string) template.HTML {
	text = strings.ToValidUTF8(text, "\ufffd")
	var b strings.Builder
	var para []string
	inCode := false
	codeLang := ""
	var code []string
	flushPara := func() {
		if len(para) > 0 {
			b.WriteString(`<p class="md-p">` + renderMarkdownInline(strings.Join(para, " ")) + `</p>`)
			para = nil
		}
	}
	flushCode := func() {
		b.WriteString(`<pre class="md-code">` + highlightMarkdownCode(codeLang, code) + `</pre>`)
		code = nil
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inCode {
				flushCode()
				inCode = false
			} else {
				flushPara()
				inCode = true
				codeLang = markdownFenceLang(strings.TrimSpace(strings.TrimLeft(trimmed, "`")))
			}
			continue
		}
		if inCode {
			code = append(code, line)
			continue
		}
		if table, used := markdownTable(lines[i:]); used > 0 {
			flushPara()
			b.WriteString(table)
			i += used - 1
			continue
		}
		switch {
		case trimmed == "":
			flushPara()
		case markdownRule(trimmed):
			flushPara()
			b.WriteString(`<div class="md-hr"></div>`)
		case strings.HasPrefix(trimmed, "#"):
			flushPara()
			level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
			if level <= 6 && strings.HasPrefix(trimmed[level:], " ") {
				b.WriteString(`<p class="md-h">` + renderMarkdownInline(strings.TrimSpace(trimmed[level:])) + `</p>`)
			} else {
				para = append(para, trimmed)
			}
		case markdownBullet(trimmed) != "":
			flushPara()
			class := "md-li"
			if len(line)-len(strings.TrimLeft(line, " \t")) >= 2 {
				class += " nested"
			}
			b.WriteString(`<p class="` + class + `">&bull; ` + renderMarkdownInline(markdownBullet(trimmed)) + `</p>`)
		case markdownNumbered(trimmed) != "":
			flushPara()
			num, rest, _ := strings.Cut(trimmed, " ")
			b.WriteString(`<p class="md-li">` + html.EscapeString(num) + ` ` + renderMarkdownInline(strings.TrimSpace(rest)) + `</p>`)
		case strings.HasPrefix(trimmed, ">"):
			flushPara()
			b.WriteString(`<p class="md-q">` + renderMarkdownInline(strings.TrimSpace(strings.TrimLeft(trimmed, ">"))) + `</p>`)
		default:
			para = append(para, trimmed)
		}
	}
	if inCode {
		flushCode()
	}
	flushPara()
	return template.HTML(b.String())
}

// markdownBullet returns the item text of a "- ", "* " or bullet-dot line, or
// "" when the line is not a bullet.
func markdownBullet(trimmed string) string {
	for _, p := range []string{"- ", "* ", "\u2022 ", "\u00b7 "} {
		if strings.HasPrefix(trimmed, p) {
			return strings.TrimSpace(trimmed[len(p):])
		}
	}
	return ""
}

// markdownNumbered returns the line when it starts "1. " or "1) ", else "".
func markdownNumbered(trimmed string) string {
	i := 0
	for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
		i++
	}
	if i > 0 && i < 4 && i+1 < len(trimmed) && (trimmed[i] == '.' || trimmed[i] == ')') && trimmed[i+1] == ' ' {
		return trimmed
	}
	return ""
}

// markdownFenceLang maps a fence info string (```go, ```ts, ```bash) to a
// syntax-highlighter language key; unknown names stay plain.
func markdownFenceLang(info string) string {
	name, _, _ := strings.Cut(strings.ToLower(info), " ")
	switch name {
	case "go", "golang":
		return langGo
	case "py", "python":
		return langPython
	case "js", "javascript", "jsx", "ts", "typescript", "tsx", "node":
		return langJS
	case "json", "jsonc":
		return langJSON
	case "yaml", "yml":
		return langYAML
	case "sh", "bash", "shell", "zsh", "console":
		return langShell
	case "css", "scss":
		return langCSS
	case "html", "xml":
		return langHTML
	case "md", "markdown":
		return langMarkdown
	}
	return langPlain
}

// highlightMarkdownCode escapes code and wraps each token in the same t-<class>
// spans the editor uses, so chat code is coloured like the code view.
func highlightMarkdownCode(lang string, lines []string) string {
	if lang == "" || lang == langPlain || len(lines) > 400 {
		return html.EscapeString(strings.Join(lines, "\n"))
	}
	var b strings.Builder
	for i, segs := range tokenize(lang, lines) {
		if i > 0 {
			b.WriteByte('\n')
		}
		for _, seg := range segs {
			text := html.EscapeString(seg.Text)
			if seg.Class == classPlain || seg.Class == "" {
				b.WriteString(text)
			} else {
				b.WriteString(`<span class="t-` + seg.Class + `">` + text + `</span>`)
			}
		}
	}
	return b.String()
}

// renderMarkdownInline escapes s and turns **bold**, *italic*, `code` and
// [text](url) into spans. A link keeps only its text: URLs are never emitted.
func renderMarkdownInline(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '`':
			if j := strings.IndexByte(s[i+1:], '`'); j > 0 {
				b.WriteString(`<span class="md-ic">` + html.EscapeString(s[i+1:i+1+j]) + `</span>`)
				i += j + 2
				continue
			}
		case strings.HasPrefix(s[i:], "**"):
			if j := strings.Index(s[i+2:], "**"); j > 0 {
				b.WriteString(`<span class="md-b">` + renderMarkdownInline(s[i+2:i+2+j]) + `</span>`)
				i += j + 4
				continue
			}
		case s[i] == '*' && i+1 < len(s) && s[i+1] != ' ' && s[i+1] != '*':
			if j := strings.IndexByte(s[i+1:], '*'); j > 0 && s[i+j] != ' ' {
				b.WriteString(`<span class="md-i">` + renderMarkdownInline(s[i+1:i+1+j]) + `</span>`)
				i += j + 2
				continue
			}
		case s[i] == '[':
			if mid := strings.Index(s[i:], "]("); mid > 0 {
				if end := strings.IndexByte(s[i+mid:], ')'); end > 0 {
					b.WriteString(`<span class="md-a">` + renderMarkdownInline(s[i+1:i+mid]) + `</span>`)
					i += mid + end + 1
					continue
				}
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteString(html.EscapeString(string(r)))
		i += size
	}
	return b.String()
}

// openCodePlainBody renders non-assistant text escaped as wrapped paragraphs
// rather than <pre> so long text stays contained and avoids blinkless's
// expensive pre-wrap layout path.
func openCodePlainBody(text string) template.HTML {
	text = strings.ToValidUTF8(strings.ReplaceAll(text, "\r\n", "\n"), "\ufffd")
	lines := strings.Split(text, "\n")
	var b strings.Builder
	b.Grow(len(text) + len(lines)*24)
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		b.WriteString(`<p class="md-p">`)
		b.WriteString(html.EscapeString(line))
		b.WriteString(`</p>`)
	}
	if b.Len() == 0 {
		return ""
	}
	return template.HTML(b.String())
}

// splitIncompleteUTF8 returns the longest valid prefix of b and the trailing
// bytes that could still become a complete rune with more input. Invalid bytes
// inside the prefix are replaced by U+FFFD.
func splitIncompleteUTF8(b []byte) (string, []byte) {
	cut := len(b)
	for i := 1; i <= utf8.UTFMax-1 && i <= len(b); i++ {
		c := b[len(b)-i]
		if c&0xC0 == 0x80 {
			continue // continuation byte; keep looking for the lead
		}
		if c >= 0xC0 && !utf8.FullRune(b[len(b)-i:]) {
			cut = len(b) - i
		}
		break
	}
	return strings.ToValidUTF8(string(b[:cut]), "\ufffd"), append([]byte(nil), b[cut:]...)
}
