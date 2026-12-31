package app

// Multi-root language services. Each server is started for the folder that
// owns a file. A server that takes workspace folder changes serves later
// folders too (workspace/didChangeWorkspaceFolders); the others run one per
// folder. Every URI a server sends back maps to the workspace path that owns
// the file, so diagnostics, edits and jumps stay in their own root.

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/lsp"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// lspSharing is what a server said about taking more workspace folders.
type lspSharing int

const (
	lspSharingUnknown lspSharing = iota // still initializing
	lspShares
	lspAlone
)

// lspPathFor maps a disk path from a server to its workspace path. A path
// outside the workspace is returned unchanged with inside false.
func (a *App) lspPathFor(abs string) (path string, inside bool) {
	if !a.ws.composite() {
		rel, err := filepath.Rel(a.lspAbsPath("."), abs)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			return abs, false
		}

		return filepath.ToSlash(rel), true
	}

	ref, ok := a.ws.PathFor(abs)
	if !ok || !strings.Contains(ref, "/") {
		return abs, false
	}

	// Keep the path an open tab uses, when it names the same file.
	if a.docs[ref] == nil {
		var same []string

		for key := range a.docs {
			if a.lspAbsPath(key) == filepath.Clean(abs) {
				same = append(same, key)
			}
		}

		if len(same) > 0 {
			return slices.Min(same), true
		}
	}

	return ref, true
}

// lspRootLive reports whether path's folder is attached and readable.
func (a *App) lspRootLive(path string) bool {
	if !a.ws.composite() {
		return true
	}

	_, _, id, ok := a.ws.Locate(path)
	if !ok {
		return remote.IsSSHPath(path) || filepath.IsAbs(filepath.FromSlash(path))
	}

	return a.ws.multi.unavailable[id] == ""
}

// covers reports whether the server was started for a folder holding abs.
func (s *lspServer) covers(abs string) bool {
	within := func(dir string) bool {
		rel, err := filepath.Rel(dir, abs)

		return err == nil && filepath.IsLocal(rel)
	}

	for dir := range s.modules {
		if within(dir) {
			return true
		}
	}

	return within(s.root)
}

// postSharing records on the loop what the started server supports.
func (s *lspServer) postSharing(shares bool) {
	s.mgr.post(lspEvent{kind: lspEvFunc, server: s, fn: func(context.Context) bool {
		s.sharing = lspAlone
		if shares {
			s.sharing = lspShares
		}

		return false
	}})
}

// folderOf is the workspace folder directory holding dir.
func (m *lspManager) folderOf(dir string) string {
	if path, ok := m.app.ws.PathFor(dir); ok {
		if root, _, _, ok := m.app.ws.Locate(path); ok {
			return root
		}
	}

	return dir
}

// hostOf keeps servers from being shared across filesystems.
func hostOf(dir string) string {
	if target, _, ok := remote.ParseSSHPath(dir); ok {
		return "ssh:" + target
	}

	if distro, _, ok := wsl.ParseWSLRoot(dir); ok {
		return "wsl:" + distro
	}

	return ""
}

