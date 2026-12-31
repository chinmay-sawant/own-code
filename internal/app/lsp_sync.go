package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/lsp"
)

const (
	// lspDebounce is the quiet time after an edit before didChange is sent.
	lspDebounce = 150 * time.Millisecond
	// lspIdleStop is how long a server with no open documents keeps running.
	lspIdleStop = 60 * time.Second
	// lspInitTimeout bounds the initialize handshake.
	lspInitTimeout = 30 * time.Second
	// lspStopTimeout bounds one server shutdown.
	lspStopTimeout = 3 * time.Second
)

// lspConnectFunc starts and returns an uninitialized client. Tests replace it
// with an in-process fake.
type lspConnectFunc func(cfg lsp.ServerConfig, root string, opt lsp.Options) (*lsp.Client, error)

// lspMissingError reports a server binary that is not installed.
type lspMissingError struct{ Command string }

func (e *lspMissingError) Error() string { return e.Command + " not found on PATH" }

func defaultLSPConnect(cfg lsp.ServerConfig, root string, opt lsp.Options) (*lsp.Client, error) {
	if _, err := remote.LookPath(root, cfg.Command); err != nil {
		return nil, &lspMissingError{Command: cfg.Command}
	}

	return lsp.Start(cfg, root, opt)
}

// lspDoc is the loop-side record of one synced document.
type lspDoc struct {
	path      string // workspace path (the tab key)
	abs       string
	uri       string
	langID    string
	server    *lspServer
	version   int       // last version sent
	pendingAt time.Time // last edit not yet sent; zero when in sync
	wasDirty  bool
	skipped   bool // not synced: over the limit, or the server is gone
	oversize  bool // skipped for size only; reopens once it fits again
	// lastText is the text the server last received, valid when lastKnown.
	// It anchors incremental didChange ranges; a disk-backed sync clears it.
	lastText  string
	lastKnown bool
}

// lspManager owns the servers and documents. All fields except those behind
// a mutex are touched only on the app loop.
type lspManager struct {
	app      *App
	cfg      *lspSettings
	reg      *lsp.Registry
	enabled  bool
	connect  lspConnectFunc
	debounce time.Duration

	servers map[string]*lspServer // key: name + root
	docs    map[string]*lspDoc    // by workspace path
	byURI   map[string]*lspDoc
	// failed holds server names that could not start; they are not retried
	// until settings change or the project switches. A multi-root workspace
	// also keys a crash by server and folder, so other folders keep theirs.
	failed map[string]bool
	// rootSig is the multi-root folder set the servers were routed for.
	rootSig        string
	diags          map[string][]lspDiag
	diagOwners     map[string]*lspServer
	problemSummary problemCounts
	problemsDirty  bool
	// versions is the last version sent per path, so a reopened document
	// never reuses one and late diagnostics stay stale.
	versions map[string]int
	// problems is the flattened list the Details drawer shows, indexed by
	// the problem:N click action.
	problems []lspProblem
	// shown is problems narrowed by the folder filter.
	shown []lspProblem

	timer *time.Timer
	log   *lspLog
	hv    hoverState
	def   defState
	ext   lspExt // completion, references, rename, symbols, progress state

	inboxMu sync.Mutex
	inbox   []lspEvent
	wg      sync.WaitGroup
}

type lspEventKind int

const (
	lspEvDiag lspEventKind = iota
	lspEvFailed
	lspEvExited
	lspEvHover
	lspEvDefinition
	lspEvFunc // runs ev.fn on the loop (generic async replies, lsp_request.go)
)

// lspEvent travels from server goroutines to the loop.
type lspEvent struct {
	kind       lspEventKind
	server     *lspServer
	uri        string
	version    int
	hasVersion bool
	diags      []lspDiag
	err        error
	hoverID    int
	reqID      int
	text       string
	locs       []lsp.Location
	fn         func(ctx context.Context) bool
}

