package app

// Symbol segments extend the path breadcrumb with the symbol the view is in,
// for example "internal › app › main.go › Server › Start". The chain comes
// from the document outline (server symbols when a language server answers,
// else the regex outline); clicking a segment jumps to the symbol.

// maxSymbolCrumbs bounds the chain so the bar never grows past the path.
const maxSymbolCrumbs = 3

// symbolChainAt returns the outline rows that enclose line, outermost first.
func symbolChainAt(outline []symbolRow, line int) []symbolRow {
	idx := -1

	for i, row := range outline {
		if row.Line > line {
			break
		}

		idx = i
	}

	if idx < 0 {
		return nil
	}

	chain := []symbolRow{outline[idx]}
	depth := outline[idx].Depth

	for i := idx - 1; i >= 0 && depth > 0; i-- {
		if outline[i].Depth < depth {
			chain = append([]symbolRow{outline[i]}, chain...)
			depth = outline[i].Depth
		}
	}

	if len(chain) > maxSymbolCrumbs {
		chain = chain[len(chain)-maxSymbolCrumbs:]
	}

	return chain
}

// crumbsWithSymbols is the path breadcrumb plus the symbol chain at the
// group's current line (the caret line while editing).
func (a *App) crumbsWithSymbols(doc *fileDoc, group int) []breadcrumbSegment {
	crumbs := a.breadcrumbSegments(doc.Path)
	if len(crumbs) == 0 || len(doc.Outline) == 0 {
		return crumbs
	}

	var line int

	if a.editing && a.edit != nil && a.edit.Path == doc.Path && group == a.activeGroup() {
		line, _ = a.editCaretLineCol()
	} else {
		line = a.lineOfRow(doc, group, a.hoverScrollY(group)/a.zx(rowH))
	}

	chain := symbolChainAt(doc.Outline, line)
	if len(chain) == 0 {
		return crumbs
	}

	crumbs[len(crumbs)-1].Last = false

	for i, row := range chain {
		crumbs = append(crumbs, breadcrumbSegment{
			Index:  len(crumbs),
			Name:   row.Name,
			Symbol: true,
			Line:   row.Line,
			Kind:   row.Kind,
			Last:   i == len(chain)-1,
		})
	}

	return crumbs
}
