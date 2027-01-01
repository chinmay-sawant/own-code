package app

import (
	"context"

	"github.com/chinmay-sawant/ownframe"
)

// contextMenuForPage converts the app's local menu rows to the public row
// type the page bridge carries.
func (a *App) contextMenuForPage(id string) []ownframe.MenuItem {
	// Paste needs a focused field, and a right click does not focus one.
	a.menuField = ""
	if textFieldFocused(id) {
		a.menuField = id
		_ = a.page.Form().Focus(context.Background(), id)
	}
	rows := a.ContextMenuFor(id)
	if len(rows) == 0 {
		return nil
	}

	out := make([]ownframe.MenuItem, 0, len(rows))

	for _, row := range rows {
		out = append(out, ownframe.MenuItem{
			ID:      row.ID,
			Label:   row.Label,
			Hint:    row.Hint,
			Enabled: row.Enabled,
		})
	}

	return out
}

// fieldMenuAction runs an edit row on the text field the menu was opened on.
// Picking a row moves focus to the menu, so it is given back first.
func (a *App) fieldMenuAction(ctx context.Context, id string) (bool, error) {
	field := a.menuField
	if field == "" {
		return false, nil
	}
	switch id {
	case "cut", "copy", "paste", "select-all":
	default:
		return false, nil
	}
	if err := a.page.Form().Focus(ctx, field); err != nil {
		return true, err
	}
	var err error
	switch id {
	case "paste":
		var text string
		if text, err = ownframe.Read(); err == nil {
			err = a.page.Edit().Paste(ctx, text)
		}
	case "select-all":
		err = a.page.Edit().SelectAll(ctx)
	case "cut", "copy":
		run := a.page.Edit().Copy
		if id == "cut" {
			run = a.page.Edit().Cut
		}
		var text string
		var ok bool
		if text, ok, err = run(ctx); err == nil && ok {
			err = ownframe.Write(text)
		}
	}
	if err != nil {
		a.showToast("error", "Cannot edit the text box", err.Error())
	}
	a.refresh()
	return true, a.page.Redraw(ctx)
}