// lspManager returns the app's manager, creating it on first use.
func (a *App) lspManager() *lspManager {
	if a.lspm == nil {
		a.lspm = &lspManager{
			app:        a,
			connect:    defaultLSPConnect,
			debounce:   lspDebounce,
			servers:    map[string]*lspServer{},
			docs:       map[string]*lspDoc{},
			byURI:      map[string]*lspDoc{},
			failed:     map[string]bool{},
			diags:      map[string][]lspDiag{},
			diagOwners: map[string]*lspServer{},
			versions:   map[string]int{},
			log:        newLSPLog(),
		}
		a.lspm.configure()
	}

	return a.lspm
}

// configure (re)loads settings into the manager.
func (m *lspManager) configure() {
	m.cfg = m.app.settings.LSP
	m.enabled = lspEnabled(m.cfg)
	m.reg = lspRegistry(m.cfg)
}

func (m *lspManager) wake() {
	if m.app.page != nil {
		m.app.page.WantFrameIn(0)
	}
}

func (m *lspManager) post(ev lspEvent) {
	m.inboxMu.Lock()
	m.inbox = append(m.inbox, ev)
	m.inboxMu.Unlock()
	m.wake()
}

// lspTouch records an edit on path. It is cheap and a no-op for files that
// are not synced. The change goes out after the debounce on the loop.
func (a *App) lspTouch(path string) {
	m := a.lspm
	if m == nil {
		return
	}

	doc := m.docs[path]
	if doc == nil || (doc.skipped && !doc.oversize) {
		return
	}

	doc.pendingAt = time.Now()

	if m.timer != nil {
		m.timer.Stop()
	}

	m.timer = time.AfterFunc(m.debounce, m.wake)
}

// pollLSP runs on every tick: it applies server events, reconciles open tabs
// with synced documents, and flushes debounced changes. It does no I/O.
func (a *App) pollLSP(ctx context.Context) error {
	m := a.lspm
	if m == nil {
		// Nothing to do until a syncable file is open.
		if !a.lspCandidate() {
			return nil
		}

		m = a.lspManager()
	}

	hoverWasShown := m.hv.shown
	changed := m.drain(ctx)

	if m.syncFolders() {
		changed = true
	}

	if !lspSettingsEqual(m.cfg, a.settings.LSP) {
		m.shutdownAll(false)
		m.failed = map[string]bool{}
		m.configure()

		changed = true
	}

	if m.reconcile() {
		changed = true
	}

	if m.flush() {
		changed = true
	}

	changed = m.stopIdle() || changed
	m.pollHover()

	if m.completionPoll() {
		changed = true
	}

	if m.pollSymbols() {
		changed = true
	}

	if m.pollPolish() {
		changed = true
	}

	if changed {
		a.refresh()
	}

	// Tick runs outside OwnFrame's input redraw batch. SetData publishes the
	// snapshot, but a redraw is needed to paint server events and hover exits.
	if changed || hoverWasShown != m.hv.shown {
		return a.page.Redraw(ctx)
	}

	return nil
}

// lspCandidate reports whether any open tab could be synced, so an app that
// never opens a source file never builds a manager.
func (a *App) lspCandidate() bool {
	if a.ws == nil || a.ws.Sample || !lspEnabled(a.settings.LSP) {
		return false
	}

	return len(a.tabs) > 0 || len(a.tabs2) > 0
}

// eligible reports whether path may be synced, and with which server.
func (m *lspManager) eligible(path string) (lsp.ServerConfig, bool) {
	a := m.app
	if a.ws == nil || a.ws.Sample || !m.enabled {
		return lsp.ServerConfig{}, false
	}

	doc := a.docs[path]
	if doc == nil || doc.Err != "" || doc.Binary || doc.Image != nil || doc.LargeReadOnly {
		return lsp.ServerConfig{}, false
	}

	// A dirty buffer is what gets sent, so the size on disk does not count;
	// lspFits checks the live text before it goes out.
	if meta := a.ws.ByPath[path]; meta == nil || (meta.Large && !a.isDirty(path)) || !a.lspRootLive(path) {
		return lsp.ServerConfig{}, false
	}

	if a.mergeOpen && a.mergePath == path {
		return lsp.ServerConfig{}, false
	}

	cfg, ok := m.reg.ForPath(path)
	if !ok || m.failed[cfg.Name] {
		return lsp.ServerConfig{}, false
	}

	return cfg, true
}