func (m *lspManager) serverKeys() []string {
	keys := make([]string, 0, len(m.servers))
	for key := range m.servers {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	return keys
}

// sharedServer finds a running server that serves dir or can take it. wait is
// true while the only candidate has not said yet.
func (m *lspManager) sharedServer(cfg lsp.ServerConfig, dir string) (srv *lspServer, wait bool) {
	alone, pending := false, false

	for _, key := range m.serverKeys() {
		s := m.servers[key]
		if s.cfg.Name != cfg.Name || hostOf(s.root) != hostOf(dir) {
			continue
		}

		if _, ok := s.modules[dir]; ok {
			s.idleSince = time.Time{}

			return s, false
		}

		switch s.sharing {
		case lspShares:
			srv = s
		case lspSharingUnknown:
			pending = true
		default:
			alone = true
		}
	}

	if srv == nil {
		return nil, pending && !alone
	}

	srv.modules[dir] = m.folderOf(dir)
	srv.idleSince = time.Time{}
	m.changeFolders(srv, []string{dir}, nil)

	return srv, false
}

func (m *lspManager) changeFolders(srv *lspServer, added, removed []string) {
	log := m.log.addf

	srv.enqueue(lspOp{kind: lspOpCall, call: func(c *lsp.Client, _ *lspSent) {
		if err := c.DidChangeWorkspaceFolders(added, removed); err != nil {
			log("[%s] workspace folders: %v", srv.cfg.Name, err)
		}
	}})
}

// syncFolders follows a change of the multi-root folder set: servers of a
// removed or lost folder stop, shared ones drop it, and documents that now
// belong to another folder are reopened there.
func (m *lspManager) syncFolders() bool {
	a := m.app
	if !a.ws.composite() {
		m.rootSig = ""

		return false
	}

	live := map[string]bool{}

	var sig strings.Builder

	for _, r := range a.ws.Roots() {
		if r.Err == "" && r.Duplicate == "" {
			live[r.Dir] = true
			sig.WriteString(string(r.ID) + "\x00" + r.Dir + "\x00")
		}
	}

	if sig.String() == m.rootSig {
		return false
	}

	m.rootSig = sig.String()
	changed := false

	for _, key := range m.serverKeys() {
		srv := m.servers[key]

		var gone []string

		for dir, folder := range srv.modules {
			if !live[folder] {
				gone = append(gone, dir)
			}
		}

		if len(gone) == 0 {
			continue
		}

		changed = true

		if len(gone) == len(srv.modules) {
			m.clearServerDiagnostics(srv)

			for path, doc := range m.docs {
				if doc.server == srv {
					delete(m.byURI, doc.uri)
					delete(m.docs, path)
				}
			}

			srv.enqueue(lspOp{kind: lspOpStop})
			delete(m.servers, key)

			continue
		}

		slices.Sort(gone)

		for _, dir := range gone {
			delete(srv.modules, dir)
		}

		m.changeFolders(srv, nil, gone)
	}

	for path, doc := range m.docs {
		if doc.server == nil {
			continue
		}

		if _, ok := doc.server.modules[m.rootFor(doc.abs, doc.server.cfg)]; !ok || !a.lspRootLive(path) {
			m.closeDoc(doc)
			changed = true
		}
	}

	for path, owner := range m.diagOwners {
		if !a.lspRootLive(path) {
			changed = m.setDiagnostics(path, owner, nil) || changed
		}
	}

	m.problemsDirty = true

	return changed
}

// rootOrder ranks a workspace path by its folder's manifest position.
func (a *App) rootOrder() func(path string) int {
	index := map[string]int{}
	if a.ws.composite() {
		for i, r := range a.ws.Roots() {
			index[string(r.ID)] = i
		}
	}

	return func(path string) int {
		id, _, _ := strings.Cut(path, "/")
		if i, ok := index[id]; ok {
			return i
		}

		return len(index)
	}
}

// requestRootSymbols asks every server for workspace symbols and merges the
// answers in server order.
func (m *lspManager) requestRootSymbols(query string) {
	a, st := m.app, &m.ext.sym
	st.wsAsked = query
	st.wsNext++
	id := st.wsNext
	st.wsPending = id
	answers := map[string][]workspaceSymbol{}

	for _, key := range m.serverKeys() {
		srv := m.servers[key]

		m.callServer(srv, "", func(ctx context.Context, c *lsp.Client, _ *lspSent) (any, error) {
			if !c.SupportsWorkspaceSymbols() {
				return nil, nil
			}

			return c.WorkspaceSymbols(ctx, query)
		}, func(_ context.Context, res any, err error) bool {
			syms, _ := res.([]lsp.Symbol)
			if id != st.wsPending || err != nil || len(syms) == 0 {
				return false
			}

			answers[key] = a.lspSymbols(syms)

			keys := make([]string, 0, len(answers))
			for k := range answers {
				keys = append(keys, k)
			}

			slices.Sort(keys)

			var rows []workspaceSymbol
			for _, k := range keys {
				rows = append(rows, answers[k]...)
			}

			st.wsFor, st.wsRows = query, rows

			return true
		})
	}
}

// rootSymbolRows is Ctrl+T over several folders: server answers, plus the
// local index for folders no server answered for.
func (a *App) rootSymbolRows() []workspaceSymbol {
	local := a.matchSymbols()

	m := a.lspm
	if m == nil {
		return local
	}

	st := &m.ext.sym
	if q := strings.TrimSpace(a.paletteQuery); q == "" || st.wsFor != q || len(st.wsRows) == 0 {
		return local
	}

	covered := map[string]bool{}
	for _, s := range st.wsRows {
		id, _, _ := strings.Cut(s.Path, "/")
		covered[id] = true
	}

	rows := slices.Clone(st.wsRows)

	for _, s := range local {
		if id, _, _ := strings.Cut(s.Path, "/"); !covered[id] {
			rows = append(rows, s)
		}
	}

	order := a.rootOrder()
	slices.SortStableFunc(rows, func(x, y workspaceSymbol) int { return cmp.Compare(order(x.Path), order(y.Path)) })

	return a.shapeRootSymbols(rows)
}

// shapeRootSymbols applies the folder filter and a fair share per folder.
func (a *App) shapeRootSymbols(rows []workspaceSymbol) []workspaceSymbol {
	filter := a.liveRootFilter(a.multiSearch.symbols)

	var kept []workspaceSymbol

	for _, s := range rows {
		if filter != "" && !strings.HasPrefix(s.Path, string(filter)+"/") {
			continue
		}

		if a.lspRootLive(s.Path) {
			kept = append(kept, s)
		}
	}

	return fairByRoot(kept, paletteMaxRows, func(s workspaceSymbol) string { return s.Path })
}

// cycleSymbolRoot narrows Ctrl+T to the next folder.
func (a *App) cycleSymbolRoot() {
	a.multiSearch.symbols = a.nextRootFilter(a.multiSearch.symbols)
	a.paletteIndex = 0
	a.refresh()
}

// cycleProblemRoot narrows the Problems panel to the next folder.
func (a *App) cycleProblemRoot() {
	a.multiSearch.problems = a.nextRootFilter(a.multiSearch.problems)
	a.problemScroll = historyScroll{}

	if a.lspm != nil {
		a.lspm.problemsDirty = true
	}

	a.refresh()
}
