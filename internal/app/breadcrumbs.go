package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/ownframe"
)

const breadcrumbMenuPageSize = 8

type breadcrumbMenuState struct {
	Open      bool
	Group     int
	Directory string
	X         int
	Y         int
	Offset    int
}

func (a *App) breadcrumbSegments(file string) []breadcrumbSegment {
	if file == "" {
		return nil
	}
	if strings.HasPrefix(file, "/") || (len(file) > 1 && file[1] == ':') {
		return []breadcrumbSegment{{Name: file, Active: true, Last: true}}
	}

	parts := []string{}
	dir := dirName(file)
	if dir != "" {
		parts = append(parts, strings.Split(dir, "/")...)
	}
	parts = append(parts, baseName(file))
	segments := make([]breadcrumbSegment, 0, len(parts))
	path := ""
	for i, name := range parts {
		if path == "" {
			path = name
		} else {
			path += "/" + name
		}
		isFile := i == len(parts)-1
		open := false
		if a.ws != nil {
			if isFile {
				open = a.ws.ByPath[path] != nil
			} else {
				open = findTreeNode(a.ws.Tree, path) != nil
			}
		}
		// The first segment of a composite path is a root ID; show its name.
		if i == 0 && a.ws != nil && a.ws.rootNode(path) != nil {
			name = a.ws.rootName(path)
		}
		segments = append(segments, breadcrumbSegment{
			Index:  i,
			Name:   name,
			Path:   path,
			Open:   open,
			Active: isFile,
			Last:   isFile,
		})
	}
	return segments
}

func (a *App) openBreadcrumbMenu(ctx context.Context, action string, box ownframe.Box) error {
	payload := strings.TrimPrefix(action, "crumb-open:")
	groupText, path, ok := strings.Cut(payload, ":")
	group, err := strconv.Atoi(groupText)
	if !ok || err != nil || group < 0 || group > 1 || (group == 1 && !a.split) {
		return nil
	}
	a.crumbMenu = breadcrumbMenuState{
		Open:      true,
		Group:     group,
		Directory: dirName(path),
		X:         int(box.X),
		Y:         int(box.Y + box.H),
	}
	return a.presentBreadcrumbMenu(ctx)
}

func (a *App) presentBreadcrumbMenu(ctx context.Context) error {
	if !a.crumbMenu.Open || a.ws == nil {
		return nil
	}
	items := a.breadcrumbMenuItems()
	if len(items) == 0 {
		items = []ownframe.MenuItem{{Label: "No siblings", Enabled: false}}
	}
	_ = ctx
	a.presentMenu(a.crumbMenu.X, a.crumbMenu.Y, items)
	return nil
}

func (a *App) breadcrumbMenuItems() []ownframe.MenuItem {
	dir := a.crumbMenu.Directory
	var children []*fileNode
	if dir == "" {
		children = a.ws.Tree
	} else {
		node := findTreeNode(a.ws.Tree, dir)
		if node == nil || !node.Dir {
			return []ownframe.MenuItem{{Label: "Folder is no longer available", Enabled: false}}
		}
		if !node.Loaded && !a.ws.Sample {
			a.requestDirLoad(dir)
			return []ownframe.MenuItem{{Label: "Loading folder…", Enabled: false}}
		}
		if node.LoadErr != "" {
			return []ownframe.MenuItem{{Label: shortPath(node.LoadErr), Enabled: false}}
		}
		children = node.Children
	}

	items := make([]ownframe.MenuItem, 0, breadcrumbMenuPageSize+3)
	if dir != "" {
		items = append(items, ownframe.MenuItem{ID: "breadcrumb-up", Label: "← Parent folder", Enabled: true})
	}
	offset := a.crumbMenu.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > len(children) {
		offset = len(children)
	}
	if offset > 0 {
		items = append(items, ownframe.MenuItem{ID: "breadcrumb-page:prev", Label: "↑ Earlier siblings", Enabled: true})
	}
	end := offset + breadcrumbMenuPageSize
	if end > len(children) {
		end = len(children)
	}
	for _, child := range children[offset:end] {
		if child.Dir {
			items = append(items, ownframe.MenuItem{ID: "breadcrumb-dir:" + child.Path, Label: child.Name + "/", Hint: "Folder", Enabled: true})
			continue
		}
		items = append(items, ownframe.MenuItem{ID: "breadcrumb-file:" + child.Path, Label: child.Name, Hint: "File", Enabled: true})
	}
	if end < len(children) {
		items = append(items, ownframe.MenuItem{ID: "breadcrumb-page:next", Label: "↓ More siblings", Enabled: true})
	}
	return items
}

func (a *App) breadcrumbMenuAction(ctx context.Context, id string) (bool, error) {
	switch {
	case id == "breadcrumb-up":
		a.crumbMenu.Directory = dirName(a.crumbMenu.Directory)
		a.crumbMenu.Offset = 0
		return true, a.presentBreadcrumbMenu(ctx)
	case strings.HasPrefix(id, "breadcrumb-page:"):
		_, children := a.breadcrumbMenuDirectory()
		switch strings.TrimPrefix(id, "breadcrumb-page:") {
		case "next":
			a.crumbMenu.Offset += breadcrumbMenuPageSize
			if a.crumbMenu.Offset >= len(children) {
				a.crumbMenu.Offset = max(0, len(children)-breadcrumbMenuPageSize)
			}
		case "prev":
			a.crumbMenu.Offset -= breadcrumbMenuPageSize
			if a.crumbMenu.Offset < 0 {
				a.crumbMenu.Offset = 0
			}
		}
		return true, a.presentBreadcrumbMenu(ctx)
	case strings.HasPrefix(id, "breadcrumb-dir:"):
		a.crumbMenu.Directory = strings.TrimPrefix(id, "breadcrumb-dir:")
		a.crumbMenu.Offset = 0
		return true, a.presentBreadcrumbMenu(ctx)
	case strings.HasPrefix(id, "breadcrumb-file:"):
		path := strings.TrimPrefix(id, "breadcrumb-file:")
		group := a.crumbMenu.Group
		a.crumbMenu.Open = false
		a.openFileAt(group, path, true)
		if a.page != nil {
			return true, a.page.Redraw(ctx)
		}
		return true, nil
	default:
		return false, nil
	}
}

func (a *App) breadcrumbMenuDirectory() (string, []*fileNode) {
	if a.ws == nil {
		return "", nil
	}
	if a.crumbMenu.Directory == "" {
		return "", a.ws.Tree
	}
	if node := findTreeNode(a.ws.Tree, a.crumbMenu.Directory); node != nil && node.Dir {
		return a.crumbMenu.Directory, node.Children
	}
	return a.crumbMenu.Directory, nil
}