func (a *App) lspAbsPath(path string) string {
	if a.ws.composite() {
		return a.ws.Abs(path)
	}

	p := filepath.FromSlash(path)
	if filepath.IsAbs(p) {
		return p
	}

	root := a.ws.Root
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}

	return filepath.Join(root, p)
}

// docText returns the text to send for path, or ok=false when the bytes
// should be read from disk off the loop.
func (m *lspManager) docText(path string) (text string, fromDisk bool) {
	a := m.app

	if a.edit != nil && a.edit.Path == path {
		return a.edit.Text(), false
	}

	if a.isDirty(path) {
		if doc := a.docs[path]; doc != nil {
			return docRawEditText(doc), false
		}
	}

	return "", true
}

// reconcile opens documents for new tabs and closes those no longer open.
func (m *lspManager) reconcile() bool {
	a := m.app
	changed := false

	open := map[string]bool{}

	for _, path := range append(append([]string(nil), a.tabs...), a.tabs2...) {
		open[path] = true
	}

	for path, doc := range m.docs {
		if open[path] && m.stillEligible(path, doc) {
			continue
		}

		m.closeDoc(doc)
		changed = true
	}

	if !m.enabled {
		return changed
	}

	for path := range open {
		if m.docs[path] != nil {
			continue
		}

		cfg, ok := m.eligible(path)
		if !ok {
			continue
		}

		if m.openDoc(path, cfg) {
			changed = true
		}
	}

	return changed
}

func (m *lspManager) stillEligible(path string, doc *lspDoc) bool {
	if doc.skipped {
		return true
	}

	_, ok := m.eligible(path)

	return ok
}

// lspFits reports whether live text is inside the editable range, which is
// also the range language services cover.
func lspFits(text string) bool {
	return len(text) <= maxEditableBytes &&
		strings.Count(strings.TrimSuffix(text, "\n"), "\n") < maxEditableLines
}

// pause records a document that outgrew the limit and says so. Editing is
// not affected.
func (m *lspManager) pause(path string) {
	m.docs[path] = &lspDoc{path: path, skipped: true, oversize: true}
	m.app.showToast("info", "Language services paused", fmt.Sprintf(
		"%s is over %d MB or %d lines. Editing still works.", path, maxEditableBytesMB, maxEditableLines))
}

func (m *lspManager) openDoc(path string, cfg lsp.ServerConfig) bool {
	a := m.app
	text, fromDisk := m.docText(path)
	if !fromDisk && !lspFits(text) {
		m.pause(path)

		return true
	}

	abs := a.lspAbsPath(path)
	if abs == "" {
		return false
	}

	root := m.rootFor(abs, cfg)
	if m.failed[serverKey(cfg, root)] {
		m.docs[path] = &lspDoc{path: path, skipped: true}

		return false
	}

	// Two paths for one file (a nested root seen from its parent) sync once.
	if a.ws.composite() && m.byURI[lsp.URIFromPath(abs)] != nil {
		return false
	}

	srv := m.serverFor(cfg, root)
	if srv == nil {
		return false // waiting to learn whether a running server can take it
	}

	doc := &lspDoc{
		path:     path,
		abs:      abs,
		uri:      lsp.URIFromPath(abs),
		langID:   cfg.LanguageID(path),
		server:   srv,
		version:  m.versions[path] + 1,
		wasDirty: a.isDirty(path),
	}
	if !fromDisk {
		doc.lastText, doc.lastKnown = text, true
	}
	m.docs[path] = doc
	m.byURI[doc.uri] = doc
	m.versions[path] = doc.version
	srv.docCount++
	srv.enqueue(lspOp{kind: lspOpOpen, uri: doc.uri, abs: abs, langID: doc.langID, version: doc.version, text: text, fromDisk: fromDisk})

	return true
}

