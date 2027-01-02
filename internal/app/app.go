package app

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/chinmay-sawant/ownframe"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/merge"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/terminal"
)

// shellViewportPinZ is the lowest z-index pinned to the viewport. It sits on
// the editor's z band so the fixed shell stays put while the page scrolls.
const shellViewportPinZ = 10

const (
	defaultWidth  = 1500
	defaultHeight = 900
	minWidth      = 720
	minHeight     = 540

	activityW           = 46
	sideWidth           = 268
	detailsWidth        = 280
	windowControlTop    = 42
	windowControlBottom = 24
	tabStripH           = 38
	crumbH              = 30

	windowControlLeft = activityW + sideWidth
	editorBodyTop     = windowControlTop + tabStripH + crumbH

	// drawerMaxExtra allows the file/source-control drawer to expand 30%
	// beyond its 268 px base (268*0.3=80.4), like the VS Code sidebar resize.
	// drawerMaxW is the widest drawer in 1x pixels.
	drawerMaxExtra = 80
	drawerMaxW     = sideWidth + drawerMaxExtra

	rowH = 20

	codeGutter   = 54
	codePadRight = 22
	codeCellW    = codeFontPx * monoAdvance // one column of the editor face
	diffCellW    = codeFontPx * monoAdvance // the diff face is the same
	diffUnifiedW = 46 + 46 + 20 + 18
	diffSplitW   = 44 + 12
	wrapMinCols  = 8

	treeRowH     = 26
	treeHeadH    = 34
	treeFilterH  = 42
	treeFootH    = 32
	treeInnerPad = 5
	treeThumbMin = 18

	histHeadH    = 58
	histRowH     = 42
	histFileH    = 30
	histPreviewH = 18
	histSplitH   = 7
	histMinH     = 120
	changesHeadH = 28
	// changesHeadToolsH is the two-row header shown with working-tree actions.
	changesHeadToolsH = 54
	// changesSelectH is the "N selected" bar shown while files are multi-selected.
	changesSelectH = 30
	changesMinH    = 120

	historyMinRatio      = 0.18
	historyMaxRatio      = 0.82
	historyDefaultRatio  = 0.55
	defaultSplitRatio    = 0.5
	branchLogLimit       = 16
	branchPickerPad      = 122
	branchPickerRowH     = 26
	branchPickerMinRows  = 4
	paneScrollW          = 8
	paneThumbMin         = 24
	thumbCellH           = 14
	historyExpandedRows  = 3
	historyAutoRows      = 8
	historyAutoPad       = 4
	historyMetaH         = 22
	historyExpandedFiles = 5
	historyTipGap        = 2
	historyTipFlipH      = 96
	changeRowH           = 38
	changesSectionH      = 24
	changeListPad        = 6
	historyPad           = 8
	historyTipBody       = 280
	historyStep          = 0.03
	editorBorderPad      = 2
	actionPair           = 2
	halfDivisor          = 2
	roundHalf            = 0.5
	treeWheelRows        = 3.0

	maxRecent = 4
	// maxFieldLen caps every single-line search/filter input (palette,
	// workspace search/replace, find, explorer filter, branch, browse, and
	// project path). The templates carry the same maxlength="255" so the
	// engine clamps typing/paste; the Go clamp below covers restored
	// state and programmatic sets.
	maxFieldLen   = 255
	treeParentPad = 2

	scrollStep = 96
	pageScroll = 420
	treePad    = 8
	treeIndent = 14
)

