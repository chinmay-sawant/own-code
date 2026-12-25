package app

import "strings"

// markdownTableRow splits one "| a | b |" line into cells. A pipe inside
// `code` or written as \| is text. It returns nil for a line with no pipe.
func markdownTableRow(line string) []string {
	s := strings.TrimSpace(line)
	var cells []string
	var cell strings.Builder
	code, split := false, false
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '|':
			cell.WriteByte('|')
			i++
			continue
		case s[i] == '`':
			code = !code
		case s[i] == '|' && !code:
			split = true
			if i > 0 {
				cells = append(cells, strings.TrimSpace(cell.String()))
			}
			cell.Reset()
			continue
		}
		cell.WriteByte(s[i])
	}
	if !split {
		return nil
	}
	if last := strings.TrimSpace(cell.String()); last != "" {
		cells = append(cells, last)
	}
	return cells
}

// markdownTableRule reports the "|---|:--:|" line under a table header.
func markdownTableRule(line string) bool {
	cells := markdownTableRow(line)
	for _, c := range cells {
		if strings.Trim(c, ":") == "" || strings.Trim(c, ":-") != "" {
			return false
		}
	}
	return len(cells) > 0
}

// markdownTable renders the table that starts at lines[0] and reports how many
// lines it used, or zero when no table starts there.
func markdownTable(lines []string) (string, int) {
	if len(lines) < 2 || !markdownTableRule(lines[1]) {
		return "", 0
	}
	head := markdownTableRow(lines[0])
	if len(head) == 0 || len(head) != len(markdownTableRow(lines[1])) {
		return "", 0
	}
	var b strings.Builder
	row := func(tag string, cells []string) {
		b.WriteString("<tr>")
		for i := range head {
			text := ""
			if i < len(cells) {
				text = renderMarkdownInline(cells[i])
			}
			b.WriteString("<" + tag + ">" + text + "</" + tag + ">")
		}
		b.WriteString("</tr>")
	}
	b.WriteString(`<table class="md-table">`)
	row("th", head)
	used := 2
	for ; used < len(lines); used++ {
		cells := markdownTableRow(lines[used])
		if cells == nil {
			break
		}
		row("td", cells)
	}
	b.WriteString(`</table>`)
	return b.String(), used
}

// markdownRule reports a horizontal rule: three or more of - * or _ alone.
func markdownRule(trimmed string) bool {
	s := strings.ReplaceAll(trimmed, " ", "")
	return len(s) >= 3 && (strings.Trim(s, "-") == "" || strings.Trim(s, "*") == "" || strings.Trim(s, "_") == "")
}