// rootFor finds the server root for a file: the nearest marker directory
// inside the workspace, else the workspace root.
func (m *lspManager) rootFor(abs string, cfg lsp.ServerConfig) string {
	a := m.app
	wsRoot := a.ws.Root

	if a.ws.composite() {
		// The folder that owns the file bounds the marker search.
		owner, ok := a.ws.PathFor(abs)
		if !ok {
			return filepath.Dir(abs)
		}

		wsRoot, _, _, _ = a.ws.Locate(owner)
	}

	if r, err := filepath.Abs(wsRoot); err == nil {
		wsRoot = r
	}

	root := lsp.FindRoot(filepath.Dir(abs), cfg.RootMarkers, wsRoot, func(p string) bool {
		_, err := remote.Stat(p)

		return err == nil
	})

	rel, err := filepath.Rel(wsRoot, root)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return wsRoot
	}

	return root
}

func (m *lspManager) serverFor(cfg lsp.ServerConfig, root string) *lspServer {
	key := serverKey(cfg, root)

	if srv := m.servers[key]; srv != nil {
		srv.idleSince = time.Time{}

		return srv
	}

	if m.app.ws.composite() {
		if srv, wait := m.sharedServer(cfg, root); srv != nil || wait {
			return srv
		}
	}

	srv := &lspServer{mgr: m, key: key, cfg: cfg, root: root, sent: map[string]*lspSent{}, wakeCh: make(chan struct{}, 1)}
	if m.app.ws.composite() {
		srv.modules = map[string]string{root: m.folderOf(root)}
	}
	m.servers[key] = srv
	m.wg.Add(1)

	go srv.run()

	return srv
}

func serverKey(cfg lsp.ServerConfig, root string) string { return cfg.Name + "\x00" + root }

func (m *lspManager) closeDoc(doc *lspDoc) {
	delete(m.docs, doc.path)
	m.setDiagnostics(doc.path, doc.server, nil)

	if doc.server == nil {
		return
	}

	delete(m.byURI, doc.uri)
	doc.server.docCount--

	if doc.server.docCount <= 0 {
		doc.server.idleSince = time.Now()
	}

	doc.server.enqueue(lspOp{kind: lspOpClose, uri: doc.uri})
}

// flush sends debounced edits and detects saves (dirty to clean).
func (m *lspManager) flush() bool {
	a := m.app
	now := time.Now()
	changed := false

	for path, doc := range m.docs {
		due := !doc.pendingAt.IsZero() && now.Sub(doc.pendingAt) >= m.debounce

		if doc.oversize && due {
			doc.pendingAt = time.Time{}

			if text, fromDisk := m.docText(path); fromDisk || lspFits(text) {
				delete(m.docs, path) // reconcile reopens it
				m.wake()
			}
		}

		if doc.skipped || doc.server == nil {
			continue
		}

		dirty := a.isDirty(path)
		saved := doc.wasDirty && !dirty

		doc.wasDirty = dirty

		if !due && !saved {
			continue
		}

		if !m.sendChange(doc) {
			m.closeDoc(doc)
			m.pause(path)
			changed = true

			continue
		}

		if saved {
			doc.server.enqueue(lspOp{kind: lspOpSave, uri: doc.uri})
		}
	}

	return changed
}

// sendChange queues a didChange with the current text. It reports false, and
// sends nothing, when the text no longer fits.
func (m *lspManager) sendChange(doc *lspDoc) bool {
	text, fromDisk := m.docText(doc.path)
	if !fromDisk && !lspFits(text) {
		return false
	}

	doc.pendingAt = time.Time{}
	doc.version++
	m.versions[doc.path] = doc.version
	op := lspOp{kind: lspOpChange, uri: doc.uri, abs: doc.abs, langID: doc.langID, version: doc.version, text: text, fromDisk: fromDisk}

	if fromDisk {
		doc.lastText, doc.lastKnown = "", false
	} else {
		if doc.lastKnown {
			if e, ok := edit.Diff(doc.lastText, text); ok {
				ch := lsp.ChangeFor(doc.lastText, e)
				op.change = &ch
			}
		}

		doc.lastText, doc.lastKnown = text, true
	}

	doc.server.enqueue(op)

	return true
}

