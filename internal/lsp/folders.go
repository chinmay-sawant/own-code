package lsp

import (
	"encoding/json"
	"slices"
)

// SupportsWorkspaceFolderChanges reports whether the server takes folders
// added and removed while it runs, so one process can serve several roots.
func (c *Client) SupportsWorkspaceFolderChanges() bool {
	var caps struct {
		Workspace struct {
			WorkspaceFolders struct {
				Supported           bool `json:"supported"`
				ChangeNotifications any  `json:"changeNotifications"`
			} `json:"workspaceFolders"`
		} `json:"workspace"`
	}
	if json.Unmarshal(c.Result.Capabilities, &caps) != nil {
		return false
	}
	f := caps.Workspace.WorkspaceFolders
	// changeNotifications is true or a registration ID.
	id, _ := f.ChangeNotifications.(string)

	return f.Supported && (f.ChangeNotifications == true || id != "")
}

// SupportsWorkspaceSymbols reports whether workspace/symbol is offered.
func (c *Client) SupportsWorkspaceSymbols() bool {
	return c.capabilityFlag("workspaceSymbolProvider", "")
}

// DidChangeWorkspaceFolders tells the server which root directories were added
// and removed, and keeps the answer to workspace/workspaceFolders current.
func (c *Client) DidChangeWorkspaceFolders(added, removed []string) error {
	event := struct {
		Added   []WorkspaceFolder `json:"added"`
		Removed []WorkspaceFolder `json:"removed"`
	}{Added: []WorkspaceFolder{}, Removed: []WorkspaceFolder{}}

	c.mu.Lock()
	for _, dir := range removed {
		folder := workspaceFolder(dir)
		event.Removed = append(event.Removed, folder)
		c.folders = slices.DeleteFunc(c.folders, func(f WorkspaceFolder) bool { return f.URI == folder.URI })
	}
	for _, dir := range added {
		folder := workspaceFolder(dir)
		event.Added = append(event.Added, folder)
		c.folders = append(c.folders, folder)
	}
	c.mu.Unlock()

	return c.Notify("workspace/didChangeWorkspaceFolders", map[string]any{"event": event})
}