// App owns the workspace, the open documents, and the page. Every handler
// ends in one refresh; no timer and no background goroutine is involved.
type App struct {
	revisions   revisionBrowser
	page        *ownframe.Page
	ws          *workspace
	editorDrag  editorScrollDrag
	minimapDrag editorScrollDrag

	changes            changeSet
	branchChanges      changeSet
	branchPath         string
	statuses           map[string]string
	view               View
	fileNav            *modifiedNav
	summary            changeSummary
	changeNav          changeNavigation
	firstChangePending string

	mode       string
	filter     string
	folders    map[string]bool
	treeOffset int
	// explSel is the explorer multi-select: Ctrl+click toggles a row,
	// Shift+click extends the range, and Copy/Cut stage every selected row.
	// explAnchor is the range start.
	explSel    map[string]bool
	explAnchor string
	treeDrag   bool
	treeDragAt int
	// thumbDy is the total pointer travel of the current drag (see onDragMove).
	thumbDy        float64
	treeScale      float64
	treeWheelAccum float64

	// drawerExtra widens the file/source-control drawer beyond sideWidth,
	// up to drawerMaxExtra (about 30%), like the VS Code sidebar resize.
	// drawerDrag resizes the drawer via the drawer-resize handle.
	drawerExtra int
	// detailsNewer says details was opened after the chat, for a window that
	// has room for only one of them.
	detailsNewer    bool
	drawerDrag      bool
	drawerDragExtra int
	drawerDx        float64

	tabs   []string
	active int
	docs   map[string]*fileDoc
	// publishedImages remembers which image documents the page already holds.
	// Page.SetImage clones the bytes, so a frame must not re-register an
	// unchanged image on every refresh.
	publishedImages map[string]*imageDoc

	// tabStart is the first visible tab per editor group. The strip shows
	// full-width tabs with scroll arrows instead of squeezing them.
	tabStart [2]int
	tabDrag  *tabDragState
	explDrag *treeDragState
	sideSec  sideSectionState
	lineHist lineHistoryState
	// minimapOn draws the overview strip beside the editor (off by default).
	minimapOn bool

	split           bool
	splitAxis       splitAxis
	paneCount       int
	splitRowRatio   float64
	groups          []groupState
	focusGroup      int
	tabs2           []string
	active2         int
	splitRatio      float64
	scrollGroup     [2]int
	splitWheelAccum [2]float64

	// tabScroll remembers the vertical pixel offset per open path per
	// group, so switching tabs restores the tab's own position instead of
	// zeroing the group. Same path can differ per side. Runtime only: it
	// is never persisted to the session.
	tabScroll [2]map[string]int
	// scrollXGrp is the per-group horizontal offset in split mode.
	// Single-pane mode keeps using scrollX; entering a split seeds
	// group 0 from scrollX, and collapsing copies group 0 back.
	scrollXGrp [2]int
	// splitDrag tracks an in-progress split-divider drag: start pins the
	// ratio at grab time and dx accumulates the pointer delta in page px.
	splitDrag splitDividerDrag

	editing   bool
	edit      *edit.Buffer
	dirty     map[string]bool
	editCaret int
	// Caret blink state, see caret_blink.go.
	caretOff  bool
	caretSeen int
	caretDue  time.Time
	// viewPointerHook is a test seam for the pointer position (line, col) used by read-only Go to Definition.
	viewPointerHook func() (int, int, bool)
	// editorMenu is what the last editor right-click landed on.
	editorMenu editorMenu
	editAnchor int
	// bracketOn flashes the match of the bracket at the caret; BracketLine
	// and BracketFrom/To locate it in source coordinates.
	bracketOn    bool
	bracketCache bracketMatchCache
	bracketLine  int
	bracketFrom  int
	bracketTo    int
	editUndo     []editRecord
	undoPark     undoPark  // per-file histories parked while a buffer is closed (undo_history.go)
	undoLoad     *undoLoad // stored history being loaded in the background (persist_undo.go)
	editRun      editRun   // see text_edit_coalesce.go
	editRedo     []editRecord
	// revertUndo/revertRedo store forward hunk patches for Ctrl+Z restore
	// after a mistaken discard. Separate from editUndo so text and hunk
	// histories never clobber each other.
	revertUndo []revertUndoEntry
	revertRedo []revertUndoEntry
	dragSelect bool

	// pressAt/pressOffset/pressCountN track double and triple clicks in the
	// edit body.
	pressAt     time.Time
	toastTimer  *time.Timer
	pressOffset int
	pressCountN int

	// A claimed editor gesture receives a press on mouse-down and may replay
	// that press as a tap on release. Only the first delivery edits selection.
	editorPressClaimed bool
	dialogPress        dialogPress
	editorPressHandled bool

	selX      float64
	selY      float64
	menuOpen  bool
	menuX     int
	menuY     int
	menuItems []menuViewRow
	crumbMenu breadcrumbMenuState
	// pendingFocus is a control id the next tick focuses once the panel that
	// owns it has been laid out. Click handlers run inside the window's
	// redraw batch, so a panel they open is not in the form state yet when
	// the handler asks for its input.
	pendingFocus string

	searchOpen           bool
	searchQuery          string
	searchCase           bool
	searchHits           []workspaceHit
	searchIndex          int
	searchScroll         historyScroll
	searchDrag           bool
	searchDragAt         int
	searchDragScale      float64
	palScroll            historyScroll
	palScrollKey         string
	palDrag              bool
	palDragAt            int
	palDragScale         float64
	searchReturn         string
	searchNote           string
	searchTruncated      bool
	searchToken          int
	searchBusy           bool
	searchTaskID         int
	searchProgressDone   int
	searchProgressTotal  int
	searchResult         chan searchReply
	searchCancel         context.CancelFunc
	replaceBusy          bool
	replaceTaskID        int
	replaceScanToken     int
	replaceScanCancel    context.CancelFunc
	replaceScanResult    chan replaceScanReply
	replacePlan          *replacePlan
	replaceApplying      bool
	replaceApplyToken    int
	replaceApplyResult   chan replaceApplyReply
	replaceApplyCancel   context.CancelFunc
	replaceProgressDone  int
	replaceProgressTotal int
	replaceJournalRoot   string

	diffPath      string
	diffSplit     bool
	diffRows      []diffRow
	diffRowsGen   uint64
	diffRowsSeq   uint64
	diffRowsCache map[diffRowsCacheKey]diffRowsCacheEntry
	diffWrap      diffWrapCache
	diffWrapCache map[diffWrapKey][]diffRow
	// changeStarts caches diffChangeStarts for the current display rows.
	// fillDiffFile and fileNavChangeRows both scanned every row on every
	// frame; the rows only change when diffRowsGen moves or the wrap shape
	// (wrap on/off, column budget) changes, so the starts are cached on
	// that key instead of rescanned per frame.
	changeStarts     []int
	changeStartsGen  uint64
	changeStartsWrap bool
	changeStartsCols [2]int
	changeStartsN    int
	changeStartsOK   bool
	changesScroll    changesScroll
	changesDrag      bool
	changesDragAt    int
	changesScale     float64
	diffSource       string
	agentChanges     changeSet // "agent" source: the session's proposals as diffs
	agentPath        string
	agentSession     string
	selected         map[string]bool

	// Merge editor state. The result text is the source of truth; parsed
	// conflicts and the current index are derived from it after every change.
	// mergeStamp guards against another process rewriting the working file.
	mergeOpen        bool
	mergePath        string
	mergeResult      string
	mergeConflicts   []merge.Conflict
	mergeIndex       int
	mergeCompare     bool
	mergeDirty       bool
	mergeStamp       mergeFileStamp
	mergeBase        string
	mergeBaseSource  string
	mergeBaseLines   int
	mergeUnavailable bool
	mergeNote        string
	mergeRows        []mergeRow
	mergeCols        int // columns a note row holds, from the last fill

	popup        popupState
	confirmOpen  bool
	confirmKind  string
	confirmPaths []string
	confirmTitle string
	confirmMsg   string
	// commitDialogOpen shows the commit dialog over the working tree.
	// commitDialogMsg is the message draft: cancel and failure keep it,
	// only a successful commit clears it. commitDialogErr is the inline
	// error for an empty message or a failed git commit.
	commitDialogOpen bool
	commitDialogMsg  string
	commitDialogErr  string
	// commitDialogAmend turns the dialog into an amend of the last commit.
	// commitAmendDraft holds the normal draft while amend is open.
	commitDialogAmend bool
	commitDialogNote  string
	commitAmendDraft  string
	// confirmPending holds the dirty tabs a Save/Don't Save choice acts on.
	// Paths are stored instead of indices because indices shift as tabs
	// close; the arms resolve the index at execution and close descending.
	confirmPending []tabRef
	// confirmAfter continues the original action after the dialog resolves:
	// "close-one", "bulk", "evict-open", "merge-leave", or "close-split".
	confirmAfter string
	// confirmEvictGroup/confirmEvictPath is the file to open after an
	// eviction dialog resolves.
	confirmEvictGroup int
	confirmEvictPath  string
	// confirmEvictPinned re-opens through the pinned matrix when the
	// evicted open came from a pinned entry point.
	confirmEvictPinned bool
	// confirmBulkGroup/confirmBulkPaths remember the full close set for a
	// bulk dialog, so Cancel closes nothing and Save/Don't Save close all.
	confirmBulkGroup int
	confirmBulkPaths []string
	// confirmMerge marks a dialog whose Save arm writes the merge result
	// instead of the plain buffer.
	confirmMerge bool
	// confirmProceed continues the original action with the button-press
	// context, so callers with bespoke close behavior keep it.
	confirmProceed func(context.Context) error

	// autoSave is off or afterDelay; autoSaveDelayMs is the debounce for
	// afterDelay. autosaveGen drops stale timer fires; autosaveDue is the
	// next on-loop save time; autosaveTimer is the pending debounce timer.
	autoSave        string
	autoSaveDelayMs int
	autosaveGen     int
	autosaveDue     int64
	autosaveTimer   *time.Timer

	commits       commitLog
	branches      []branchRow
	headBranch    string
	scm           scmState // active repository of a multi-root workspace
	historyRef    string
	historyLabel  string
	branchOpen    bool
	branchQuery   string
	commitDetails map[string]*changedFile
	commitKeys    []string
	commitErrors  map[string]string
	commitOpen    string
	commitFile    string
	commitRows    []diffRow
	commitPreview []diffRow
	patchLoader   *commitPatchLoader
	branchLogs    *branchLogCache
	// blameOn toggles the per-line blame gutter (off by default). The async
	// blameLoader reads git off the page loop; blameCache holds the finished
	// lines per path and blamePending dedups in-flight stat keys.
	blameOn          bool
	blameLoader      *blameLoader
	blameCache       map[string]blameEntry
	blamePending     map[string]bool
	historyScroll    historyScroll
	historyLimit     int
	historyDone      bool
	historyListDrag  bool
	historyListAt    int
	historyListScale float64
	historyToken     int
	historyLoad      chan historyLoadReply

	historyRatio  float64
	historyManual bool
	historyStart  float64
	historyDrag   bool
	historyDy     float64
	hoverCommit   string
	hoverPath     string
	commitTip     commitFloatView
	inlineCard    inlineCard
	cardDraft     string
	cardNote      string

	// cardDrag moves the inline card by its header. cardDx/cardDy accumulate
	// the pointer delta and cardStartLeft/Top pin the drag origin so the card
	// can roam left, right, up, and down inside the page.
	cardDrag      bool
	cardDx        float64
	cardDy        float64
	cardStartLeft int
	cardStartTop  int

	details       bool
	problemsOpen  bool
	problemScroll historyScroll
	devOn         bool
	windowControl bool
	// fpsCLI/fpsCLISet carry the --fps override: CLI wins over settings,
	// default is uncapped. -1/0 both mean uncapped.
	fpsCLI    int
	fpsCLISet bool

	// zoom is the layout multiplier, 1 for 100 percent. It scales the row
	// grid, the window controls, and the reader fonts together, and persists per
	// workspace in the session.
	zoom float64

	// fontSize is the global base font in px (default 12, 8..24). It feeds
	// the zoom font table and persists in the session (missing → global →
	// builtin) and in the global settings file.
	fontSize float64
	// zoomPerView holds v1 per-view overrides (editor/terminal only).
	// Missing views follow the global zoom. CSS-only v1; zx/zf stay global.
	zoomPerView map[string]float64

	scrollY int
	// viewGen is the page render generation when the view was last published;
	// viewUnrendered says no render has happened since. See publishView.
	viewGen             uint64
	viewUnrendered      bool
	viewportH           int
	scrollPending       bool
	scrollTarget        int
	lastScroll          int
	toast               toastView
	notificationOpen    bool
	notificationHistory []notificationRecord
	activityTasks       map[int]*activityTask
	activityTaskSeq     int
	activityEvents      chan activityEvent

	settingsOpen bool
	theme        string
	// tabSize is the global indent width (0 = auto per file).
	// insertSet/insertSpaces pin the global indent style (default spaces).
	// ecSet/useEditorConfig gate .editorconfig (default on).
	// indentByFile pins per-file overrides.
	tabSize         int
	insertSet       bool
	insertSpaces    bool
	ecSet           bool
	useEditorConfig bool
	indentByFile    map[string]indentOverride
	// ecCache memoizes parsed .editorconfig files by path.
	// trimMode is the global trailing-whitespace mode ("" = auto).
	ecCache  map[string]ecFile
	trimMode string
	// explorerInput is the inline new-file / rename prompt state.
	explorerInput explorerInputState
	// replaceOpen shows the in-file replace bar. findError carries an
	// invalid-regex message; replaceRegex/replaceWholeWord are the in-file
	// matcher toggles. searchRegex/searchWholeWord/searchReplace are the
	// workspace search toggles and replacement text; searchError, searchTotal
	// and searchCapped report the last pass; replaceCheck stages one
	// checkbox per file path. The replace journal holds applied files for
	// the explicit workspace undo.
	replaceOpen       bool
	findError         string
	replaceRegex      bool
	replaceWholeWord  bool
	searchRegex       bool
	searchWholeWord   bool
	searchReplace     string
	searchError       string
	searchTotal       int
	searchCapped      bool
	replaceCheck      map[string]bool
	replaceJournal    []appliedFile
	replaceJournalOK  bool
	replaceJournalMsg string
	replaceSkipped    replaceSkipped
	// settingsPath is the global settings file; settings is the last
	// loaded/saved snapshot; settingsLast debounces writes; settingsTab
	// selects the Settings panel section; settingsNote is the panel note.
	// keymapCapture holds the action awaiting a capture chord;
	// keymapPending* hold a conflicted rebind awaiting Swap/Replace/Cancel.
	settingsPath string
	settings     globalSettings
	settingsLast string
	// Match-OS theme mode (theme_os.go).
	themeOS               bool
	themeLight            string
	themeDark             string
	osTheme               osThemeState
	settingsTab           string
	settingsNote          string
	openCode              openCodeRuntime
	mcp                   mcpRuntime
	review                codeReviewState
	keymapCapture         string
	keymapPendingAction   string
	keymapPendingChord    string
	keymapPendingOthers   []string
	pendingExcludesScan   []string
	pendingExcludesSearch []string
	// scanDraft/searchDraft hold the raw Files & Search textarea content
	// while the panel is open. Drafts validate live; only valid globs save.
	scanDraft     string
	scanTouched   bool
	searchDraft   string
	searchTouched bool
	// scanHidden counts files the live scan excludes hide, measured when
	// the patterns applied. Walk-time pruning removes matches from Files,
	// so the count is parked here instead of recomputed.
	scanHidden int
	// scanFilter is the compiled excludes snapshot used by scan and
	// search.
	scanFilter      *scanExcludes
	fileMenu        bool
	projectOpen     bool
	projectQuery    string
	recentRoots     []string
	browseOpen      bool
	browseRoot      string
	browseFilter    string
	browseList      browseListWindow
	browseDrag      bool
	browseDragAt    int
	browseDragScale float64
	// settingsScrollOffset is the pixel offset of the settings tab
	// content (see settings_scroll.go); the metrics below come from the
	// last layout and feed the auto edge rail.
	settingsScrollOffset int
	// settingsRailStale holds the edge rail hidden after a tab switch or
	// dialog open until a fresh measure (tick, wheel, drag) replaces the
	// metrics: measuring right after Redraw reads the previous frame's
	// boxes and would publish the old tab's rail geometry.
	settingsRailStale  bool
	settingsWheelAccum float64
	settingsViewH      int
	settingsContentH   int
	// settingsViewXYWH is the viewport box from the last layout, in page
	// coords, with the panel origin beside it: the fixed rail is
	// published panel-relative (see fillSettingsScroll).
	settingsViewX     int
	settingsViewY     int
	settingsViewW     int
	settingsPanelX    int
	settingsPanelY    int
	settingsDrag      bool
	settingsDragAt    int
	settingsDragScale float64
	fileAlert         string
	// wslNote explains why a WSL folder fell back to the Windows share.
	wslNote      string
	paletteOpen  bool
	recent       []string
	paletteQuery string
	paletteIndex int
	// paletteMode is the quick-open overlay mode: files, symbols, recent,
	// or goto. The input box is shared; symbolQuery mirrors the query while
	// the overlay is in symbols mode, and symbolScope pins Ctrl+Shift+O to
	// the active file. symIndex is the lazy workspace symbol cache.
	paletteMode string
	symbolQuery string
	symbolScope string
	symIndex    *symbolIndex
	// closedTabs is the LIFO closed-tab stack for Ctrl+Shift+T reopen.
	closedTabs []closedTab
	// previewTab is the per-group preview-tab slot. pinned is the per-group
	// pin set.
	previewTab [2]string
	pinned     [2]map[string]bool
	nav        []string
	navAt      int
	ctrl       bool
	shift      bool
	alt        bool
	tests      testExplorer  // test_explorer.go
	coverage   coverageState // coverage_ui.go
	// enterTaken marks an Enter press that was not for the edit buffer.
	enterTaken bool
	// submitTaken drops the Submit of an Enter that pressed a menu button.
	submitTaken bool
	// lastClickAction/lastClickAt detect double-clicks app-side: the engine
	// reports press-down and click-up with no press count, so two clicks on
	// the same file or tab inside doubleClickWindow pin instead of
	// previewing. Runtime only, never persisted.
	lastClickAction string
	lastClickAt     time.Time
	// pasteStaged is one in-app file copy staged for Ctrl+V. It is the
	// Task 3 seam: the explorer Copy menu row stages here (see
	// stageExplorerCopy), and the Ctrl+V/menu paste path consumes it
	// before reading the OS clipboard.
	pasteStaged *pasteStagedCopy
	preview     bool
	wrap        bool
	// stickyOff disables the pinned enclosing-symbol headers. Default
	// false: headers show whenever the mode and file allow them.
	stickyOff bool
	// lineNumbersOff hides the line-number digits (the gutter keeps its
	// width so carets, clicks, and folds stay aligned). whitespaceOn draws
	// spaces as dim dots. Both persist in the session.
	lineNumbersOff bool
	// wrapByFile holds per-file soft-wrap overrides (wrap_file.go).
	wrapByFile   map[string]bool
	whitespaceOn bool
	scrollX      int
	viewportCols int
	// viewportW is the page width the view was last built for.
	viewportW  int
	findOpen   bool
	findQuery  string
	findCase   bool
	findIndex  int
	findHits   []findHit
	findReturn string
	// findDiff marks a bar that searches the diff; findKey and findPath name
	// what the hits were indexed from.
	findDiff bool
	findKey  diffFindKey
	findPath string
	findPane int
	// findAnchor is where a changed query starts looking, findSeenY the
	// offset the find bar last left the view at, findMark the diff match.
	findAnchor findPlace
	findSeenY  int
	findMark   findMark
	// findStarts caches diffRowStarts.
	findStarts    []int
	findStartsFor *diffRow
	findStartsN   int
	// replaceQuery is the in-file replacement text for the replace row.
	replaceQuery string

	watch                 *remote.Watcher
	watchCancel           context.CancelFunc
	watchUpdates          chan watchUpdate
	watchNote             string
	watchErr              *AppError
	reloadChangesInFlight atomic.Bool

	// Async directory loader: single background worker, per-path tokens.
	// walkTree and onToggleDir enqueue only; receiveDirLoads installs.
	dirLoads          map[string]int
	dirLoadTaskByPath map[string]int
	dirLoadCancelByID map[int]context.CancelFunc
	dirLoadSeq        int
	dirLoadReq        chan dirLoadRequest
	dirLoadResult     chan dirLoadReply
	dirLoadCtx        context.Context
	dirLoadCancel     context.CancelFunc
	// dirLoadNote is the last slow load (>500ms) for the Frame tab hook.
	dirLoadNote string

	// Quick-open disk fallback state.
	paletteBusy bool
	paletteNote string

	// Embedded terminal panel. Hiding the panel keeps its shells running;
	// project switches close them and leave the panel empty.
	term       *terminal.Manager
	termOpen   bool
	termFocus  bool
	termHeight int
	termDrag   bool
	termSel    termSelection
	// menuField is the text field the context menu was opened on.
	menuField          string
	termDragStartH     int
	termDragDy         float64
	termScroll         int
	termTotalLines     int
	termVersion        uint64
	termRunning        bool
	termNote           string
	termProfiles       []terminal.ShellProfile
	termCols           int
	termRows           int
	termAppCursor      bool
	termBracketedPaste bool

	// palx holds command palette extras: recently used commands, the ref
	// comparison, and cached task/stash discovery (see palette_commands.go).
	palx paletteExtra
	// peek is the peek / call hierarchy / implementations panel.
	peek navState
	// graph is the code / package graph overlay.
	graph graphState

	lspm        *lspManager
	multiSearch multiSearchState
	debug       *debugState

	// startupGit carries the git read StartReloadChanges began; nil once the
	// first tick has applied it.
	startupGit     chan gitSnapshot
	startupApplied func()

	recovery     recoveryState
	multiLife    multiLifecycle // multiroot_lifecycle.go
	sessionPath  string
	sessionLast  string
	sessionReady bool
	// External-change guard for dirty buffers (external_change.go).
	diskBase        map[string]diskBaseline
	extPrompted     map[string]diskBaseline
	extPath         string
	extCur          diskBaseline
	extSave         bool
	extResults      chan []extResult
	extBusy         bool
	extLast         time.Time
	extTimer        *time.Timer
	extRaw          []byte
	extCompare      extCompareState
	sessionRestored bool
	scanLimit       int
}