// stopIdle shuts down servers that have had no documents for a while.
func (m *lspManager) stopIdle() bool {
	changed := false
	for key, srv := range m.servers {
		if srv.docCount > 0 || srv.idleSince.IsZero() || time.Since(srv.idleSince) < lspIdleStop {
			continue
		}

		srv.enqueue(lspOp{kind: lspOpStop})
		delete(m.servers, key)
		changed = m.clearServerDiagnostics(srv) || changed
	}
	return changed
}

// drain applies server events on the loop.
func (m *lspManager) drain(ctx context.Context) bool {
	m.inboxMu.Lock()
	events := m.inbox
	m.inbox = nil
	m.inboxMu.Unlock()

	changed := false

	for _, ev := range events {
		switch ev.kind {
		case lspEvDiag:
			if m.applyDiag(ev) {
				changed = true
			}
		case lspEvHover:
			if m.applyHover(ev) {
				changed = true
			}
		case lspEvDefinition:
			if m.applyDefinition(ctx, ev) {
				changed = true
			}
		case lspEvFunc:
			if ev.fn != nil && ev.fn(ctx) {
				changed = true
			}
		case lspEvFailed:
			var missing *lspMissingError
			// A missing binary fails everywhere; anything else is one folder's.
			everywhere := !m.app.ws.composite() || errors.As(ev.err, &missing)
			if m.servers[ev.server.key] == ev.server && !m.failed[ev.server.cfg.Name] && !m.failed[ev.server.key] {
				m.reportFailure(ev)
			}

			m.serverGone(ev.server, everywhere)
			if !everywhere {
				m.failed[ev.server.key] = true
			}

			changed = true
		case lspEvExited:
			m.serverGone(ev.server, false)

			changed = true
		}
	}

	return changed
}

// applyDiag installs a diagnostics batch unless a newer document version has
// already been sent (stale response).
func (m *lspManager) applyDiag(ev lspEvent) bool {
	if ev.server == nil || m.servers[ev.server.key] != ev.server {
		return false
	}

	if doc := m.byURI[ev.uri]; doc != nil {
		if doc.server != ev.server || (ev.hasVersion && ev.version < doc.version) {
			return false
		}
		return m.setDiagnostics(doc.path, ev.server, ev.diags)
	}

	if ev.hasVersion {
		return false
	}

	path, err := lsp.PathFromURI(ev.uri)
	if err != nil || !filepath.IsAbs(path) {
		return false
	}

	rel, inside := m.app.lspPathFor(path)
	if !inside || !ev.server.covers(path) {
		return false
	}

	cfg, ok := m.reg.ForPath(rel)
	if !ok || cfg.Name != ev.server.cfg.Name {
		return false
	}

	if doc := m.docs[rel]; doc != nil && doc.oversize {
		return false // a late batch for a document closed for size
	}
	if owner := m.diagOwners[rel]; owner != nil && owner != ev.server {
		return false
	}
	return m.setDiagnostics(rel, ev.server, ev.diags)
}

func (m *lspManager) setDiagnostics(path string, server *lspServer, next []lspDiag) bool {
	if slices.Equal(m.diags[path], next) && (len(next) == 0 || m.diagOwners[path] == server) {
		return false
	}
	m.problemSummary.add(m.diags[path], -1)
	m.problemSummary.add(next, 1)
	if len(next) == 0 {
		delete(m.diags, path)
		delete(m.diagOwners, path)
	} else {
		m.diags[path] = next
		m.diagOwners[path] = server
	}
	m.problemsDirty = true
	return true
}

func (m *lspManager) clearServerDiagnostics(server *lspServer) bool {
	changed := false
	for path, owner := range m.diagOwners {
		if owner == server {
			m.setDiagnostics(path, server, nil)
			changed = true
		}
	}
	return changed
}

// serverGone drops a dead server and forgets its documents' diagnostics. The
// documents stay recorded (without a server) so nothing retries in a loop.
func (m *lspManager) serverGone(srv *lspServer, failed bool) {
	if srv == nil {
		return
	}

	if m.servers[srv.key] == srv {
		delete(m.servers, srv.key)
	}
	m.clearServerDiagnostics(srv)

	for _, doc := range m.docs {
		if doc.server != srv {
			continue
		}

		delete(m.byURI, doc.uri)
		doc.server = nil
		doc.skipped = true
	}

	if failed {
		m.failed[srv.cfg.Name] = true
	}
}

// reportFailure toasts once per server name.
func (m *lspManager) reportFailure(ev lspEvent) {
	a := m.app
	name := ev.server.cfg.Name

	var missing *lspMissingError
	if errors.As(ev.err, &missing) {
		a.showToast("info", name+" not found",
			lspInstallHint(name))
	} else {
		msg := ev.err.Error()
		if name == "typescript-language-server" && strings.Contains(msg, "TypeScript installation") {
			// The server looks for typescript in the workspace's node_modules
			// (or tsserver.path); a global TypeScript 7 has no tsserver.js.
			msg = "It needs TypeScript 5 or 6 in the project: run `npm i -D typescript@5` in the workspace, or set lsp.servers.typescript-language-server.initializationOptions.tsserver.path in settings.json."
		}

		a.showToast("error", name+" failed to start", msg)
	}

	m.log.addf("%s: %v", name, ev.err)
}

// shutdownAll stops every server. With wait it blocks (bounded) for exit.
func (m *lspManager) shutdownAll(wait bool) {
	for key, srv := range m.servers {
		srv.enqueue(lspOp{kind: lspOpStop})
		delete(m.servers, key)
	}

	clear(m.docs)
	clear(m.byURI)
	clear(m.diags)
	clear(m.diagOwners)
	m.problemSummary = problemCounts{}
	m.problems, m.shown = nil, nil
	m.problemsDirty = false

	if m.timer != nil {
		m.timer.Stop()
	}

	if wait {
		done := make(chan struct{})

		go func() { m.wg.Wait(); close(done) }()

		select {
		case <-done:
		case <-time.After(lspStopTimeout + time.Second):
		}
	}
}

// lspShutdown stops all servers; called from App.Close.
func (a *App) lspShutdown() {
	if a.lspm != nil {
		a.lspm.shutdownAll(true)
	}
}

// lspReset drops all synced state for a project switch.
func (a *App) lspReset() {
	if a.lspm != nil {
		a.lspm.shutdownAll(false)
		a.lspm.failed = map[string]bool{}
	}
}

// ---- server goroutine ----

type lspOpKind int

const (
	lspOpOpen lspOpKind = iota
	lspOpChange
	lspOpSave
	lspOpClose
	lspOpStop
	lspOpHover
	lspOpDefinition
	lspOpCall // runs op.call on the server goroutine (lsp_request.go)
)

type lspOp struct {
	kind     lspOpKind
	uri      string
	abs      string
	langID   string
	version  int
	text     string
	fromDisk bool
	hoverID  int
	reqID    int
	method   string
	line     int // hover/definition: zero-based source line
	col      int // hover/definition: rune column in the raw line
	call     func(c *lsp.Client, sent *lspSent)
	// change is an incremental edit against the previously sent text. It is
	// used only when the server advertises incremental sync; otherwise the
	// full text goes out.
	change *lsp.ContentChange
}

// lspSent is what the server was last told about one document, so
// diagnostics can be converted against exactly that text.
type lspSent struct {
	version int
	lines   []string
	size    int // bytes of the text
}

type lspServer struct {
	mgr  *lspManager
	key  string
	cfg  lsp.ServerConfig
	root string

	// Loop-side only. modules maps each directory a multi-root server serves
	// to its workspace folder; sharing says whether it can take more.
	modules   map[string]string
	sharing   lspSharing
	docCount  int
	idleSince time.Time
	explained bool // a limit was already reported for this server

	qmu    sync.Mutex
	queue  []lspOp
	wakeCh chan struct{}

	smu    sync.Mutex
	sent   map[string]*lspSent
	client *lsp.Client
}