// New scans the workspace, builds the page, and opens the README. An empty
// root uses the embedded sample project.
func New(root string) (*App, error) { return NewWithLimit(root, 0) }

// NewWithLimit is New with a file scan budget. A limit of zero or less uses
// the default MaxWorkspaceFiles.
func NewWithLimit(root string, limit int) (*App, error) {
	var (
		ws  *workspace
		err error
	)

	switch {
	case root == "":
		ws, err = loadSampleWorkspace()
	case limit > 0 && limit != MaxWorkspaceFiles:
		ws, err = loadDiskWorkspaceWithLimit(root, limit)
	default:
		ws, err = loadDiskWorkspaceLazy(root)
	}

	if err != nil {
		return nil, err
	}

	a := &App{
		ws:                 ws,
		docs:               map[string]*fileDoc{},
		dirty:              map[string]bool{},
		folders:            map[string]bool{},
		statuses:           map[string]string{},
		commitDetails:      map[string]*changedFile{},
		commitErrors:       map[string]string{},
		selected:           map[string]bool{},
		mode:               "explorer",
		diffSource:         "working",
		historyRatio:       historyDefaultRatio,
		splitRatio:         defaultSplitRatio,
		splitRowRatio:      defaultSplitRatio,
		groups:             make([]groupState, 2),
		tabScroll:          [2]map[string]int{{}, {}},
		viewportH:          defaultHeight,
		viewportW:          defaultWidth,
		devOn:              true,
		wrap:               true,
		branchLogs:         newBranchLogCache(branchLogLimit),
		searchResult:       make(chan searchReply, 1),
		replaceScanResult:  make(chan replaceScanReply, 1),
		replaceApplyResult: make(chan replaceApplyReply, 1),
		activityEvents:     make(chan activityEvent, 32),
		blameCache:         map[string]blameEntry{},
		blamePending:       map[string]bool{},
		scanLimit:          ws.Limit,
		historyLimit:       maxCommits,
		historyScroll:      historyScroll{Limit: maxCommits},
		historyLoad:        make(chan historyLoadReply, 1),
		term:               terminal.NewManager(),
		termHeight:         termDefaultHeight,
		autoSave:           autoSaveOff,
		autoSaveDelayMs:    autoSaveDefaultDelay,
		theme:              "midnight",
		fontSize:           defaultFontSize,
		zoom:               1,
		settingsTab:        "appearance",
		settings:           zeroSettings(),
		openCode:           newOpenCodeRuntime(),
		review:             newCodeReviewState(),
	}
	a.term.SetNotify(a.requestTerminalFrame)
	a.startDirLoader()

	// The global settings path is recorded here, but the file loads in
	// EnableSession (settings first, session fallback). New alone never
	// touches the user config directory, so tests stay hermetic; the
	// literal above already carries the builtin defaults.
	if settingsPath, err := defaultSettingsPath(); err == nil {
		a.settingsPath = settingsPath
	}

	if ws.Sample {
		a.folders["backend"] = true
		a.folders["web"] = true
	}
	for _, id := range ws.openRootIDs() {
		a.folders[id] = true
	}

	if ws.Sample {
		a.changes = sampleChangeSet()
		a.useSampleHistory()
	} else {
		a.changes = changeSet{Note: "Open Source Control to read the working tree."}
	}

	a.statuses = statusMap(a.changes)
	a.syncFileNav()
	a.selectFirstDiff()
	a.recentRoots = rememberRecentProject(loadRecentProjects(), ws.Root)
	saveRecentProjects(a.recentRoots)

	page, err := ownframe.New(ownframe.Config{
		DevTools:         true,
		Title:            "Code Review",
		Render:           renderAppPage,
		RetainState:      true,
		FontPaths:        terminal.SymbolFonts(),
		Width:            defaultWidth,
		Height:           defaultHeight,
		MinWidth:         minWidth,
		MinHeight:        minHeight,
		Scrollbar:        ownframe.ScrollbarHidden,
		DisableWheelZoom: true,
		DisableKeyZoom:   true,
	})
	if err != nil {
		return nil, err
	}

	a.page = page
	_ = a.page.SetTheme(a.activeThemeCSS())
	if !ws.Sample {
		// New has no caller context. The patch worker lives for the app and
		// Close cancels its in-flight git read.
		a.patchLoader = NewCommitPatchLoader(ws.Root, maxCommitPatchCache)
		// The blame worker lives for the app too; Close cancels its
		// in-flight git read.
		a.blameLoader = NewBlameLoader(ws.Root)
	}

	page.Handle(ownframe.Handlers{
		Click:          a.onClick,
		Press:          a.onPress,
		Change:         a.onChange,
		KeyDown:        a.onKeyDown,
		KeyUp:          a.onKeyUp,
		ClaimKey:       a.claimKey,
		Submit:         a.onSubmit,
		Hover:          a.onHover,
		DragStart:      a.onDragStart,
		DragMove:       a.onDragMove,
		DragEnd:        a.onDragEnd,
		Wheel:          a.onWheel,
		Type:           a.onType,
		Backspace:      a.onBackspace,
		DeleteWord:     a.onDeleteWord,
		Copy:           a.onCopy,
		Cut:            a.onCut,
		Paste:          a.onPaste,
		SelectAll:      a.onSelectAll,
		Undo:           a.onUndo,
		Redo:           a.onRedo,
		ContextMenuFor: a.contextMenuForPage,
		MenuAction:     a.MenuAction,
		PresentMenu:    a.presentMenu,
	})
	page.Scroll().SetWindowing(true)
	// The window scrolls the page to drive the editor's row window, so the
	// shell chrome (titlebar, activity rails, sidebar, statusbar) must stay
	// on the viewport. Pin every layer at the editor's z band (10) and above;
	// scrolling content stays below it.
	page.Scroll().SetViewportPinZ(shellViewportPinZ)
	page.SetScrollWindow(a.onScroll)
	page.SetTick(a.tickWatch)

	a.openInitial()
	a.refresh()

	return a, nil
}

// Page returns the page Run opens.
func (a *App) Page() *ownframe.Page { return a.page }

// View returns the last data snapshot. Tests use it.
func (a *App) View() View { return a.view }

// SetDevTools turns the dock on or off and repaints the status chip.
func (a *App) SetDevTools(on bool) {
	a.devOn = on
	a.page.Window().SetDevTools(on)
	a.refresh()
}

// openInitial opens the README, or the first file when there is none.
func (a *App) openInitial() {
	target := "README.md"

	if a.ws.ByPath[target] == nil {
		if len(a.ws.Files) == 0 {
			return
		}

		target = a.ws.Files[0].Path
	}

	a.docs[target] = a.ws.openDoc(target)
	a.tabs = []string{target}
	a.active = 0
	a.ensurePinnedMaps()
	// The initial tab is pinned so the first single-click appends
	// instead of replacing the only tab.
	a.pinned[0][target] = true
	a.previewTab[0] = ""
	a.addRecent(target)
	a.resetNavHistory(target)
}

// refresh publishes one snapshot.
func (a *App) refresh() {
	a.view = a.buildView()
	a.publishPreviewImages()
	a.publishView()
	a.persistSession()
}