func (s *lspServer) enqueue(op lspOp) {
	s.qmu.Lock()
	s.queue = append(s.queue, op)
	s.qmu.Unlock()

	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *lspServer) next() lspOp {
	for {
		s.qmu.Lock()
		if len(s.queue) > 0 {
			op := s.queue[0]
			s.queue = s.queue[1:]
			s.qmu.Unlock()

			return op
		}
		s.qmu.Unlock()

		<-s.wakeCh
	}
}

func (s *lspServer) run() {
	defer s.mgr.wg.Done()

	log := s.mgr.log.addf
	opt := lsp.Options{
		Handler: s.onNotify,
		Log:     func(f string, a ...any) { log("["+s.cfg.Name+"] "+f, a...) },
	}

	if len(s.cfg.InitOptions) > 0 {
		opt.InitOptions = s.cfg.InitOptions
	}

	log("[%s] starting %s in %s", s.cfg.Name, s.cfg.Command, s.root)

	client, err := s.mgr.connect(s.cfg, s.root, opt)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), lspInitTimeout)
		err = client.Initialize(ctx, s.root)

		cancel()

		if err != nil {
			client.Close()
		}
	}

	if err != nil {
		s.mgr.post(lspEvent{kind: lspEvFailed, server: s, err: err})
		s.discard()

		return
	}

	s.smu.Lock()
	s.client = client
	s.smu.Unlock()

	s.postSharing(client.SupportsWorkspaceFolderChanges())

	stopping := make(chan struct{})

	go func() {
		select {
		case <-client.Done():
			select {
			case <-stopping:
			default:
				s.mgr.post(lspEvent{kind: lspEvExited, server: s})
			}
		case <-stopping:
		}
	}()

	defer close(stopping)

	for {
		op := s.next()
		if op.kind == lspOpStop {
			ctx, cancel := context.WithTimeout(context.Background(), lspStopTimeout)
			_ = client.Shutdown(ctx)

			cancel()

			return
		}

		s.apply(client, op)
	}
}

// discard keeps draining ops until a stop arrives so enqueue never piles up
// on a dead server; ops are dropped.
func (s *lspServer) discard() {
	s.qmu.Lock()
	s.queue = nil
	s.qmu.Unlock()
}

func (s *lspServer) apply(c *lsp.Client, op lspOp) {
	logf := s.mgr.log.addf

	switch op.kind {
	case lspOpOpen, lspOpChange:
		text := op.text

		if op.fromDisk {
			data, err := remote.ReadFile(op.abs)
			if err != nil || len(data) > maxEditableBytes {
				logf("[%s] skip %s: unreadable or over %d MB", s.cfg.Name, op.abs, maxEditableBytesMB)
				// Do not leave the server holding the older text.
				s.apply(c, lspOp{kind: lspOpClose, uri: op.uri})

				return
			}

			text = string(data)
			if decoded, _, _, ok := decodeText(data); ok {
				text = decoded
			}
		}

		s.smu.Lock()
		opened := s.sent[op.uri] != nil
		s.sent[op.uri] = &lspSent{version: op.version, lines: lsp.SplitLines(text), size: len(text)}
		s.smu.Unlock()

		var err error
		if op.kind == lspOpOpen || !opened {
			err = c.Notify("textDocument/didOpen", lsp.DidOpenParams{TextDocument: lsp.TextDocumentItem{
				URI: op.uri, LanguageID: op.langID, Version: op.version, Text: text,
			}})
		} else {
			err = c.Notify("textDocument/didChange", lsp.DidChangeParams{
				TextDocument:   lsp.VersionedTextDocumentIdentifier{URI: op.uri, Version: op.version},
				ContentChanges: s.contentChanges(c, op, text),
			})
		}

		if err != nil {
			logf("[%s] notify: %v", s.cfg.Name, err)
		}
	case lspOpHover:
		s.startHover(c, op)
	case lspOpDefinition:
		s.startDefinition(c, op)
	case lspOpCall:
		s.smu.Lock()
		sent := s.sent[op.uri]
		s.smu.Unlock()

		if op.call != nil {
			op.call(c, sent)
		}
	case lspOpSave:
		if s.sentDoc(op.uri) == nil {
			return
		}

		if err := c.Notify("textDocument/didSave", lsp.DidSaveParams{TextDocument: lsp.TextDocumentIdentifier{URI: op.uri}}); err != nil {
			logf("[%s] didSave: %v", s.cfg.Name, err)
		}
	case lspOpClose:
		if s.sentDoc(op.uri) == nil {
			return
		}

		s.smu.Lock()
		delete(s.sent, op.uri)
		s.smu.Unlock()

		if err := c.Notify("textDocument/didClose", lsp.DidCloseParams{TextDocument: lsp.TextDocumentIdentifier{URI: op.uri}}); err != nil {
			logf("[%s] didClose: %v", s.cfg.Name, err)
		}
	}
}

func (s *lspServer) sentDoc(uri string) *lspSent {
	s.smu.Lock()
	defer s.smu.Unlock()

	return s.sent[uri]
}

// explainLimit reports, once per server, that it could not handle a large
// document. Editing stays enabled.
func (s *lspServer) explainLimit(msg string) {
	s.mgr.post(lspEvent{kind: lspEvFunc, server: s, fn: func(context.Context) bool {
		if s.explained {
			return false
		}

		s.explained = true
		s.mgr.app.showToast("info", s.cfg.Name+" limit", msg+" Editing still works.")

		return true
	}})
}

// explainFailure explains a failed request on a document over maxFileBytes,
// the size servers commonly start refusing or timing out at. An unsupported
// method is not a size problem.
func (s *lspServer) explainFailure(sent *lspSent, err error) {
	var re *lsp.ResponseError
	if err == nil || sent == nil || sent.size <= maxFileBytes || (errors.As(err, &re) && re.Code == -32601) {
		return
	}

	if errors.As(err, &re) || errors.Is(err, context.DeadlineExceeded) {
		s.explainLimit("A request on this large file failed: " + err.Error() + ".")
	}
}

// showMessage passes on a server warning or error while it holds a large
// document, which is how servers announce their own size limits.
func (s *lspServer) showMessage(params json.RawMessage) {
	var p struct {
		Type    int    `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(params, &p) != nil || p.Type > 2 || p.Message == "" {
		return
	}

	s.smu.Lock()
	large := false
	for _, sent := range s.sent {
		large = large || sent.size > maxFileBytes
	}
	s.smu.Unlock()

	if large {
		s.explainLimit(p.Message)
	}
}

// contentChanges picks the didChange payload: the incremental range edit when
// the server accepts it, else the whole text.
func (s *lspServer) contentChanges(c *lsp.Client, op lspOp, text string) []lsp.ContentChange {
	if op.change != nil && !op.fromDisk && c.SyncKind() == lsp.SyncIncremental {
		return []lsp.ContentChange{*op.change}
	}

	return []lsp.ContentChange{{Text: text}}
}

// onNotify runs on the client's read goroutine and must not block.
func (s *lspServer) onNotify(method string, params json.RawMessage) {
	if method == "$/progress" {
		s.onProgress(params)

		return
	}

	if method == "window/showMessage" {
		s.showMessage(params)

		return
	}

	if method != "textDocument/publishDiagnostics" {
		return
	}

	var p lsp.PublishDiagnosticsParams
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}

	s.smu.Lock()
	sent := s.sent[p.URI]
	s.smu.Unlock()

	// A response for an older version than the one last sent is stale.
	if p.Version != nil && (sent == nil || *p.Version < sent.version) {
		return
	}

	var lines []string
	if sent != nil {
		lines = sent.lines
	}
	diags := make([]lspDiag, 0, len(p.Diagnostics))
	for _, d := range p.Diagnostics {
		if d.Severity == lsp.SeverityHint {
			continue
		}

		if isTemplateCSSDiag(lines, d) {
			continue
		}

		diags = append(diags, newLSPDiag(lines, d))
	}

	ev := lspEvent{kind: lspEvDiag, server: s, uri: p.URI, diags: diags}
	if p.Version != nil {
		ev.version, ev.hasVersion = *p.Version, true
	}

	s.mgr.post(ev)
}
