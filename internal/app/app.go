package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chinmay-sawant/ownframe"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/merge"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/terminal"
	"github.com/chinmay-sawant/own-code/internal/wsl"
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
	codeCellW    = 7.33 // monospace advance at the 12.2 px editor font
	diffCellW    = 7.2  // monospace advance at the 12 px diff font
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
	changesMinH  = 120

	historyMinRatio      = 0.18
	historyMaxRatio      = 0.82
	historyDefaultRatio  = 0.55
	defaultSplitRatio    = 0.5
	branchLogLimit       = 16
	branchPickerPad      = 122
	branchPickerRowH     = 26
	branchPickerMinRows  = 4
	changesRailTop       = 62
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
	drawerExtra     int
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
	// viewPointerHook is a test seam for the pointer position (line, col) used by read-only Go to Definition.
	viewPointerHook func() (int, int, bool)
	editAnchor      int
	// bracketOn flashes the match of the bracket at the caret; BracketLine
	// and BracketFrom/To locate it in source coordinates.
	bracketOn    bool
	bracketCache bracketMatchCache
	bracketLine  int
	bracketFrom  int
	bracketTo    int
	editUndo     []editRecord
	undoPark     undoPark // per-file histories parked while a buffer is closed (undo_history.go)
	editRun      editRun  // see text_edit_coalesce.go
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
	selX        float64
	selY        float64
	menuOpen    bool
	menuX       int
	menuY       int
	menuItems   []menuViewRow
	crumbMenu   breadcrumbMenuState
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
	recentOpen      bool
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
	settingsViewH        int
	settingsContentH     int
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
	findOpen     bool
	findQuery    string
	findCase     bool
	findIndex    int
	findHits     []findHit
	findReturn   string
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
	term               *terminal.Manager
	termOpen           bool
	termFocus          bool
	termHeight         int
	termDrag           bool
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

	lspm  *lspManager
	debug *debugState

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

// publishPreviewImages registers the image files and diagram strips the
// current documents hold.
func (a *App) publishPreviewImages() {
	if a.page == nil {
		return
	}

	if a.publishedImages == nil {
		a.publishedImages = map[string]*imageDoc{}
	}

	current := make(map[string]*imageDoc, len(a.docs))

	for _, doc := range a.docs {
		if doc == nil {
			continue
		}

		if doc.Image != nil {
			current[doc.Image.Src] = doc.Image
		}

		for _, row := range doc.Preview {
			if row.Image == "" || len(row.png) == 0 {
				continue
			}

			a.page.SetImage(row.Image, row.png)
		}
	}

	for src, img := range current {
		if a.publishedImages[src] == img {
			continue
		}

		a.page.SetImage(src, img.Bytes)
		a.publishedImages[src] = img
	}

	// Drop bytes for images whose document was closed or reloaded.
	for src := range a.publishedImages {
		if _, ok := current[src]; ok {
			continue
		}

		a.page.SetImage(src, nil)
		delete(a.publishedImages, src)
	}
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

// File drawer geometry, kept next to window-control.css so the recent flyout lands
// beside the toggle row the way a submenu does.
const (
	fileDrawerLeft = 14
	fileDrawerW    = 280
	fileFlyoutGap  = 8
	fileFlyW       = 260
	fileDrawerPad  = 6
	fileItemH      = 30
)

// recentFlyoutX puts the recent flyout just right of the file drawer. The
// flyout is absolutely positioned inside the drawer, so this is relative
// to the drawer box.
func (a *App) recentFlyoutX() int {
	return a.zx(fileDrawerW) + a.zx(fileFlyoutGap)
}

// recentFlyoutY aligns the flyout with the third File menu row.
func (a *App) recentFlyoutY() int {
	return a.zx(fileDrawerPad) + 2*a.zx(fileItemH)
}

// recentRootRows lists recently opened project roots with the active one marked.
func (a *App) recentRootRows() []recentRootRow {
	rows := make([]recentRootRow, 0, len(a.recentRoots))
	labelWidth := fileFlyW - 2*fileDrawerPad - 2*10 - 2
	fontSize := 11 * a.baseFontSize() / defaultFontSize
	budget := max(3, int(float64(labelWidth)/fontSize))

	for _, root := range a.recentRoots {
		name := []rune(filepath.Base(root))
		label := string(name)
		if len(name) > budget {
			tail := (budget - 1) / 2
			label = string(name[:budget-1-tail]) + "…" + string(name[len(name)-tail:])
		}
		rows = append(rows, recentRootRow{
			Path:   root,
			Name:   label,
			Active: root == a.ws.Root || (root == "sample" && a.ws.Sample),
		})
	}

	return rows
}

// newWindowArgs builds the child process arguments for the current project.
// Sample workspaces reopen as the sample; disk roots reopen by absolute path.
func (a *App) newWindowArgs(exe string) []string {
	if a.ws.Sample {
		return []string{exe, "-root", ""}
	}

	root := a.ws.Root
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}

	return []string{exe, "-root", root}
}

// openNewWindow launches a second Code Review process on the same project.
// A new process keeps each window isolated: one crash or busy scan cannot
// freeze the other, and each keeps its own session and watcher. It costs
// more memory and a fresh scan on startup.
func (a *App) openNewWindow() error {
	exe, err := os.Executable()
	if err != nil {
		a.showToast("error", "New window failed", err.Error())
		a.refresh()

		return nil
	}

	args := a.newWindowArgs(exe)
	proc, err := os.StartProcess(exe, args, &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	if err != nil {
		a.showToast("error", "New window failed", err.Error())
		a.refresh()

		return nil
	}

	_ = proc.Release()
	a.showToast("success", "New window", "Opened "+a.ws.Root+" in a new process.")
	a.refresh()

	return nil
}

// resetLayout closes secondary UI and restores the default explorer layout.
func (a *App) resetLayout() {
	a.tabs = nil
	a.tabs2 = nil
	a.active = 0
	a.active2 = 0
	a.split = false
	a.splitAxis = splitAxisHorizontal
	a.paneCount = 0
	a.splitRowRatio = defaultSplitRatio
	a.groups = nil
	a.ensureGroupSlots(2)
	a.focusGroup = 0
	a.tabScroll = [2]map[string]int{{}, {}}
	a.scrollXGrp = [2]int{}
	a.splitDrag = splitDividerDrag{}
	a.details = false
	a.filter = ""
	a.findOpen = false
	a.paletteOpen = false
	a.branchOpen = false
	a.searchOpen = false
	a.settingsOpen = false
	a.projectOpen = false
	a.recentOpen = false
	a.fileMenu = false
	a.browseOpen = false
	a.browseRoot = ""
	a.browseFilter = ""
	a.browseDrag = false
	a.browseDragScale = 0
	a.fileAlert = ""
	a.scrollY = 0
	a.scrollGroup = [2]int{}
	a.openInitial()
	a.resetScroll()
	a.showToast("success", "Layout reset", "Tabs and panes are back to defaults.")
	a.refresh()
}

// switchProject rescans a new root and reopens the default file.
func (a *App) switchProject(ctx context.Context, root string) error {
	if blockedProjectRoot(root) {
		a.fileAlert = "Drive roots can't be opened as projects. Pick a folder inside it."
		a.refresh()

		return nil
	}
	if a.ensureSSHHost(root) {
		return nil
	}

	var (
		ws  *workspace
		err error
	)

	if trimmed := strings.TrimSpace(root); trimmed == "" || trimmed == "sample" {
		ws, err = loadSampleWorkspace()
	} else if a.scanLimit > 0 && a.scanLimit != MaxWorkspaceFiles {
		ws, err = loadDiskWorkspaceWithLimit(root, a.scanLimit)
	} else {
		ws, err = loadDiskWorkspaceLazy(root)
	}
	if err != nil {
		a.showToast("error", "Project not opened", err.Error())
		a.refresh()

		return nil
	}

	// OpenCode work is scoped to a workspace. Retire pending network replies
	// and clear the previous workspace's session state before publishing ws.
	a.cancelOpenCodeOperation()
	a.cancelAllOpenCodeRuns()
	a.openCode.retryText = ""
	a.openCode.token++
	a.openCode.operation = openCodeOperationNone
	a.openCode.sessions = nil
	a.openCode.selectedSessionID = ""
	a.openCode.messages = nil
	a.openCode.panelStatus = ""

	a.StopWatcher()
	a.stopDirLoader()
	a.lspReset()
	a.closeTerminalSessions()
	a.ws = ws
	a.docs = map[string]*fileDoc{}
	a.dirty = map[string]bool{}
	a.folders = map[string]bool{}
	a.tabs = nil
	a.tabs2 = nil
	a.active = 0
	a.active2 = 0
	a.split = false
	a.splitAxis = splitAxisHorizontal
	a.paneCount = 0
	a.splitRowRatio = defaultSplitRatio
	a.groups = nil
	a.ensureGroupSlots(2)
	a.focusGroup = 0
	a.tabScroll = [2]map[string]int{{}, {}}
	a.scrollXGrp = [2]int{}
	a.splitDrag = splitDividerDrag{}
	a.details = false
	a.filter = ""
	a.fileMenu = false
	a.projectOpen = false
	a.recentOpen = false
	a.projectQuery = ""
	a.fileAlert = ""
	a.revertUndo = nil
	a.revertRedo = nil
	a.recentRoots = rememberRecentProject(a.recentRoots, ws.Root)
	saveRecentProjects(a.recentRoots)

	// The patch worker closes over its root, so a switch must retire it:
	// otherwise commit patches keep running git in the previous project and
	// the pane spins on "Loading" (or reports the wrong repo's error).
	// Commit, history, and branch state belong to the old root too.
	if a.patchLoader != nil {
		a.patchLoader.Close()
		a.patchLoader = nil
	}
	// The blame worker closes over its root too; blame lines belong to the
	// old project, so the toggle resets with the switch.
	if a.blameLoader != nil {
		a.blameLoader.Close()
		a.blameLoader = nil
	}
	a.blameOn = false
	a.blameCache = map[string]blameEntry{}
	a.blamePending = map[string]bool{}
	if !ws.Sample {
		a.patchLoader = NewCommitPatchLoader(ws.Root, maxCommitPatchCache)
		a.blameLoader = NewBlameLoader(ws.Root)
	}
	a.commitDetails = map[string]*changedFile{}
	a.commitKeys = nil
	a.commitErrors = map[string]string{}
	a.commitOpen = ""
	a.commitFile = ""
	a.commitRows = nil
	a.commitPreview = nil
	a.firstChangePending = ""
	a.diffSource = "working"
	a.diffPath = ""
	a.diffRows = nil
	a.branchChanges = changeSet{}
	a.branchPath = ""
	a.commits = commitLog{}
	a.branches = nil
	a.headBranch = ""
	a.historyRef = ""
	a.historyLabel = ""
	a.branchLogs = newBranchLogCache(branchLogLimit)
	a.historyLimit = maxCommits
	a.historyDone = false
	a.historyToken++
	a.historyScroll = historyScroll{Limit: maxCommits}
	a.hoverCommit = ""
	a.branchOpen = false
	a.branchQuery = ""

	if ws.Sample {
		a.changes = sampleChangeSet()
		a.useSampleHistory()
	} else {
		a.changes = changeSet{Note: "Open Source Control to read the working tree."}
	}

	a.statuses = statusMap(a.changes)
	a.syncFileNav()
	a.selectFirstDiff()
	a.openInitial()
	a.resetScroll()
	a.sessionPath, _ = defaultSessionPath(ws.Root)
	a.sessionReady = false
	a.sessionLast = ""
	// Global settings roam across projects: theme, font, zoom, keymap, and
	// excludes stay live while the per-workspace session resets. The fresh
	// workspace refilters with the live excludes.
	a.applyScanExcludesToWorkspace()
	_ = a.page.SetTheme(a.activeThemeCSS())
	a.dirLoads = map[string]int{}
	a.dirLoadNote = ""
	a.paletteBusy = false
	a.paletteNote = ""
	a.startDirLoader()
	a.refresh()

	if err := a.StartWatcher(ctx); err != nil {
		a.setWatchError(err)
		a.refresh()
	}

	// Load the new root's working tree and history right away so the Source
	// Control rail never shows the previous project's commits (or an empty
	// rail) until the watcher happens to fire.
	a.ReloadChanges(ctx, false)
	if a.openCode.panelOpen && a.openCode.connected && !ws.Sample {
		_ = a.loadOpenCodeSessions()
	}

	return nil
}

// refresh publishes one snapshot.
func (a *App) refresh() {
	a.view = a.buildView()
	a.publishPreviewImages()
	a.publishView()
	a.persistSession()
}

// onScroll is the windowing callback. It slices the code or diff rows around
// the viewport and reports whether the frame needs a layout. In split mode
// the page offset carries no pane state — each group scrolls through its own
// offset and rail — so only viewport resizes rebuild; the offsets stay inert.
func (a *App) onScroll(offsetY, viewH int) bool {
	if viewH <= 0 {
		viewH = a.viewportH
	}

	if a.scrollPending {
		switch offsetY {
		case a.scrollTarget:
			a.scrollPending = false
		case a.lastScroll:
			return false
		default:
			a.scrollPending = false
		}
	}

	a.popupScrolled(offsetY)
	a.lastScroll = offsetY

	cols := 0
	if a.wrapNow() {
		cols = a.codeCols()
	}

	if a.split {
		if viewH == a.viewportH && cols == a.viewportCols {
			return false
		}
	} else if offsetY == a.scrollY && viewH == a.viewportH && cols == a.viewportCols {
		return false
	}

	if !a.split {
		if a.sameRowScroll(offsetY, viewH, cols) {
			a.scrollY = offsetY
			a.scrollGroup[0] = offsetY
			return false
		}
		a.scrollY = offsetY
		a.scrollGroup[0] = offsetY
	}
	resized := viewH != a.viewportH || cols != a.viewportCols
	a.viewportH = viewH
	a.viewportCols = cols
	a.repositionInlineCard()

	prev := a.view
	a.view = a.buildView()

	// A pure scroll step in the plain file view or diff view patches the
	// visible rows in place; the page keeps its layout and no redraw is needed.
	// A resize, a split, or a tree that has not rendered the last view all redraw.
	if !resized && !a.split && (a.patchCodeScroll(&prev, &a.view) || a.patchDiffScroll(&prev, &a.view)) {
		return false
	}

	a.publishPreviewImages()
	a.publishView()

	return true
}

// sameRowScroll reports that moving the page offset to offsetY leaves the
// rendered row window unchanged, so the frame needs no rebuild or layout. The
// row window is offset/rowH, so a pixel move inside one row (trackpad, touch,
// scrollbar drag) shows the same rows. A mouse wheel notch is 48px, more than
// two rows, so it never takes this path. The editor thumb may lag by up to one
// row of travel until the next row change.
//
// It declines for merge mode, an open inline card (its position follows the
// pixel offset), and either offset at or beyond the page scroll limit, where
// windowSliceReserve pins the window to the tail.
func (a *App) sameRowScroll(offsetY, viewH, cols int) bool {
	if a.mode != "changes" && a.mode != "explorer" {
		return false
	}

	if a.inlineCard.Show || viewH != a.viewportH || cols != a.viewportCols {
		return false
	}

	if limit := a.pageScrollLimit(); limit > 0 && (offsetY >= limit || a.scrollY >= limit) {
		return false
	}

	row := a.zx(rowH)
	if row <= 0 {
		return false
	}

	return offsetY/row == a.scrollY/row
}

// buildView assembles one frame from the current state.
func (a *App) buildView() View {
	winW, _ := a.page.Size()
	workspace := baseName(a.ws.Root)
	opencodeSettings := a.openCodeSettingsView()
	v := View{
		Mode:                 a.mode,
		Filter:               clipFilterDisplay(clampFieldLen(a.filter)),
		Details:              a.details,
		DevOn:                a.devOn,
		MenuOpen:             a.menuOpen,
		MenuX:                a.menuX,
		MenuY:                a.menuY,
		MenuRows:             append([]menuViewRow(nil), a.menuItems...),
		Modal:                a.paletteOpen || a.branchOpen || a.searchOpen || a.settingsOpen || a.confirmOpen || a.commitDialogOpen || a.fileMenu || a.browseOpen || a.termFocus || a.popupTrapsFocus(),
		SettingsOpen:         a.settingsOpen,
		FileMenu:             a.fileMenu,
		ProjectOpen:          a.projectOpen,
		ProjectQuery:         clampFieldLen(a.projectQuery),
		RecentOpen:           a.recentOpen,
		BrowseOpen:           a.browseOpen,
		IsWSL:                isWSL(),
		IsWindows:            runtime.GOOS == "windows",
		HasWSL:               wsl.Available(),
		Alert:                a.fileAlert,
		ThumbColor:           thumbColorFor(a.theme),
		PanelColor:           panelColorFor(a.theme),
		AutoSave:             validAutoSave(a.autoSave),
		AutoSaveDelay:        clampAutoSaveDelay(firstNonZero(a.autoSaveDelayMs, autoSaveDefaultDelay)),
		MaxFPS:               a.EffectiveMaxFPS(),
		FPSLabel:             FPSLabel(a.EffectiveMaxFPS()),
		SettingsTab:          a.settingsTabName(),
		FontLabel:            a.fontLabel(),
		AppName:              appName,
		AppVersion:           appVersion,
		AppScope:             appScope,
		UseGitignore:         a.scanFilterAllowsGitignore(),
		SearchIgnored:        a.scanFilterAllowsSearchIgnored(),
		SettingsNote:         a.settingsNote,
		OpenCodePanel:        a.openCodePanelView(),
		OpenCodePrompt:       a.openCode.composer.text,
		OpenCodeConnected:    a.openCode.connected,
		OpenCodeStatus:       a.openCode.status,
		OpenCodeAutopilot:    !openCodeSettingsValue(a.settings.OpenCode).ManualApprovals,
		OpenCodePanelOnStart: !openCodeSettingsValue(a.settings.OpenCode).PanelStartHidden,
		Workspace:            workspace,
		WorkspaceLabel:       clipRunes(workspace, 20),
		GitRoot:              a.ws.Root,
		Branch:               a.changes.Branch,
		NoGit:                a.changes.Branch == "no git",
		Changed:              len(a.changes.Files) + len(a.changes.Conflicts),
		DevNote:              a.changes.Note,
		ScanBudget:           a.ws.ScanBudget(),
		WatchNote:            a.watchNote,
		FilterNote:           a.filterNote(),
		DirLoadNote:          a.dirLoadNote,
		HoverPath:            a.hoverPath,
		Dirty:                a.dirtyCount(),
		Toast:                a.toast,
		Notifications:        a.notificationCenterView(),
		LSP:                  a.lspViewData(),
		Wrap:                 a.wrapFirstPane(),
		WrapActive:           a.wrapNow(),
		WrapFile:             a.hasWrapOverride(a.activeWrapPath()),
		ScrollX:              0,
		FindQuery:            clampFieldLen(a.findQuery),
		FindOpen:             a.findOpen,
		FindCase:             a.findCase,
		FindCurrent:          a.findCurrent(),
		FindTotal:            len(a.findHits),
		ReplaceOpen:          a.replaceOpen,
		ReplaceQuery:         clampFieldLen(a.replaceQuery),
		ReplaceRegex:         a.replaceRegex,
		ReplaceWholeWord:     a.replaceWholeWord,
		FindError:            a.findError,
		BranchQuery:          clampFieldLen(a.branchQuery),
		Split:                a.split && a.mode == "explorer",
		FocusGroup:           a.focusGroup,
		FocusedPane:          0,
	}
	if a.fileMenu || a.projectOpen || a.recentOpen {
		v.RecentFlyX = a.recentFlyoutX()
		v.RecentFlyY = a.recentFlyoutY()
		v.RecentRoots = a.recentRootRows()
		v.QuickRoots = a.quickRootRows()
	}
	if a.browseOpen {
		v.BrowseRoot = a.browseRoot
		v.BrowseName = clipBrowsePath(winW, a.browseDisplayName())
		v.BrowseQuery = clampFieldLen(a.browseFilter)
		v.BrowseEntries = a.browseWindowedEntries()
		v.BrowseTotal = len(a.browseFilteredEntries())
	}
	if a.settingsOpen {
		v.Themes = a.themeRows()
		v.ThemeOS = a.themeOS
		v.FPSOptions = fpsRows(a.EffectiveMaxFPS())
		v.KeymapRows = a.keymapRows()
		v.HelpRows = a.helpRows()
		v.ScanText = a.scanDraftText()
		v.SearchText = a.searchDraftText()
		v.ScanBad = invalidGlobLines(v.ScanText)
		v.SearchBad = invalidGlobLines(v.SearchText)
		v.ScanMatch = a.scanExcludeMatchCount()
		v.SearchSkip = a.searchExcludeSkipCount()
		v.OpenCodeModelSelection = openCodeModelSelection(opencodeSettings.ProviderID, opencodeSettings.ModelID)
		v.OpenCodeModels = openCodeModelRows(a.openCode.consoleModels)
	}
	if v.OpenCodeStatus == "" {
		v.OpenCodeStatus = openCodeSetupStatus()
	}

	if v.Split {
		v.FocusedPane = a.activeGroupIndex()
		v.SplitAxis = a.splitAxis.String()
		v.SplitVertical = a.splitAxis == splitAxisVertical && a.groupCount() == 2
		v.SplitGrid = a.splitAxis == splitAxisGrid || a.groupCount() > 2
	}

	if !a.wrapForGroup(0) {
		v.ScrollX = a.scrollXFor(0)
	}

	if a.mode == "explorer" {
		v.Tree, v.TreeTotal, v.TreeCount, v.Filtered = a.treeRows()
		v.TreeStart = a.treeOffset
		v.StickyTree = a.stickyTreeRows()
		v.TreeVisible = a.treeVisibleRows()
		a.fillTreeScroll(&v)
		a.fillSideSections(&v)
	}
	v.ExplorerInputOpen = a.explorerInput.Open
	v.ExplorerInputPrompt = a.explorerInput.Open && a.filter != ""
	v.ExplorerInputTitle = a.explorerInputTitle()
	v.ExplorerInputValue = clampFieldLen(a.explorerInput.Value)
	v.ExplorerInputError = a.explorerInput.Error
	if a.browseOpen {
		a.fillBrowseScroll(&v)
	}
	if a.settingsOpen {
		a.fillSettingsScroll(&v)
	}
	v.Tabs, v.TabsPrev, v.TabsNext = a.windowTabRows(0)
	v.TabsDropAppend = a.tabDropAppend(0)
	v.Recent = a.recentRows()
	v.ActiveTab = a.active
	v.PaletteQuery = clampFieldLen(a.paletteQuery)
	v.SearchQuery = clampFieldLen(a.searchQuery)
	v.SearchReplace = clampFieldLen(a.searchReplace)
	v.Palette = a.paletteView()
	v.Search = a.searchViewState()
	v.FileNav = a.fileNavViewState()
	v.ChangeLabel = a.fileNavSummary()
	v.Confirm = a.confirmViewState()
	v.Popup = a.popupView()
	v.CommitMessage = a.commitDialogMsg
	v.CommitDialog = a.commitDialogViewState()

	v.PaneLeft, v.PaneWidth = a.paneGeometry()
	var splitRects []paneRect
	var splitOriginX, splitOriginY int
	if v.Split {
		if a.splitAxis == splitAxisHorizontal && a.groupCount() == 2 {
			v.SplitDivLeft, v.SplitDivW = a.splitDividerGeometry()
			v.SplitDivTop = a.splitDividerTopPx()
			v.SplitDivH = a.splitDividerHPx()
		} else {
			splitOriginX = a.windowControlLeftPx()
			splitOriginY = a.zx(windowControlTop)
			var divs []paneDivider
			splitRects, divs = a.computePaneLayout(a.editorWidth(), a.splitDividerHPx())
			if len(splitRects) > 0 {
				v.PaneLeft = splitOriginX + splitRects[0].X
				v.PaneTop = splitOriginY + splitRects[0].Y
				v.PaneWidth = splitRects[0].W
				v.PaneHeight = splitRects[0].H
			}
			if len(divs) > 0 {
				d0 := divs[0]
				v.SplitDivLeft = splitOriginX + d0.X
				v.SplitDivTop = splitOriginY + d0.Y
				v.SplitDivW = d0.W
				v.SplitDivH = d0.H
				v.SplitDivVertical = d0.Axis == splitAxisVertical
			}
			for i := 1; i < len(divs); i++ {
				d := divs[i]
				id := "split-divider-" + strconv.Itoa(i+1)
				v.ExtraDividers = append(v.ExtraDividers, splitDividerView{
					ID:       id,
					Left:     splitOriginX + d.X,
					Top:      splitOriginY + d.Y,
					Width:    d.W,
					Height:   d.H,
					Vertical: d.Axis == splitAxisVertical,
					Action:   id,
				})
			}
		}
	}

	if doc := a.groupDoc(0); doc != nil {
		v.Active = doc.Path
		v.ActiveDir = dirName(doc.Path)
		v.ActiveName = baseName(doc.Path)
		v.Lang = doc.Lang
		v.LangLabel = languageInfo(doc.Lang).Label
		v.Badge = languageInfo(doc.Lang).Badge
		v.LineCount = len(doc.Lines)
		v.ByteSize = humanSize(doc.ByteSize)
		v.Encoding = doc.Encoding
		v.EOL = doc.EOL
		v.Indent = doc.Indent
		v.Truncated = doc.Truncated
		v.Status = a.statuses[doc.Path]
		v.StatusClass = "st-" + strings.ToLower(v.Status)
		v.Outline = doc.Outline
		v.CanEdit = doc.CanEdit()
		v.Editing = a.editing && a.editPath() == doc.Path
		v.EditDirty = a.dirty[doc.Path]

		if v.Editing && a.edit != nil {
			v.EditText = a.edit.Text()
		}
	}

	if a.mode == "changes" || a.mode == "merge" {
		a.fillDiff(&v)
		a.fillHistory(&v)

		if a.mode == "merge" {
			a.fillMerge(&v)
		}
	} else {
		a.fillCode(&v)

		if doc := a.groupDoc(0); doc != nil {
			v.Crumbs = a.crumbsWithSymbols(doc, 0)
			winW, _ := a.page.Size()
			if a.split {
				v.ActiveNameShort, v.ActiveDirShort = clipFileCrumbPathSplit(v.PaneWidth, winW, v.ActiveName, v.ActiveDir)
			} else {
				v.ActiveNameShort, v.ActiveDirShort = clipFileCrumbPath(v.PaneWidth, winW, v.ActiveName, v.ActiveDir)
			}

			fitCrumbNames(v.Crumbs, len([]rune(v.ActiveNameShort))+len([]rune(v.ActiveDirShort))+symbolCrumbRunes(v.Crumbs), v.ActiveNameShort)
		}
	}

	if v.Split {
		if len(splitRects) > 1 {
			v.Second = a.buildGroupView(1, splitRects[1], true, splitOriginX, splitOriginY)
			for _, r := range splitRects[2:] {
				v.ExtraPanes = append(v.ExtraPanes, a.buildGroupView(r.Group, r, true, splitOriginX, splitOriginY))
			}
		} else {
			v.Second = a.secondView()
		}
	}

	v.TitleBar = a.windowControl
	if v.TitleBar {
		v.TitleBarMax = a.page.Window().Maximized()
	}

	v.ZoomLabel = a.statusZoomLabel()
	v.EditorZoom = a.zoomPerViewValue("editor")
	v.TerminalZoom = a.zoomPerViewValue("terminal")
	v.EditorZoomLabel = a.zoomPerViewLabel("editor")
	v.TerminalZoomLabel = a.zoomPerViewLabel("terminal")
	if a.settingsOpen && a.settingsTabName() == "lsp" {
		v.LSPOn = lspEnabled(a.settings.LSP)
		v.LSPFormatOnSave = a.settings.Format != nil && a.settings.Format.LSP
		v.LSPRows = a.lspSettingsRows()
	}
	if a.settingsOpen {
		v.LineNumbersOn = !a.lineNumbersOff
		v.WhitespaceOn = a.whitespaceOn
		if path := a.activeWrapPath(); path != "" {
			v.WrapFileAvail = true
			v.WrapFileOn = a.wrapForPath(path)
		}
	}
	v.KeymapCapture = a.keymapCapture
	v.KeymapPending = a.keymapPendingMessage()

	v.CmdTitle = "Search files"
	switch {
	case a.mode == "merge" && a.mergePath != "":
		v.CmdTitle = a.mergePath
	case a.mode == "changes":
		if v.Diff.Selected != "" {
			v.CmdTitle = v.Diff.Selected
		} else {
			v.CmdTitle = "Working tree"
		}
	case v.Active != "":
		v.CmdTitle = v.Active
	}

	winW, _ = a.page.Size()
	v.CmdText = clipCmdbarText(winW, v.CmdTitle)
	v.NavBack = a.canNavBack()
	v.NavForward = a.canNavForward()
	v.NavBackTitle = a.navBackTitle()
	v.NavForwardTitle = a.navForwardTitle()

	v.EditorScroll = a.editorScrollForGroup(0)
	v.Minimap = a.minimapForGroup(0)
	if a.split && a.mode == "explorer" {
		v.Second.EditorScroll = a.editorScrollForGroup(1)
		v.Second.Minimap = a.minimapForGroup(1)
		for i := range v.ExtraPanes {
			g := v.ExtraPanes[i].Group
			v.ExtraPanes[i].EditorScroll = a.editorScrollForGroup(g)
			v.ExtraPanes[i].Minimap = a.minimapForGroup(g)
		}
	}
	v.CommitTip = a.commitTip
	v.InlineCard = a.inlineCard
	v.BottomPanelLeft, v.BottomPanelWidth = a.windowControlLeftPx(), a.editorWidth()
	v.Terminal = a.terminalView()
	v.SpaceHeight = a.contentHeight()
	a.fillDrawer(&v)
	a.fillDebug(&v)

	return v
}

// fillCode fills the first editor group, its visible rows, and the empty state.
func (a *App) fillCode(v *View) {
	doc := a.groupDoc(0)
	v.BlameOn = a.blameOn
	v.LineNumbers = !a.lineNumbersOff
	v.BlameNote, v.BlameShow = a.blameStatus(doc)
	if doc == nil {
		v.Welcome = true
		v.Active = ""

		return
	}

	if doc.Err != "" {
		v.Empty = true
		v.EmptyKind = "error"
		v.EmptyTitle = "Cannot open " + baseName(doc.Path)
		v.EmptyBody = doc.Err

		return
	}

	if doc.Binary {
		v.Empty = true
		v.EmptyKind = "binary"
		v.EmptyTitle = "Binary file"
		v.EmptyBody = "The viewer reads text files only. Pick a source file in the explorer."

		return
	}

	if doc.Image != nil {
		v.BlameNote, v.BlameShow = "", false
		v.Image = a.imageViewFor(doc, 0)

		return
	}

	v.Previewable = doc.Lang == langMarkdown
	v.Preview = a.preview && v.Previewable && a.activeGroup() == 0
	cols := a.codeColsForGroup(0)

	slicePane0 := func(total, reserve int) (int, int, int) {
		if a.split && a.splitAxis != splitAxisHorizontal {
			return a.windowSliceForGroupReserve(0, total, reserve)
		}
		return a.windowSliceReserve(0, total, reserve)
	}

	if v.Preview {
		// The blame column paints code rows only; the rendered preview
		// keeps its own gutter.
		v.BlameNote, v.BlameShow = "", false
		doc.ensurePreview(cols)
		// Pinned headings take headroom above the rows, as in the source view.
		sticky := a.stickyForGroup(0)
		v.Sticky = sticky
		start, end, _ := slicePane0(len(doc.Preview), len(sticky))
		v.TrackTop = len(sticky) * a.zx(rowH)

		if len(doc.Preview) > 0 {
			v.PreviewRows = doc.Preview[start:end]
		}

		return
	}

	// The sticky block takes headroom above the windowed rows: the track
	// shifts down by its height and the slice shrinks by the same rows so
	// the pane stays exactly full.
	sticky := a.stickyForGroup(0)
	v.Sticky = sticky
	reserve := len(sticky)
	v.TrackTop = reserve * a.zx(rowH)

	start, end, _ := slicePane0(len(doc.Lines), reserve)
	if plan := a.rowPlan(doc, 0); plan != nil {
		start, end, _ = slicePane0(len(plan.Rows), reserve)
		// Never start mid-line: a scroll offset landing inside a wrapped
		// source line would fill the viewport with No==0 continuations and
		// blank the gutter. Snap back to the line start and keep the same
		// visible count.
		if len(plan.Rows) > 0 && start > 0 && start < len(plan.Rows) {
			if lineStart := plan.firstRow(plan.lineAt(start)); lineStart < start {
				shift := start - lineStart
				start = lineStart
				end += shift
				if end > len(plan.Rows) {
					end = len(plan.Rows)
				}
			}
		}
		v.Rows = a.copyFindRows(cloneCodeRows(plan.Rows[start:end]))
		v.Rows = a.markBracketRows(v.Rows)
		a.decorateCodeRows(doc, v.Rows, 0)
		a.decorateDiagnostics(doc, v.Rows)
		a.decorateBreakpoints(doc, v.Rows)
		a.decorateEditRows(v.Rows)
		a.decorateGuides(doc, v.Rows, 0)
		a.decorateBlame(doc, v.Rows, 0)
		a.decorateFolds(doc, v.Rows)
		a.decorateWhitespace(doc, v.Rows)
		a.sliceUnwrappedCodeRowsFor(v.Rows, cols, 0)
		v.BlameInlineRows = a.inlineBlameRows(v.Rows, v.TrackTop, doc)

		return
	}

	v.Rows = make([]codeRow, 0, end-start)

	for i := start; i < end; i++ {
		row := codeRow{No: i + 1, Line: i, Segments: docRowSegments(doc, i)}
		if !a.wrapForGroup(0) {
			row.ScrollX = a.scrollXFor(0)
		}
		v.Rows = append(v.Rows, row)
	}

	v.Rows = a.copyFindRows(v.Rows)
	v.Rows = a.markBracketRows(v.Rows)
	a.decorateCodeRows(doc, v.Rows, 0)
	a.decorateDiagnostics(doc, v.Rows)
	a.decorateBreakpoints(doc, v.Rows)
	a.decorateEditRows(v.Rows)
	a.decorateGuides(doc, v.Rows, 0)
	a.decorateBlame(doc, v.Rows, 0)
	a.decorateFolds(doc, v.Rows)
	a.decorateWhitespace(doc, v.Rows)

	a.sliceUnwrappedCodeRowsFor(v.Rows, cols, 0)
	v.BlameInlineRows = a.inlineBlameRows(v.Rows, v.TrackTop, doc)
}

// sliceUnwrappedCodeRowsFor is sliceUnwrappedCodeRows for one editor group,
// so split panes slice against their own horizontal offset.
func (a *App) sliceUnwrappedCodeRowsFor(rows []codeRow, cols, group int) {
	if a.wrapForGroup(group) {
		return
	}

	col, rem := a.hscrollWindowFor(group, a.zf(codeCellW), cols)

	for i := range rows {
		rows[i].Segments = sliceSegments(rows[i].Segments, col, cols)
		rows[i].ScrollX = rem
		if rows[i].BlameInline != "" && col+codeRowRuneCount(rows[i]) < rows[i].BlameInlineEnd {
			rows[i].BlameInline = ""
		}
	}
}

// diffColumns is the text cell count for the unified or split diff.
func (a *App) diffColumns() (int, int) {
	w := a.editorWidth()

	unified := int(float64(w-a.zx(diffUnifiedW)) / a.zf(diffCellW))
	split := int(float64(w/2-a.zx(diffSplitW)) / a.zf(diffCellW))

	if unified < wrapMinCols {
		unified = wrapMinCols
	}

	if split < wrapMinCols {
		split = wrapMinCols
	}

	return unified, split
}

// currentDiffRows returns the rows for the working tree or the selected commit.
func (a *App) currentDiffRows() []diffRow {
	if a.diffSource == "commit" {
		return a.commitRows
	}

	return a.diffRows
}

// diffDisplayRows expands the selected diff to the visual rows the page draws.
func (a *App) diffDisplayRows() []diffRow {
	rows := a.currentDiffRows()
	if len(rows) == 0 {
		return nil
	}

	if !a.wrap {
		return rows
	}

	unified, split := a.diffColumns()
	key := diffWrapKey{
		generation: a.diffRowsGen,
		source:     a.diffSource,
		path:       a.diffViewPath(),
		split:      a.diffSplit,
		unified:    unified,
		splitCols:  split,
	}

	if a.diffWrap.valid && a.diffWrap.key == key {
		return a.diffWrap.rows
	}
	if cached, ok := a.diffWrapCache[key]; ok {
		a.diffWrap = diffWrapCache{key: key, rows: cached, valid: true}
		return cached
	}

	wrapped := wrapDiffRows(rows, unified, split, true)
	a.diffWrap = diffWrapCache{key: key, rows: wrapped, valid: true}
	if a.diffWrapCache == nil || len(a.diffWrapCache) >= 32 {
		a.diffWrapCache = make(map[diffWrapKey][]diffRow)
	}
	a.diffWrapCache[key] = wrapped

	return wrapped
}

// diffViewPath is the file whose rows currentDiffRows returns.
func (a *App) diffViewPath() string {
	switch a.diffSource {
	case "commit":
		return a.commitFile
	case "branch":
		return a.branchPath
	case "agent":
		return a.agentPath
	default:
		return a.diffPath
	}
}

// fillDiff fills the Source Control list and the selected diff rows.
func (a *App) fillDiff(v *View) {
	active := a.changes
	if a.diffSource == "branch" {
		active = a.branchChanges
	}
	if a.diffSource == "agent" {
		active = a.agentChanges
	}

	// Working-tree sections keep staged rows above unstaged rows. Branch and
	// commit diffs keep the single combined list.
	stagedAll := active.Staged
	unstagedAll := active.Unstaged
	sectioned := a.diffSource != "branch" && a.diffSource != "commit" && a.diffSource != "agent"
	if sectioned && len(stagedAll) == 0 && len(unstagedAll) == 0 {
		unstagedAll = active.Files
	}
	if !sectioned {
		stagedAll = nil
		unstagedAll = nil
	}

	conflictAll := []changedFile(nil)
	if sectioned && a.diffSource == "working" {
		conflictAll = active.Conflicts
	}

	files := a.sidebarChangeFiles()
	d := diffView{
		Split:      a.diffSplit,
		Sample:     active.Sample,
		Note:       active.Note,
		EmptyTitle: active.EmptyTitle,
		HasChanges: len(files) > 0,
		Count:      len(files),
	}
	if a.palx.compareFiles[0] != "" {
		d.BranchTitle = "File comparison"
	}

	add, del := active.totals()
	d.TotalAdd, d.TotalDel = add, del
	selected := a.diffPath
	if a.mode == "merge" {
		selected = ""
	}
	if a.diffSource == "branch" {
		selected = a.branchPath
	}
	if a.diffSource == "agent" {
		selected = a.agentPath
	}
	if a.diffSource == "commit" {
		selected = a.commitFile
		d.Note = ""
		d.EmptyTitle = "No files in this commit"
		d.TotalAdd, d.TotalDel = 0, 0
		if commit := a.findCommit(a.commitOpen); commit != nil {
			d.TotalAdd, d.TotalDel = commit.Add, commit.Del
		}
	}

	if sectioned {
		d.ConflictCount = len(conflictAll)
		d.HasConflicts = len(conflictAll) > 0
		d.StagedCount = len(stagedAll)
		d.UnstagedCount = len(unstagedAll)
		d.HasStaged = len(stagedAll) > 0
		d.HasUnstaged = len(unstagedAll) > 0
		d.HasChanges = len(stagedAll)+len(unstagedAll)+len(conflictAll) > 0
		d.Count = len(stagedAll) + len(unstagedAll) + len(conflictAll)
		d.SelectedCount = a.selectedCount()

		// Conflicts stay pinned above the windowed staged and unstaged
		// sections, so a scroll can never hide an unresolved path.
		for _, file := range conflictAll {
			d.Conflicts = append(d.Conflicts, diffFileRow{
				Path:        file.Path,
				Name:        baseName(file.Path),
				Dir:         dirName(file.Path),
				Status:      file.Status,
				StatusClass: "st-" + strings.ToLower(file.Status),
				Lang:        iconFor(file.Path, languageOf(file.Path)).Key,
				Badge:       iconFor(file.Path, languageOf(file.Path)).Badge,
				Selected:    a.mode == "merge" && a.mergePath == file.Path,
				Conflicts:   file.Conflicts,
			})
		}

		total := len(stagedAll) + len(unstagedAll)
		visible := a.changeVisibleRows()
		from, to := a.changesScroll.Rows(total, visible)

		d.Scroll = total > visible
		d.AtTop = from == 0
		d.AtEnd = to >= total

		if d.Scroll {
			track := a.changesTrackHeight()
			d.ScrollTop, d.ScrollHeight, _ = a.changesScroll.Thumb(track, total, visible, a.zx(paneThumbMin))
			d.ScrollTrack = track
			d.RailLeft = a.paneRailLeftPx()
			d.RailTop = a.zx(windowControlTop) + a.zx(changesRailTop)
			d.RailThumbTop = d.RailTop + d.ScrollTop
			d.ThumbCells = max(1, d.ScrollHeight/a.zx(thumbCellH))
		}

		combined := make([]changedFile, 0, total)
		combined = append(combined, stagedAll...)
		combined = append(combined, unstagedAll...)
		if to > len(combined) {
			to = len(combined)
		}
		if from > to {
			from = to
		}

		for i, file := range combined[from:to] {
			row := diffFileRow{
				Path:        file.Path,
				Name:        baseName(file.Path),
				Dir:         dirName(file.Path),
				Status:      file.Status,
				StatusClass: "st-" + strings.ToLower(file.Status),
				Lang:        iconFor(file.Path, languageOf(file.Path)).Key,
				Badge:       iconFor(file.Path, languageOf(file.Path)).Badge,
				Add:         file.Add,
				Del:         file.Del,
				Selected:    file.Path == selected,
				Staged:      from+i < len(stagedAll),
				Multi:       a.selected[file.Path],
				Conflicts:   file.Conflicts,
			}
			d.Files = append(d.Files, row)

			if row.Staged {
				d.Staged = append(d.Staged, row)
			} else {
				d.Unstaged = append(d.Unstaged, row)
			}
		}
	} else {
		total := len(files)
		visible := a.changeVisibleRows()
		from, to := a.changesScroll.Rows(total, visible)

		d.Scroll = total > visible
		d.AtTop = from == 0
		d.AtEnd = to >= total

		if d.Scroll {
			track := a.changesTrackHeight()
			d.ScrollTop, d.ScrollHeight, _ = a.changesScroll.Thumb(track, total, visible, a.zx(paneThumbMin))
			d.ScrollTrack = track
			d.RailLeft = a.paneRailLeftPx()
			d.RailTop = a.zx(windowControlTop) + a.zx(changesRailTop)
			d.RailThumbTop = d.RailTop + d.ScrollTop
			d.ThumbCells = max(1, d.ScrollHeight/a.zx(thumbCellH))
		}

		for _, file := range files[from:to] {
			d.Files = append(d.Files, diffFileRow{
				Path:        file.Path,
				Name:        baseName(file.Path),
				Dir:         dirName(file.Path),
				Status:      file.Status,
				StatusClass: "st-" + strings.ToLower(file.Status),
				Lang:        iconFor(file.Path, languageOf(file.Path)).Key,
				Badge:       iconFor(file.Path, languageOf(file.Path)).Badge,
				Add:         file.Add,
				Del:         file.Del,
				Selected:    file.Path == selected,
				Multi:       a.selected[file.Path],
			})
		}
	}

	if a.diffSource == "commit" {
		a.fillCommitDiff(v, &d)
		v.Diff = d

		return
	}

	d.Source = a.diffSource
	d.HasFiles = len(active.Files) > 0

	if a.mode == "merge" {
		v.Diff = d

		return
	}

	if !d.HasFiles {
		if d.HasConflicts {
			d.EmptyTitle = "Resolve merge conflicts"
			d.Note = "Select a Merge Conflicts row above to open the merge editor."
		}

		v.Diff = d

		return
	}

	file := findFile(active.Files, selected)
	if file == nil {
		file = &active.Files[0]
	}

	a.fillDiffFile(v, &d, file)
	d.Selected = file.Path
	v.Diff = d
}

func (a *App) sidebarChangeFiles() []changedFile {
	if a.diffSource == "agent" {
		return a.agentChanges.Files
	}
	if a.diffSource == "branch" {
		return a.branchChanges.Files
	}
	if a.diffSource == "commit" {
		commit := a.findCommit(a.commitOpen)
		if commit == nil {
			return nil
		}
		files := make([]changedFile, 0, len(commit.Files))
		for _, file := range commit.Files {
			files = append(files, changedFile{
				Path: file.Path, OldPath: file.OldPath, Status: file.Status,
				Add: file.Add, Del: file.Del, Binary: file.Binary,
			})
		}
		return files
	}
	if len(a.changes.Staged) == 0 && len(a.changes.Unstaged) == 0 {
		return a.changes.Files
	}

	return a.workingAllFiles()
}

// fillCommitDiff publishes the selected file from one commit.
func (a *App) fillCommitDiff(v *View, d *diffView) {
	commit := a.findCommit(a.commitOpen)
	d.Source = "commit"
	d.HasFiles = false

	if commit == nil {
		d.Note = "The selected commit is no longer in history."

		return
	}

	d.CommitHash = commit.Hash
	d.CommitShort = commit.Short
	d.CommitSubject = commit.Subject
	d.CommitAuthor = commit.Author
	d.CommitDate = commit.Date

	path := a.commitFile
	if path == "" && len(commit.Files) > 0 {
		path = commit.Files[0].Path
	}

	file := a.commitDetails[commitDetailKey(commit.Hash, path)]
	if file == nil {
		if msg, failed := a.commitErrors[commitDetailKey(commit.Hash, path)]; failed {
			d.Note = "Couldn't load the patch for " + path + ": " + msg + ". Reselect the file or press R to retry."
			d.EmptyTitle = "Commit diff"
			d.Loading = false

			return
		}
		if !a.ws.Sample && path != "" {
			d.Note = "Loading the patch for " + path + "…"
			d.Loading = true
		} else {
			d.Note = "Choose a file in the commit to read its patch."
		}

		d.EmptyTitle = "Commit diff"

		return
	}

	d.HasFiles = true
	d.Selected = file.Path
	a.fillDiffFile(v, d, file)
}

// fillDiffFile fills the diff header, document metadata, and visible rows.
func (a *App) fillDiffFile(v *View, d *diffView, file *changedFile) {
	d.Path = file.Path
	d.Name = baseName(file.Path)
	d.Dir = dirName(file.Path)
	winW, _ := a.page.Size()
	d.NameShort, d.DirShort = clipDiffPath(v.PaneWidth, winW, d.Name, d.Dir)
	d.Lang = languageOf(file.Path)
	d.Badge = languageInfo(languageOf(file.Path)).Badge
	d.Status = file.Status
	d.StatusCls = "st-" + strings.ToLower(file.Status)
	d.Add = file.Add
	d.Del = file.Del
	d.Hunks = len(file.Hunks)
	d.CanEdit = d.Source == "working" && !file.Binary && file.Status != "D" && !file.Oversized
	// Deleted files revert by restoring the file, untracked and added files
	// by deleting it; renames stay on file-level discard so a hunk revert
	// cannot silently undo the rename.
	d.CanRevert = d.Source == "working" && !file.Binary && !file.Oversized && file.Status != "R"

	doc := a.docs[file.Path]
	if doc == nil && a.details {
		doc = a.ws.openDoc(file.Path)
		a.docs[file.Path] = doc
	}

	if doc != nil {
		v.Active = doc.Path
		v.ActiveDir = dirName(doc.Path)
		v.ActiveName = baseName(doc.Path)
		v.Lang = doc.Lang
		v.LangLabel = languageInfo(doc.Lang).Label
		v.Badge = languageInfo(doc.Lang).Badge
		v.LineCount = len(doc.Lines)
		v.ByteSize = humanSize(doc.ByteSize)
		v.Encoding = doc.Encoding
		v.EOL = doc.EOL
		v.Indent = doc.Indent
		v.Truncated = doc.Truncated
		v.Outline = doc.Outline

		if d.Source == "commit" || d.Source == "branch" {
			v.Status = file.Status
		} else {
			v.Status = a.statuses[doc.Path]
		}

		v.StatusClass = "st-" + strings.ToLower(v.Status)
	} else {
		// Avoid synchronously reading and tokenizing the entire file when
		// viewing its diff. Populate header/status metadata from the diff
		// and workspace index instead.
		v.Active = file.Path
		v.ActiveDir = d.Dir
		v.ActiveName = d.Name
		v.Lang = d.Lang
		v.LangLabel = languageInfo(d.Lang).Label
		v.Badge = d.Badge
		v.LineCount = file.TotalLines
		if meta := a.ws.ByPath[file.Path]; meta != nil {
			v.ByteSize = humanSize(meta.Size)
			v.Encoding = meta.Encoding
			v.EOL = meta.EOL
			v.Indent = meta.Indent
		}
		if d.Source == "commit" || d.Source == "branch" {
			v.Status = file.Status
		} else {
			v.Status = a.statuses[file.Path]
		}
		v.StatusClass = "st-" + strings.ToLower(v.Status)
	}

	rows := a.diffDisplayRows()
	if !a.wrap {
		d.ScrollX = a.scrollX
	}

	start, end, track := a.windowSlice(len(rows))
	d.TrackTop = track

	changeRows := a.fileNavChangeRows(file.Path)
	changeIndex := a.fileNavChangeIndex(file.Path, changeRows)
	d.CanPrevChange = changeIndex > 0
	d.CanNextChange = changeIndex+1 < len(changeRows)

	if len(rows) > 0 {
		visible := append([]diffRow(nil), rows[start:end]...)
		current := a.scrollY / a.zx(rowH)
		if a.changeNav.valid && a.changeNav.path == file.Path &&
			a.changeNav.mode == a.mode && a.changeNav.scroll == a.scrollY {
			current = a.changeNav.row
		}
		markCurrentDiffChangeWithStarts(rows, visible, start, current, a.cachedChangeStarts(rows))
		a.sliceUnwrappedDiffRows(visible)
		d.Rows = visible
	}
}

// sliceUnwrappedDiffRows trims unwrapped diff rows to their visible rune
// window, with hunk labels clipped the way clipDiffRows clips them. The laid
// text then fits its cell, so the engine never wraps it into the rows below.
// EditStart keeps full-line columns and click math keeps the full scrollX.
func (a *App) sliceUnwrappedDiffRows(visible []diffRow) {
	if a.wrap {
		for i := range visible {
			visible[i].ScrollX = 0
		}

		return
	}

	unified, split := a.diffColumns()
	col, rem := a.hscrollWindow(a.zf(diffCellW), unified)

	for i := range visible {
		row := &visible[i]
		if row.Kind == rowExpand {
			continue
		}

		if row.Kind == "split" {
			row.Left = sliceSegments(row.Left, col, split)
			row.Right = sliceSegments(row.Right, col, split)
		} else {
			row.Left = sliceSegments(row.Left, col, unified)
			row.Right = sliceSegments(row.Right, col, unified)
		}

		if row.Hunk != "" {
			if runes := []rune(row.Hunk); len(runes) > unified {
				row.Hunk = string(runes[:unified]) + "…"
			}
		}

		row.ScrollX = rem
	}
}

func diffChangedRow(row diffRow) bool {
	return row.Kind == rowAdd || row.Kind == rowDel ||
		row.Kind == "split" && (row.LeftKind == rowDel || row.RightKind == rowAdd)
}

func diffChangeStarts(rows []diffRow) []int {
	var starts []int
	inside := false
	for i, row := range rows {
		changed := diffChangedRow(row)
		if changed && !inside {
			starts = append(starts, i)
		}
		inside = changed
	}
	return starts
}

func markCurrentDiffChange(rows, visible []diffRow, start, current int) {
	markCurrentDiffChangeWithStarts(rows, visible, start, current, diffChangeStarts(rows))
}

// markCurrentDiffChangeWithStarts is markCurrentDiffChange with precomputed
// starts, for the per-frame path that reuses the cached scan.
func markCurrentDiffChangeWithStarts(rows, visible []diffRow, start, current int, starts []int) {
	if len(starts) == 0 {
		return
	}
	selected := starts[0]
	for _, row := range starts {
		if row > current {
			break
		}
		selected = row
	}
	end := selected
	for end < len(rows) && diffChangedRow(rows[end]) {
		end++
	}
	for i := range visible {
		visible[i].Current = start+i >= selected && start+i < end
	}
}

// cachedChangeStarts returns the change-block starts for the current display
// rows, rescanning only when the diff generation, wrap shape, or row count
// changed since the last call.
func (a *App) cachedChangeStarts(rows []diffRow) []int {
	unified, split := 0, 0
	if a.wrap {
		unified, split = a.diffColumns()
	}
	if a.changeStartsOK && a.changeStartsGen == a.diffRowsGen &&
		a.changeStartsWrap == a.wrap && a.changeStartsCols == [2]int{unified, split} &&
		a.changeStartsN == len(rows) {
		return a.changeStarts
	}
	starts := diffChangeStarts(rows)
	a.changeStarts = starts
	a.changeStartsGen = a.diffRowsGen
	a.changeStartsWrap = a.wrap
	a.changeStartsCols = [2]int{unified, split}
	a.changeStartsN = len(rows)
	a.changeStartsOK = true
	return starts
}

// findCommit returns one commit by full hash.
func (a *App) findCommit(hash string) *gitCommit {
	for i := range a.commits.Commits {
		if a.commits.Commits[i].Hash == hash {
			return &a.commits.Commits[i]
		}
	}

	return nil
}

// bodyHeight is the editor body below the tab strip and breadcrumbs.
func (a *App) bodyHeight() int {
	h := a.viewportH - a.zx(editorBodyTop) - a.zx(windowControlBottom)
	if a.termOpen || a.problemsOpen {
		h -= a.termPanelHeight()
	}

	if h < a.zx(rowH) {
		h = a.zx(rowH)
	}

	return h
}

// historyVisible reports whether the commit rail shares the editor.
func (a *App) historyVisible() bool {
	return a.mode == "changes" && !a.commits.Unavailable && a.historyLabel != ""
}

// historyHeight is the clamped top pane height.
func (a *App) historyHeight() int {
	if !a.historyVisible() {
		return 0
	}

	stack := a.drawerStackHeight()
	maxH := stack - a.zx(changesMinH)

	h := 0
	if !a.historyManual {
		rows := min(len(a.commits.Commits), historyAutoRows)
		if rows < 1 {
			rows = 1
		}

		h = a.zx(histHeadH) + a.zx(historyPad) + rows*a.zx(histRowH) + a.zx(historyAutoPad)
	} else {
		h = int(float64(stack) * a.historyRatio)
	}
	if h < a.zx(histMinH) {
		h = a.zx(histMinH)
	}

	if maxH < a.zx(histMinH) {
		return stack / halfDivisor
	}

	if h > maxH {
		h = maxH
	}

	return h
}

// historyPaneTop is the page y of the history rail's top edge.
func (a *App) historyPaneTop() int {
	return a.viewportH - a.zx(windowControlBottom) - a.zx(treeFootH) - a.historyHeight()
}

// historyVisibleRows is how many 42 px commit rows fit in the rail.
func (a *App) historyVisibleRows() int {
	h := a.historyHeight() - a.zx(histHeadH) - a.zx(historyPad)
	rows := h / a.zx(histRowH)
	if rows < 1 {
		rows = 1
	}

	return rows
}

// historyTrackHeight is the rail's pixel height below its header.
func (a *App) historyTrackHeight() int {
	h := a.historyHeight() - a.zx(histHeadH) - a.zx(historyPad)
	if h < 1 {
		h = 1
	}

	return h
}

// pageWidth is the current page width, with the default as a fallback.
func (a *App) pageWidth() int {
	w, _ := a.page.Size()
	if w < 1 {
		w = defaultWidth
	}

	return w
}

// buildCommitTip places the floating commit card beside the history rail.
func (a *App) buildCommitTip(commit *gitCommit, rowTop int) commitFloatView {
	body := strings.Join(strings.Fields(commit.Body), " ")
	meta := commit.Short + " · " + commit.Author + " · " + commit.Date
	pageTop := a.historyPaneTop() + rowTop

	lines := commitTipText(commit.Subject, body, meta, commitTipCols(a.zx(commitTipWidth), a.zf(commitTipCell), a.zx(commitTipPadX)))
	layout := layoutCommitTip(a.pageWidth(), a.viewportH, a.zx(activityW), a.drawerVisiblePx(), pageTop, a.zx(histRowH), len(lines), a.uiZoom())
	if !layout.Show {
		return commitFloatView{}
	}

	lines = commitTipText(commit.Subject, body, meta, commitTipCols(layout.Width, a.zf(commitTipCell), a.zx(commitTipPadX)))
	layout = layoutCommitTip(a.pageWidth(), a.viewportH, a.zx(activityW), a.drawerVisiblePx(), pageTop, a.zx(histRowH), len(lines), a.uiZoom())

	return commitFloatView{
		Show:  layout.Show,
		Left:  layout.Left,
		Top:   layout.Top,
		Width: layout.Width,
		Lines: lines,
	}
}

// diffBodyHeight is the editor body. History lives in the sidebar.
func (a *App) diffBodyHeight() int { return a.bodyHeight() }

// drawerStackHeight is the Source Control space between the side header and
// footer, after the changes header and divider.
func (a *App) drawerStackHeight() int {
	h := a.viewportH - a.zx(windowControlTop) - a.zx(windowControlBottom) - a.zx(treeHeadH) - a.zx(treeFootH) - a.zx(changesHeadH) - a.zx(histSplitH)
	if h < 1 {
		h = 1
	}

	return h
}

// changeVisibleRows is how many 38 px change rows fit above History.
func (a *App) changeVisibleRows() int {
	stack := a.drawerStackHeight()
	body := stack - a.historyHeight()
	rows := (body - a.zx(changeListPad)) / a.zx(changeRowH)
	if rows < 1 {
		rows = 1
	}

	return rows
}

// revealChangeIndex scrolls the changed-file list so one row is visible.
func (a *App) revealChangeIndex(index int) {
	total := len(a.sidebarChangeFiles())
	visible := a.changeVisibleRows()
	start, end := a.changesScroll.Rows(total, visible)

	switch {
	case index < start:
		a.changesScroll.SetOffset(index, total, visible)
	case index >= end:
		a.changesScroll.SetOffset(index-visible+1, total, visible)
	}
}

// revealChangePath reveals one changed file by path.
func (a *App) revealChangePath(path string) {
	for i, file := range a.sidebarChangeFiles() {
		if file.Path == path {
			a.revealChangeIndex(i)

			return
		}
	}
}

// scrollChanges moves the changed-file list by rows.
func (a *App) scrollChanges(rows int) {
	a.changesScroll.ScrollBy(rows, len(a.sidebarChangeFiles()), a.changeVisibleRows())
	a.refresh()
}

// changesTrackHeight is the pixel height of the changed-file rail.
func (a *App) changesTrackHeight() int {
	h := a.drawerStackHeight() - a.historyHeight() - a.zx(changeListPad)
	if h < 1 {
		h = 1
	}

	return h
}

// fillHistory builds the commit rail and its expanded preview.
func (a *App) fillHistory(v *View) {
	a.commitTip = commitFloatView{}
	h := historyView{
		Visible:     a.historyVisible(),
		Sample:      a.commits.Sample,
		Branch:      a.historyLabel,
		HeadBranch:  a.headBranch,
		Browsing:    a.historyRef != "",
		Detached:    strings.HasPrefix(a.headBranch, "HEAD detached"),
		BranchOpen:  a.branchOpen,
		BranchQuery: clampFieldLen(a.branchQuery),
	}
	if !h.Visible {
		v.History = h

		return
	}

	if h.Branch == "" {
		h.Branch = a.commits.Branch
	}

	h.Note = a.commits.Note
	h.Unborn = a.commits.Unborn
	h.Height = a.historyHeight()
	h.Loading = v.Diff.Loading
	h.RailLeft = a.paneRailLeftPx()
	h.RailTop = a.historyPaneTop() + a.zx(histHeadH)

	if a.branchOpen {
		a.fillBranchList(&h)
		v.History = h

		return
	}

	visible := a.historyVisibleRows()
	total := len(a.commits.Commits)
	from, to := a.historyScroll.Rows(total, visible)

	h.Scroll = total > visible
	h.AtTop = from == 0
	h.AtEnd = to >= total
	h.LoadingMore = a.historyScroll.Loading

	if h.Scroll {
		track := a.historyTrackHeight()
		h.ScrollTop, h.ScrollHeight, _ = a.historyScroll.Thumb(track, total, visible, a.zx(paneThumbMin))
		h.ScrollTrack = track
		h.RailThumbTop = h.RailTop + h.ScrollTop
		h.ThumbCells = max(1, h.ScrollHeight/a.zx(thumbCellH))
	}

	graph := buildCommitGraph(a.commits.Commits)
	tipTop := a.zx(histHeadH) + a.zx(historyPad)
	tipRowTop := 0

	for i := from; i < to; i++ {
		commit := a.commits.Commits[i]
		rowTop := tipTop
		row := commitRow{
			Hash:       commit.Hash,
			Short:      commit.Short,
			Subject:    commit.Subject,
			Lines:      historySubjectLines(commit.Subject),
			Author:     commit.Author,
			Date:       commit.Date,
			Body:       commit.Body,
			Add:        commit.Add,
			Del:        commit.Del,
			More:       commit.More,
			Head:       commit.Hash == a.commits.Head,
			Expanded:   commit.Hash == a.commitOpen,
			Selected:   commit.Hash == a.commitOpen && a.diffSource == "commit",
			Graph:      graph.Rows[commit.Hash],
			GraphEdges: graph.Edges[commit.Hash],
			Lanes:      graph.Lanes,
		}
		for _, cell := range row.Graph {
			if cell.Kind == graphNode {
				row.GraphX = graphX(cell.Lane)
				row.GraphColor = graphColor(cell.Lane)
				break
			}
		}

		h.Commits = append(h.Commits, row)
		tipTop += a.zx(histRowH)

		if a.hoverCommit == commit.Short {
			tipRowTop = rowTop
			tip := rowTop + a.zx(histRowH) + a.zx(historyTipGap)
			if tip+a.zx(historyTipFlipH) > h.Height {
				tip = rowTop - a.zx(historyTipFlipH)
			}

			if tip < a.zx(histHeadH) {
				tip = a.zx(histHeadH)
			}

			h.Tip.Top = tip
		}
	}

	if a.hoverCommit != "" {
		for _, commit := range a.commits.Commits {
			if commit.Short != a.hoverCommit {
				continue
			}

			body := strings.Join(strings.Fields(commit.Body), " ")
			if runes := []rune(body); len(runes) > historyTipBody {
				body = string(runes[:historyTipBody]) + "…"
			}

			h.Tip = commitTipView{
				Show:    true,
				Subject: commit.Subject,
				Body:    body,
				Meta:    commit.Short + " · " + commit.Author + " · " + commit.Date,
			}
			a.commitTip = a.buildCommitTip(&commit, tipRowTop)
		}
	}

	v.History = h
}

// fillBranchList builds the filtered branch picker rows.
func (a *App) fillBranchList(h *historyView) {
	limit := (h.Height - a.zx(branchPickerPad)) / a.zx(branchPickerRowH)
	if limit < branchPickerMinRows {
		limit = branchPickerMinRows
	}

	rows, more := filterBranches(a.branches, a.branchQuery, limit)
	h.Branches = rows
	h.BranchMore = more
}

// windowSlice returns the row range the fixed body shows and the track offset.
func (a *App) windowSlice(total int) (int, int, int) {
	return a.windowSliceForGroup(0, total)
}

// contentHeight is the page height for the current mode. The fixed window controls
// covers the rest, so a short file leaves the page at one viewport. In split
// mode the spacer follows the taller pane (group 0 wins ties): the right pane
// is virtual with its own rail, and a dual spacer is out of scope.
func (a *App) contentHeight() int {
	rows := 0

	switch a.mode {
	case "merge":
		rows = len(a.mergeRows)
	case "changes":
		rows = len(a.diffDisplayRows())
	default:
		rows = a.paneRowCount(0, a.groupDoc(0))

		if a.split {
			for g := 1; g < a.groupCount(); g++ {
				rows = max(rows, a.paneRowCount(g, a.groupDocAt(g)))
			}
		}
	}

	h := a.zx(editorBodyTop) + rows*a.zx(rowH) + a.zx(windowControlBottom)
	if a.termOpen || a.problemsOpen {
		h += a.termPanelHeight()
	}

	if h < a.viewportH {
		h = a.viewportH
	}

	return h
}

// clampScroll keeps the target inside the page.
func (a *App) clampScroll(y int) int {
	maxY := a.contentHeight() - a.viewportH
	if maxY < 0 {
		maxY = 0
	}

	if y < 0 {
		return 0
	}

	if y > maxY {
		return maxY
	}

	return y
}

// editorWidth is the live editor column after the details drawer. The window
// already sizes the page to the strip beside the devtools dock.
func (a *App) editorWidth() int {
	w := defaultWidth
	if a.page != nil {
		w, _ = a.page.Size()
	}

	if a.details {
		w -= a.zx(detailsWidth)
	}

	w -= a.agentDockWidth()

	if w < a.windowControlLeftPx()+a.zx(paneMinWidth) {
		w = a.windowControlLeftPx() + a.zx(paneMinWidth)
	}

	return w - a.windowControlLeftPx()
}

// codeCols is the number of monospace cells that fit in the focused pane.
func (a *App) codeCols() int {
	return a.codeColsForGroup(a.activeGroup())
}

// topSourceLine is the source line at the top of the code view.
func (a *App) topSourceLine() int {
	if doc := a.activeDoc(); doc != nil {
		return a.lineOfRow(doc, a.activeGroup(), a.scrollY/a.zx(rowH))
	}

	return a.scrollY / a.zx(rowH)
}

// toggleWrap flips soft wrap and keeps the top source line in view.
func (a *App) toggleWrap() {
	if a.mode == "changes" {
		a.wrap = !a.wrap
		if a.wrap {
			a.scrollX = 0
			a.scrollXGrp = [2]int{}
			for i := range a.groups {
				a.groups[i].ScrollX = 0
			}
		}
		a.resetScroll()
		a.refresh()

		return
	}

	// Z flips what the active file is using: its own override when it has
	// one, the global setting otherwise (wrap_file.go).
	if path := a.activeWrapPath(); path != "" && a.hasWrapOverride(path) {
		a.changeWrap(func() { a.wrapByFile[path] = !a.wrapByFile[path] })

		return
	}

	a.changeWrap(func() { a.wrap = !a.wrap })
}

// setScrollY updates the group-0 scroll offset and page scroll position
// without publishing a full view refresh. Callers that update other state
// (such as jumpToFirstChange) use it to avoid double refreshes.
func (a *App) setScrollY(y int) {
	target := a.clampScroll(y)
	a.scrollY = target
	a.setGroupScrollY(0, target)
	a.scrollTarget = target
	a.scrollPending = true
	a.page.ScrollTo(0, target)
	a.repositionInlineCard()
}

// scrollTo moves the page and rebuilds the visible slice, keeping an open
// inline card on its line. It is the group-0 / single-pane path: split panes
// scroll through scrollGroupTo, which mirrors group 0 here.
func (a *App) scrollTo(y int) {
	a.setScrollY(y)
	a.refresh()
}

// resetScroll returns to the top when a new file or mode opens. It zeroes
// both groups and both horizontal offsets. Split-path tab switches must use
// resetGroupScroll plus per-tab save/restore instead, so the other pane and
// the tab's own position survive.
func (a *App) resetScroll() {
	a.resetFind()
	a.changeNav = changeNavigation{}
	needScrollReset := a.scrollY != 0 || a.lastScroll != 0
	a.scrollY = 0
	a.scrollGroup[0] = 0
	a.scrollGroup[1] = 0
	a.splitWheelAccum = [2]float64{}
	a.scrollTarget = 0
	a.scrollPending = needScrollReset
	a.scrollX = 0
	a.scrollXGrp = [2]int{}
	for group := 0; group < 2; group++ {
		if a.tabScroll[group] == nil {
			a.tabScroll[group] = map[string]int{}
		}
	}
	for i := range a.groups {
		a.groups[i].ScrollY = 0
		a.groups[i].ScrollX = 0
		a.groups[i].WheelAccum = 0
		a.groups[i].ensureMaps()
	}
	if needScrollReset {
		a.page.ScrollTo(0, 0)
	}
	a.repositionInlineCard()
}

// resetFind clears the find bar without touching focus.
func (a *App) resetFind() {
	a.findOpen = false
	a.replaceOpen = false
	a.findQuery = ""
	a.replaceQuery = ""
	a.findError = ""
	a.findHits = nil
	a.findIndex = 0
	a.findReturn = ""
}

// treeCapacity is the raw number of 26 px rows that fit in the sidebar.
func (a *App) treeCapacity() int {
	h := a.viewportH - a.zx(windowControlTop) - a.zx(windowControlBottom) - a.zx(treeHeadH) - a.zx(treeFilterH) - a.zx(treeFootH) - a.zx(treeInnerPad) - a.sideSectionsH()
	rows := h / a.zx(treeRowH)
	if rows < 1 {
		rows = 1
	}

	return rows
}

// treeVisibleRows is the scrollable row count after reserving the sticky
// headers. The pinned block shows N ancestors, so the window below it shows
// capacity minus N rows and the pane stays exactly full.
func (a *App) treeVisibleRows() int {
	capacity := a.treeCapacity()
	reserved := len(a.stickyTreeRows())
	visible := capacity - reserved
	if visible < 1 {
		visible = 1
	}

	return visible
}

// stickyTreeRows returns the open ancestor chain above treeOffset. The first
// visible row's parents stay pinned while its children slide under them.
// A filter lists matches flat, so there is no sticky chain then.
func (a *App) stickyTreeRows() []treeRow {
	if a.filter != "" {
		return nil
	}

	if a.ws == nil || a.treeOffset <= 0 {
		return nil
	}

	var (
		stack         []*fileNode
		stackDepths   []int
		stackIgnored  []bool
		index         int
		captured      []treeRow
		capturedFound bool
	)

	var walk func(nodes []*fileNode, depth int, parentIgnored bool) bool
	walk = func(nodes []*fileNode, depth int, parentIgnored bool) bool {
		for _, node := range nodes {
			if index == a.treeOffset {
				captured = make([]treeRow, 0, len(stack))
				for i, ancestor := range stack {
					depth := stackDepths[i]
					ancestorParentIgnored := stackIgnored[i]
					row := treeRow{
						Path:        ancestor.Path,
						Name:        ancestor.Name,
						Dir:         true,
						Open:        true,
						Ignored:     ancestor.Ignored,
						IgnoredNote: ancestor.Ignored && !ancestorParentIgnored,
						Indent:      a.zx(treePad) + depth*a.zx(treeIndent),
					}
					row.Short = clipTreeName(a.drawerWidth(), row.Indent, true, row.IgnoredNote, row.Name)
					row.Selected = a.explSel[ancestor.Path]
					captured = append(captured, row)
				}
				capturedFound = true

				return true
			}

			index++

			if node.Dir && a.folders[node.Path] {
				stack = append(stack, node)
				stackDepths = append(stackDepths, depth)
				stackIgnored = append(stackIgnored, parentIgnored)

				if walk(node.Children, depth+1, parentIgnored || node.Ignored) {
					return true
				}

				stack = stack[:len(stack)-1]
				stackDepths = stackDepths[:len(stackDepths)-1]
				stackIgnored = stackIgnored[:len(stackIgnored)-1]
			}
		}

		return false
	}

	walk(a.ws.Tree, 0, false)

	if !capturedFound {
		return nil
	}

	return captured
}

// treeRows returns the visible explorer rows, the total row count, the file
// count, and whether the filter is active. It never touches disk: open
// unloaded folders are enqueued to the background loader and render as
// spinner rows until receiveDirLoads installs them.
func (a *App) treeRows() ([]treeRow, int, int, bool) {
	a.scheduleOpenFoldersLoaded()

	count := len(a.ws.Files)
	if a.filter != "" {
		return a.filteredRows()
	}

	total := countTreeOpenWithState(a.ws.Tree, a.folders) + a.explorerEditRows()
	for range 3 {
		visible := a.treeVisibleRows()
		before := a.treeOffset
		a.clampTreeOffset(total, visible)

		if a.treeOffset == before {
			break
		}
	}

	visible := a.treeVisibleRows()
	a.clampTreeOffset(total, visible)

	rows := make([]treeRow, 0, min(total, visible))
	index := 0
	if a.explorerNewRowIn("") {
		a.emitEditNewRow(&rows, &index, a.treeOffset, a.treeOffset+visible, 0)
	}

	a.walkTree(a.ws.Tree, 0, false, &rows, &index, a.treeOffset, a.treeOffset+visible)

	return rows, total, count, false
}

// filterNote scopes the sidebar filter when lazy: ws.Files is seen-so-far,
// not the full repo.
func (a *App) filterNote() string {
	if a.filter == "" || a.ws == nil || !a.ws.Lazy {
		return ""
	}
	return "Filtering seen files only; expand folders or use Quick Open for full-repo."
}

// walkTree appends the visible nodes in the current offset window.
// parentIgnored tracks whether an ancestor already carries the ignored
// label, so only the topmost ignored row gets the pill. It never touches
// disk: unloaded open folders emit a synthetic spinner child, LoadErr emits
// a retry row, and dirChildCap overflow emits a "more…" row. All three are
// non-focusable placeholders excluded from TreeCount.
func (a *App) walkTree(nodes []*fileNode, depth int, parentIgnored bool, rows *[]treeRow, index *int, start, end int) {
	for _, node := range nodes {
		if *index >= end {
			return
		}

		pos := *index
		*index++

		if pos >= start {
			row := treeRow{
				Path:        node.Path,
				Name:        node.Name,
				Dir:         node.Dir,
				Ignored:     node.Ignored,
				IgnoredNote: node.Ignored && !parentIgnored,
				Indent:      a.zx(treePad) + depth*a.zx(treeIndent),
			}
			row.Short = clipTreeName(a.drawerWidth(), row.Indent, row.Dir, row.IgnoredNote, row.Name)
			row.Selected = a.explSel[node.Path]
			row.Editing = a.explorerRenameRow(node.Path)
			row.DropTarget = a.explDrag != nil && a.explDrag.Moved && a.explDrag.Valid && node.Dir && a.explDrag.Target == node.Path

			if node.Dir {
				row.Open = a.folders[node.Path]
			} else if node.Meta != nil {
				icon := iconFor(node.Path, node.Meta.Lang)
				row.Lang = icon.Key
				row.Badge = icon.Badge
				row.Status = a.statuses[node.Path]
				row.StatusClass = "st-" + strings.ToLower(row.Status)
				row.Dirty = a.isDirty(node.Path)
			}

			*rows = append(*rows, row)
		}

		if node.Dir && a.folders[node.Path] {
			// Enqueue-only: never loadNode here. Unloaded/error/capped
			// states render as synthetic rows below.
			if !node.Loaded && !node.Loading && node.LoadErr == "" {
				a.requestDirLoad(node.Path)
				node.Loading = true
			}
			if node.Loading && !node.Loaded {
				a.emitTreePlaceholder(rows, index, start, end, node.Path+"/…", "Loading…", depth+1, true, "", false, 0)
			} else if node.LoadErr != "" {
				a.emitTreePlaceholder(rows, index, start, end, node.Path+"/…retry", "Retry: "+node.LoadErr, depth+1, false, node.LoadErr, false, 0)
			}
			if a.explorerNewRowIn(node.Path) {
				a.emitEditNewRow(rows, index, start, end, depth+1)
			}
			a.walkTree(node.Children, depth+1, parentIgnored || node.Ignored, rows, index, start, end)
			if node.More > 0 {
				a.emitTreePlaceholder(rows, index, start, end, node.Path+"/…more", "...", depth+1, false, "", true, node.More)
			}
		}
	}
}

// emitTreePlaceholder appends one synthetic spinner/retry/more row inside the
// offset window. Placeholders never join Files/ByPath and never count toward
// TreeCount.
func (a *App) emitTreePlaceholder(rows *[]treeRow, index *int, start, end int, path, name string, depth int, loading bool, loadErr string, more bool, moreCount int) {
	if *index >= end {
		return
	}
	pos := *index
	*index++
	if pos < start {
		return
	}
	display := name
	if more {
		display = "..."
	}
	row := treeRow{
		Path:      path,
		Name:      display,
		Dir:       false,
		Indent:    a.zx(treePad) + depth*a.zx(treeIndent),
		Loading:   loading,
		LoadErr:   loadErr,
		More:      more,
		MoreCount: moreCount,
	}
	if more {
		row.Name = "..."
		row.Short = "..."
	} else {
		row.Short = clipTreeName(a.drawerWidth(), row.Indent, false, false, display)
	}
	*rows = append(*rows, row)
}

// filteredRows returns the visible slice of matching paths.
func (a *App) filteredRows() ([]treeRow, int, int, bool) {
	query := strings.ToLower(a.filter)
	visible := a.treeVisibleRows()
	all := make([]treeRow, 0, min(len(a.ws.Files), visible))

	for _, file := range a.ws.Files {
		if !strings.Contains(strings.ToLower(file.Path), query) {
			continue
		}

		all = append(all, treeRow{
			Path:        file.Path,
			Name:        file.Name,
			Indent:      a.zx(treePad),
			Ignored:     file.Ignored,
			IgnoredNote: file.Ignored,
			Lang:        iconFor(file.Path, file.Lang).Key,
			Badge:       iconFor(file.Path, file.Lang).Badge,
			Status:      a.statuses[file.Path],
			StatusClass: "st-" + strings.ToLower(a.statuses[file.Path]),
			Dirty:       a.isDirty(file.Path),
		})
	}

	a.clampTreeOffset(len(all), visible)
	from := min(a.treeOffset, len(all))
	to := min(from+visible, len(all))

	for i := from; i < to; i++ {
		all[i].Short = clipTreeName(a.drawerWidth(), all[i].Indent, false, all[i].IgnoredNote, all[i].Name)
		all[i].Selected = a.explSel[all[i].Path]
	}

	return all[from:to], len(all), len(a.ws.Files), true
}

// clampTreeOffset keeps the first visible row inside the list.
func (a *App) clampTreeOffset(total, visible int) {
	maxOffset := total - visible
	if maxOffset < 0 {
		maxOffset = 0
	}

	if a.treeOffset > maxOffset {
		a.treeOffset = maxOffset
	}

	if a.treeOffset < 0 {
		a.treeOffset = 0
	}
}

// fillTreeScroll publishes the scrollbar thumb geometry.
func (a *App) fillTreeScroll(v *View) {
	if v.TreeTotal <= v.TreeVisible || v.TreeVisible < 1 {
		v.TreeScroll = false

		return
	}

	track := v.TreeVisible * a.zx(treeRowH)
	thumb := track * v.TreeVisible / v.TreeTotal
	if thumb < a.zx(treeThumbMin) {
		thumb = 18
	}

	if thumb > track {
		thumb = track
	}

	maxOffset := v.TreeTotal - v.TreeVisible
	room := track - thumb
	top := 0
	if maxOffset > 0 && room > 0 {
		top = v.TreeStart * room / maxOffset
	}

	v.TreeScroll = true
	v.TreeThumbH = thumb
	v.TreeThumbTop = top
	v.TreeTrackH = track
}

// countTreeOpen counts every visible node with the current fold state.
func countTreeOpen(nodes []*fileNode, open map[string]bool) int {
	total := 0

	for _, node := range nodes {
		total++

		if node.Dir && open[node.Path] {
			total += countTreeOpen(node.Children, open)
		}
	}

	return total
}

// countTreeOpenWithState counts visible nodes plus synthetic spinner/retry/
// more rows, mirroring walkTree. TreeCount (len(Files)) still excludes them;
// only the scroll total includes them so the window stays full.
func countTreeOpenWithState(nodes []*fileNode, open map[string]bool) int {
	total := 0
	for _, node := range nodes {
		total++
		if node.Dir && open[node.Path] {
			if node.Loading && !node.Loaded {
				total++
			} else if node.LoadErr != "" {
				total++
			}
			total += countTreeOpenWithState(node.Children, open)
			if node.More > 0 {
				total++
			}
		}
	}
	return total
}

// tabRowsFor returns one group's open tabs in strip order. Index tracks
// the full-list position for actions on a windowed strip.
func (a *App) tabRowsFor(group int) []tabRow {
	tabs := a.groupTabs(group)
	active := a.groupActive(group)
	rows := make([]tabRow, 0, len(tabs))

	for i, path := range tabs {
		doc := a.docs[path]
		lang := languageOf(path)
		if doc != nil {
			lang = doc.Lang
		}

		status := a.statuses[path]

		rows = append(rows, tabRow{
			Index:       i,
			Path:        path,
			Name:        baseName(path),
			Lang:        iconFor(path, lang).Key,
			Badge:       iconFor(path, lang).Badge,
			Status:      status,
			StatusClass: "st-" + strings.ToLower(status),
			Active:      i == active && a.mode == "explorer",
			Dirty:       a.isDirty(path),
			Preview:     a.isPreviewTab(group, path),
			Pinned:      a.isPinned(group, path),
		})
	}

	return a.decorateTabDragRows(group, rows)
}

// recentRows lists the welcome shortcuts that exist in this workspace.
func (a *App) recentRows() []recentRow {
	rows := make([]recentRow, 0, maxRecent)

	for _, path := range a.recent {
		if a.ws.ByPath[path] == nil {
			continue
		}

		lang := languageOf(path)
		rows = append(rows, recentRow{
			Path:  path,
			Name:  baseName(path),
			Dir:   dirName(path),
			Lang:  iconFor(path, lang).Key,
			Badge: iconFor(path, lang).Badge,
		})

		if len(rows) >= maxRecent {
			break
		}
	}

	return rows
}

// addRecent moves path to the front of the recent list.
func (a *App) addRecent(path string) {
	next := []string{path}

	for _, old := range a.recent {
		if old == path || a.ws.ByPath[old] == nil || len(next) >= maxRecent {
			continue
		}

		next = append(next, old)
	}

	a.recent = next
}

// previousFile returns the most recently used file other than the active
// one that still exists in the workspace.
func (a *App) previousFile() (string, bool) {
	current := ""
	if tabs, active := a.groupTabs(a.activeGroup()), a.groupActive(a.activeGroup()); active >= 0 && active < len(tabs) {
		current = tabs[active]
	}

	for _, path := range a.recent {
		if path != current && a.ws.ByPath[path] != nil {
			return path, true
		}
	}

	return "", false
}

// switchToPreviousFile opens the recent-file switcher.
func (a *App) switchToPreviousFile(ctx context.Context) error {
	return a.openRecentPalette(ctx)
}

// activeDoc returns the document behind the focused group's active tab.
func (a *App) activeDoc() *fileDoc {
	return a.groupDoc(a.activeGroup())
}

// openFile opens or focuses one file in the group that has focus.
func (a *App) openFile(path string) { a.openFileIn(a.activeGroup(), path) }

// openFileIn opens or focuses one file in a specific editor group.
func (a *App) openFileIn(group int, path string) { a.openFileAt(group, path, true) }

// openFileAt is the shared file opener. Recorded opens push the file onto the
// back/forward history; history jumps reuse the same layout without recording.
func (a *App) openFileAt(group int, path string, record bool) {
	if a.ws == nil {
		a.showToast("error", "Not in workspace", path+" is not part of this workspace.")
		a.refresh()

		return
	}

	if a.mergeOpen && a.mergeDirty {
		grp, pth, rec := group, path, record
		if a.requestMergeLeave(func(ctx context.Context) error {
			a.openFileAt(grp, pth, rec)

			return nil
		}) {
			return
		}
	}

	if a.ws.ByPath[path] == nil {
		a.ws.ensureFileLoaded(path)
	}

	if a.ws.ByPath[path] == nil {
		if _, err := a.ws.ensureFile(path); err != nil {
			a.showToast("error", "Not in workspace", path+" is not part of this workspace.")
			a.refresh()

			return
		}
	}

	if a.mode == "merge" {
		a.leaveMergeMode()
	}

	a.finishEdit()
	a.firstChangePending = ""

	if _, ok := a.docs[path]; !ok {
		a.docs[path] = a.ws.openDoc(path)
	}

	group = a.normalizeGroup(group)
	var (
		tabs   *[]string
		active *int
	)
	switch {
	case group == 1:
		tabs = &a.tabs2
		active = &a.active2
	case group >= 2:
		gs := a.groupSlot(group)
		tabs = &gs.Tabs
		active = &gs.Active
	default:
		tabs = &a.tabs
		active = &a.active
	}

	oldPath := ""
	if *active >= 0 && *active < len(*tabs) {
		oldPath = (*tabs)[*active]
	}

	found := -1

	for i, open := range *tabs {
		if open == path {
			found = i

			break
		}
	}

	if found < 0 {
		// Tabs are unlimited: every new path appends. The strip windows
		// full-width tabs with scroll arrows, so overflow scrolls instead
		// of evicting.
		*tabs = append(*tabs, path)
		found = len(*tabs) - 1
	}

	// Explicit opens pin their tab; a preview hit becomes pinned.
	if group < 2 {
		a.ensurePinnedMaps()
		a.pinned[group][path] = true
		if a.previewTab[group] == path {
			a.previewTab[group] = ""
		}
	} else {
		gs := a.groupSlot(group)
		gs.ensureMaps()
		gs.Pinned[path] = true
		if gs.PreviewTab == path {
			gs.PreviewTab = ""
		}
		gs.Path = path
	}

	*active = found
	if group < 2 {
		a.syncLegacyGroup(group)
	}
	a.focusGroup = group
	a.mode = "explorer"
	if group < 2 {
		a.ensureTabVisible(group)
	}
	// Preview stays on across files; fillCode gates it to Markdown.
	a.inlineCard = inlineCard{}
	a.paletteOpen = false
	a.paletteQuery = ""
	a.paletteIndex = 0
	if a.fileNav != nil {
		a.fileNav.Select(path)
	}
	a.addRecent(path)
	if record {
		a.pushNavHistory(path)
	}
	if a.split {
		// Per-tab memory: the previously active tab keeps its offset and
		// the opened file restores its own (or 0). The other pane is
		// untouched.
		a.saveRestoreGroupScroll(group, oldPath, path)
	} else {
		a.resetScroll()
	}
	a.refresh()
	a.jumpToFirstChange(path)
}

// selectTab focuses one tab in the first group.
func (a *App) selectTab(index int) { a.selectTabIn(0, index) }

// selectTabIn focuses one tab in a specific group.
func (a *App) selectTabIn(group, index int) { a.selectTabAt(group, index, true) }

// selectTabAt is the shared tab focuser. History jumps reuse the same layout
// without recording a new entry.
func (a *App) selectTabAt(group, index int, record bool) {
	group = a.normalizeGroup(group)

	tabs := a.groupTabsSlice(group)
	if index < 0 || index >= len(tabs) {
		return
	}

	oldPath := ""
	if active := a.groupActiveIndex(group); active >= 0 && active < len(tabs) {
		oldPath = tabs[active]
	}

	a.finishEdit()

	switch {
	case group == 1:
		a.active2 = index
		a.syncLegacyGroup(1)
	case group >= 2:
		gs := a.groupSlot(group)
		gs.Select(index)
	default:
		a.active = index
		a.syncLegacyGroup(0)
	}

	a.focusGroup = group
	a.mode = "explorer"
	if record {
		a.pushNavHistory(tabs[index])
	}
	// Preview stays on across tabs; fillCode gates it to Markdown.
	if a.split {
		a.saveRestoreGroupScroll(group, oldPath, tabs[index])
	} else {
		a.resetScroll()
	}
	if group < 2 {
		a.ensureTabVisible(group)
	}
	a.refresh()
}

// closeTab closes one tab in the first group.
func (a *App) closeTab(index int) { a.closeTabIn(0, index) }

// closeTabIn closes one tab in a specific group.
func (a *App) closeTabIn(group, index int) {
	group = a.normalizeGroup(group)

	tabs := a.groupTabsSlice(group)
	if index < 0 || index >= len(tabs) {
		return
	}

	closedPath := tabs[index]
	closedWasActive := index == a.groupActiveIndex(group)

	a.finishEdit()
	// Push the closed stack on every close (with a dirty snapshot when
	// needed) and drop the tab's preview/pin state.
	if group < 2 {
		a.pushClosed(group, index, closedPath)
		a.clearTabState(group, closedPath)
	} else {
		gs := a.groupSlot(group)
		gs.ensureMaps()
		delete(gs.Pinned, closedPath)
		if gs.PreviewTab == closedPath {
			gs.PreviewTab = ""
		}
		gs.Close(index)
	}

	if group < 2 {
		next := append([]string(nil), tabs[:index]...)
		next = append(next, tabs[index+1:]...)

		if group == 1 {
			a.tabs2 = next
			if index < a.active2 {
				a.active2--
			}

			if a.active2 >= len(a.tabs2) {
				a.active2 = len(a.tabs2) - 1
			}

			if a.active2 < 0 {
				a.active2 = 0
			}
			a.syncLegacyGroup(1)
		} else {
			a.tabs = next

			if index < a.active {
				a.active--
			}

			if a.active >= len(a.tabs) {
				a.active = len(a.tabs) - 1
			}

			if a.active < 0 {
				a.active = 0
			}
			a.syncLegacyGroup(0)
		}
	}

	if a.split {
		switch {
		case group >= 2:
			a.restoreActiveGroupScroll(group, closedPath, closedWasActive)
		case group == 1 && len(a.tabs2) == 0 && a.groupCount() == 2:
			// Auto-close on an emptied right pane: the left pane keeps
			// its tabs, focus, and offsets exactly as they are.
			a.split = false
			a.paneCount = 0
			a.focusGroup = 0
			a.resetGroupScroll(1)
		case group == 0 && len(a.tabs) == 0 && a.groupCount() == 2:
			if len(a.tabs2) > 0 {
				// Last tab of the left while split: collapse onto the
				// renumbered right instead of showing an empty left.
				a.adoptRightGroup()
			} else {
				a.split = false
				a.paneCount = 0
				a.focusGroup = 0
				a.resetScroll()
			}
		default:
			a.restoreActiveGroupScroll(group, closedPath, closedWasActive)
		}
	} else {
		// Preview stays on across tabs; fillCode gates it to Markdown.
		a.resetScroll()
	}

	// The dirty entry for a path with no remaining tab is dropped so the
	// map never leaks. Dialog arms save or discard before closing, so a
	// direct close only ever drops a clean entry here.
	if !a.pathOpenInTabs(closedPath) {
		delete(a.dirty, closedPath)
	}

	// Preview stays on across tabs; fillCode gates it to Markdown.
	a.ensureTabVisible(0)
	a.ensureTabVisible(1)
	a.refresh()
}

// useSampleHistory installs the fixed sample rail without running git.
func (a *App) useSampleHistory() {
	history, details := sampleCommitLog()
	a.commits = history
	a.historyLabel = history.Branch
	a.headBranch = history.Branch
	a.commitDetails = details
	a.commitKeys = nil
	a.commitErrors = map[string]string{}
	a.commitOpen = ""
	a.commitFile = ""
	a.commitRows = nil
	a.commitPreview = nil
	a.historyScroll.SetOffset(0, len(history.Commits), a.historyVisibleRows())
	a.historyScroll.Limit = len(history.Commits)
	a.historyDone = true
	a.hoverCommit = ""
	a.branchOpen = false
	a.branchQuery = ""
}

// closeWorkingTree leaves Source Control and returns to the open file. When
// every tab is closed it opens the initial file first.
func (a *App) closeWorkingTree(ctx context.Context) {
	if len(a.tabs) == 0 {
		a.openInitial()
	}

	a.setMode(ctx, "explorer")
}

// toggleFolder flips one directory and reveals its children when it opens.
func (a *App) toggleFolder(path string) {
	a.onToggleDir(path)
}

// revealTreeFolder puts a newly expanded folder at the top of the tree.
func (a *App) revealTreeFolder(path string) {
	index := 0
	if !treeRowIndex(a.ws.Tree, a.folders, path, &index) {
		return
	}

	visible := a.treeVisibleRows()
	if index > a.treeOffset+visible-4 {
		a.treeOffset = index
	}

	a.clampTreeOffset(countTreeOpen(a.ws.Tree, a.folders), visible)
}

// treeRowIndex finds the row index of one path in the current fold state.
func treeRowIndex(nodes []*fileNode, open map[string]bool, path string, index *int) bool {
	for _, node := range nodes {
		pos := *index
		*index++

		if node.Path == path {
			*index = pos

			return true
		}

		if node.Dir && open[node.Path] && treeRowIndex(node.Children, open, path, index) {
			return true
		}
	}

	return false
}

// collapseAll closes every folder and drops in-flight directory loads so
// late replies are discarded (cancellation via token-drop).
func (a *App) collapseAll() {
	for path := range a.folders {
		delete(a.folders, path)
	}
	for path := range a.dirLoads {
		delete(a.dirLoads, path)
	}
	if a.ws != nil {
		var clear func([]*fileNode)
		clear = func(nodes []*fileNode) {
			for _, n := range nodes {
				n.Loading = false
				clear(n.Children)
			}
		}
		clear(a.ws.Tree)
	}

	a.treeOffset = 0

	if a.filter != "" {
		a.filter = ""
		a.page.Form().SetFormValue("filter", "")
	}

	a.refresh()
}

// setMode switches the activity bar destination.
func (a *App) setMode(_ context.Context, mode string) {
	if mode != "explorer" && mode != "changes" {
		return
	}

	if a.mode == "merge" {
		if a.mergeDirty {
			m := mode
			if a.requestMergeLeave(func(ctx context.Context) error {
				a.setMode(ctx, m)

				return nil
			}) {
				return
			}
		}

		a.leaveMergeMode()
	}

	a.mode = mode
	a.autosaveFocusSave()
	a.inlineCard = inlineCard{}
	if mode == "changes" && a.diffPath != "" && a.fileNav != nil {
		a.fileNav.Select(a.diffPath)
	}

	a.resetScroll()
	a.refresh()
}

// ReloadChanges reads live git when -root is set, or the bundled fixture.
func (a *App) ReloadChanges(ctx context.Context, announce bool) {
	if a.ws.Sample {
		a.changes = sampleChangeSet()
		a.useSampleHistory()
		a.diffSource = "working"
	} else {
		next, err := loadLiveChanges(ctx, a.ws.Root)
		if err != nil {
			if announce {
				a.showToast("error", "Git unavailable", err.Error())
				a.refresh()

				return
			}

			a.changes = changeSet{
				Branch:     "no git",
				EmptyTitle: "Git unavailable",
				Note:       "Git is unavailable at " + a.ws.Root + ". The explorer still reads the folder.",
			}
			a.commits = commitLog{Unavailable: true, Note: "Git is unavailable at " + a.ws.Root + "."}
			a.diffSource = "working"
			a.commitOpen = ""
			a.commitFile = ""
			a.commitRows = nil
			a.commitPreview = nil
			a.statuses = statusMap(a.changes)
			a.syncFileNav()
			a.selectFirstDiff()
			a.rebuildDiffRows()
			a.refresh()

			return
		}

		a.changes = next

		branches, head, branchErr := loadBranches(ctx, a.ws.Root)
		if branchErr == nil {
			a.branches = branches
			a.headBranch = head

			if a.changes.Branch == "detached" && head != "" {
				a.changes.Branch = head
			}

			if a.historyRef != "" {
				if _, ok := branchByRef(a.branches, a.historyRef); !ok {
					a.historyRef = ""
					a.historyLabel = head
				}
			}
		}

		history, historyErr := loadCommitLog(ctx, a.ws.Root, a.historyRef)
		if historyErr != nil {
			history = commitLog{
				Branch:      next.Branch,
				Ref:         a.historyRef,
				Note:        "History unavailable: " + historyErr.Error(),
				Unavailable: false,
			}
		} else if a.historyRef != "" {
			a.branchLogs.Put(a.historyRef, history)
		}

		if history.Head != a.commits.Head {
			a.commitDetails = map[string]*changedFile{}
			a.commitKeys = nil
			a.commitErrors = map[string]string{}
		}

		a.commits = history
		a.historyLabel = history.Branch
		a.historyScroll.Limit = len(history.Commits)
		a.historyDone = len(history.Commits) < a.historyLimit || a.historyLimit >= maxHistoryCommits

		if a.commitOpen != "" && a.findCommit(a.commitOpen) == nil {
			a.commitOpen = ""
			a.commitFile = ""
			a.commitRows = nil
			a.commitPreview = nil

			if a.diffSource == "commit" {
				a.diffSource = "working"
			}
		}
	}

	a.historyLimit = maxCommits
	a.historyDone = false
	a.historyScroll.SetOffset(0, len(a.commits.Commits), a.historyVisibleRows())
	a.statuses = statusMap(a.changes)
	a.syncFileNav()
	a.changesScroll.SetOffset(0, len(a.sidebarChangeFiles()), a.changeVisibleRows())
	if a.diffSource == "commit" {
		a.revealChangePath(a.commitFile)
		// Refresh (R) retries a failed patch instead of leaving the pane on
		// its error note: ensureCommitFile clears the stored error and asks
		// the worker again.
		if a.commitOpen != "" && a.commitFile != "" &&
			a.commitDetails[commitDetailKey(a.commitOpen, a.commitFile)] == nil {
			a.ensureCommitFile(ctx, a.commitOpen, a.commitFile)
		}
	}
	if a.diffSource == "branch" {
		a.refreshBranchChanges(ctx)
	}
	a.selectFirstDiff()
	a.rebuildDiffRows()
	a.resetScroll()
	a.reconcileMergeAfterReload()

	if announce {
		switch {
		case a.ws.Sample:
			a.showToast("info", "Sample changes", "The bundled fixture is fixed. Use -root for a live repository.")
		case len(a.changes.Files) == 0:
			a.showToast("info", "Working tree clean", "No tracked or untracked changes were found.")
		default:
			a.showToast("success", "Changes refreshed", "Read the working tree from git.")
		}
	}

	a.refresh()
}

// selectFirstDiff keeps the current file when it still exists.
func (a *App) selectFirstDiff() {
	a.pruneSelected()

	if len(a.changes.Files) == 0 {
		a.diffPath = ""
		a.diffRows = nil

		return
	}

	if findFile(a.changes.Files, a.diffPath) == nil {
		a.diffPath = a.changes.Files[0].Path
	}

	if len(a.selected) == 0 && a.diffPath != "" {
		a.setSingleSelect(a.diffPath)
	}

	if a.fileNav != nil {
		a.fileNav.Select(a.diffPath)
	}

	a.rebuildDiffRows()
}

type diffRowsCacheKey struct {
	source string
	path   string
	split  bool
}

type diffRowsCacheEntry struct {
	filePtr    *changedFile
	hunksPtr   *hunk
	hunksLen   int
	totalLines int
	add, del   int
	rows       []diffRow
	gen        uint64
}

// rebuildDiffRows renders every row for the selected file and split mode.
func (a *App) rebuildDiffRows() {
	if a.diffSource == "commit" {
		a.rebuildCommitRows()

		return
	}

	a.diffRows = nil

	file := findFile(a.changes.Files, a.diffPath)
	if a.diffSource == "branch" {
		file = findFile(a.branchChanges.Files, a.branchPath)
	}
	if a.diffSource == "agent" {
		a.diffRowsSeq++
		a.diffRowsGen = a.diffRowsSeq
		a.rebuildAgentDiffRows()
		return
	}
	if file == nil {
		a.diffRowsSeq++
		a.diffRowsGen = a.diffRowsSeq
		return
	}

	if file.TotalLines == 0 && !file.Oversized && a.diffSource != "branch" {
		file.TotalLines = a.fileTotalLines(file.Path)
	}

	var hunksPtr *hunk
	if len(file.Hunks) > 0 {
		hunksPtr = &file.Hunks[0]
	}
	cacheKey := diffRowsCacheKey{source: a.diffSource, path: file.Path, split: a.diffSplit}
	if entry, ok := a.diffRowsCache[cacheKey]; ok &&
		entry.filePtr == file &&
		entry.hunksLen == len(file.Hunks) &&
		entry.hunksPtr == hunksPtr &&
		entry.totalLines == file.TotalLines &&
		entry.add == file.Add &&
		entry.del == file.Del {
		a.diffRows = entry.rows
		a.diffRowsGen = entry.gen
		return
	}

	a.diffRowsSeq++
	a.diffRowsGen = a.diffRowsSeq

	lang := languageOf(file.Path)
	if a.diffSplit {
		a.diffRows = diffRowsSplit(*file, lang)
	} else {
		a.diffRows = diffRowsUnified(*file, lang)
	}
	if a.diffSource == "branch" {
		rows := a.diffRows[:0]
		for _, row := range a.diffRows {
			if row.Kind != rowExpand {
				rows = append(rows, row)
			}
		}
		a.diffRows = rows
	}

	if a.diffRowsCache == nil || len(a.diffRowsCache) >= 32 {
		a.diffRowsCache = make(map[diffRowsCacheKey]diffRowsCacheEntry)
	}
	a.diffRowsCache[cacheKey] = diffRowsCacheEntry{
		filePtr:    file,
		hunksPtr:   hunksPtr,
		hunksLen:   len(file.Hunks),
		totalLines: file.TotalLines,
		add:        file.Add,
		del:        file.Del,
		rows:       a.diffRows,
		gen:        a.diffRowsGen,
	}
}

func (a *App) readBranchChanges(ctx context.Context) (changeSet, error) {
	var changes changeSet
	if cmp := a.palx.compare; cmp[0] != "" && !a.ws.Sample {
		return loadRefsChanges(ctx, a.ws.Root, cmp[0], cmp[1])
	}
	if files := a.palx.compareFiles; files[0] != "" {
		return loadFileCompareChanges(a.ws, files[0], files[1])
	}
	if a.ws.Sample {
		changes = sampleChangeSet()
		changes.Note = "Bundled sample: combined changes from the sample branch commits."
		return changes, nil
	}
	base, err := defaultBranchRef(ctx, a.ws.Root)
	if err != nil {
		return changes, err
	}
	ref := a.historyRef
	if ref == "" {
		ref = "HEAD"
		for _, branch := range a.branches {
			if branch.CheckedOut {
				ref = branch.Ref
				break
			}
		}
	}
	return loadBranchChanges(ctx, a.ws.Root, base, ref)
}

func (a *App) showBranchChanges(ctx context.Context) {
	a.palx.compareFiles = [2]string{}
	a.presentBranchChanges(ctx, [2]string{})
}

// presentBranchChanges shows the branch view; a non-empty compare pair
// shows a two-ref comparison from the command palette instead.
func (a *App) presentBranchChanges(ctx context.Context, compare [2]string) {
	a.palx.compare = compare
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	changes, err := a.readBranchChanges(ctx)
	if err != nil {
		a.showToast("error", "Branch changes unavailable", err.Error())
		a.refresh()
		return
	}
	a.branchChanges = changes
	a.branchPath = ""
	if len(changes.Files) > 0 {
		a.branchPath = changes.Files[0].Path
	}
	a.diffSource = "branch"
	a.firstChangePending = ""
	a.changesScroll.SetOffset(0, len(changes.Files), a.changeVisibleRows())
	a.resetScroll()
	a.rebuildDiffRows()
	a.refresh()
	a.jumpToFirstChange(a.branchPath)
}

func (a *App) refreshBranchChanges(ctx context.Context) {
	changes, err := a.readBranchChanges(ctx)
	if err != nil {
		a.showToast("error", "Branch changes unavailable", err.Error())
		return
	}
	a.branchChanges = changes
	if findFile(changes.Files, a.branchPath) == nil {
		a.branchPath = ""
		if len(changes.Files) > 0 {
			a.branchPath = changes.Files[0].Path
		}
	}
	a.rebuildDiffRows()
}

func (a *App) selectBranchFile(path string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	if findFile(a.branchChanges.Files, path) == nil {
		return
	}
	a.branchPath = path
	a.revealChangePath(path)
	a.resetScroll()
	a.rebuildDiffRows()
	a.refresh()
	a.jumpToFirstChange(path)
}

// pickBranch loads history for a ref without changing the checkout.
func (a *App) pickBranch(ctx context.Context, ref string) {
	a.palx.compareFiles = [2]string{}
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	if ref != "" {
		if _, ok := branchByRef(a.branches, ref); !ok {
			return
		}
	}

	history, cached := a.branchLogs.Get(ref)
	if !cached {
		next, err := loadCommitLog(ctx, a.ws.Root, ref)
		if err != nil {
			a.showToast("error", "Branch history unavailable", err.Error())
			a.refresh()

			return
		}

		history = next
		a.branchLogs.Put(ref, history)
	}

	a.historyRef = ref
	a.historyLabel = history.Branch
	a.commits = history
	a.commitOpen = ""
	a.commitFile = ""
	a.commitRows = nil
	a.commitPreview = nil
	a.commitErrors = map[string]string{}
	a.historyLimit = maxCommits
	a.historyDone = len(history.Commits) < maxCommits
	a.historyScroll.SetOffset(0, len(history.Commits), a.historyVisibleRows())
	a.historyScroll.Limit = len(history.Commits)
	a.diffSource = "working"
	a.branchOpen = false
	a.branchQuery = ""
	a.rebuildDiffRows()
	a.resetScroll()
	a.refresh()
}

// refreshDiffOrPatch publishes a diff view update via retained PatchElements
// when possible, falling back cleanly to a full refresh() when structural
// chrome changed or ownframe refuses the patch.
func (a *App) refreshDiffOrPatch(prev View) {
	next := a.buildView()
	a.view = next
	if !a.patchDiffView(context.Background(), prev, next) {
		a.publishPreviewImages()
		a.publishView()
	}
	a.persistSession()
}

// selectDiff shows one file's working-tree diff.
func (a *App) selectDiff(path string) {
	prev := a.view
	if a.mode == "merge" {
		a.leaveMergeMode()
	}

	if _, ok := a.scmChangeFile(path); !ok {
		if findFile(a.changes.Files, path) == nil {
			return
		}
	}

	a.diffPath = path
	a.setSingleSelect(path)
	a.firstChangePending = ""
	a.changeNav = changeNavigation{}
	a.diffSource = "working"
	a.mode = "changes"
	a.inlineCard = inlineCard{}
	a.revealChangePath(path)
	if a.fileNav != nil {
		a.fileNav.Select(path)
	}
	a.rebuildDiffRows()
	a.resetScroll()
	a.jumpToFirstChangeNoRefresh(path)
	a.refreshDiffOrPatch(prev)
}

// toggleDiff previews one file while flipping its multi-select state for
// Ctrl-click.
func (a *App) toggleDiff(path string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
	}

	if _, ok := a.scmChangeFile(path); !ok {
		if findFile(a.changes.Files, path) == nil {
			return
		}
	}

	a.toggleSelect(path)
	a.diffPath = path
	a.firstChangePending = ""
	a.changeNav = changeNavigation{}
	a.diffSource = "working"
	a.mode = "changes"
	a.inlineCard = inlineCard{}
	a.revealChangePath(path)
	if a.fileNav != nil {
		a.fileNav.Select(path)
	}
	a.rebuildDiffRows()
	a.resetScroll()
	if !a.jumpToFirstChange(path) {
		a.refresh()
	}
}

// showWorkingDiff returns the lower pane to the working tree.
func (a *App) showWorkingDiff() {
	a.palx.compareFiles = [2]string{}
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	a.firstChangePending = ""
	a.changeNav = changeNavigation{}
	a.diffSource = "working"
	a.revealChangePath(a.diffPath)
	a.rebuildDiffRows()
	a.resetScroll()
	a.refresh()
}

// toggleCommit expands one commit in the history rail.
func (a *App) toggleCommit(ctx context.Context, hash string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	a.firstChangePending = ""
	commit := a.findCommit(hash)
	if commit == nil {
		return
	}
	a.changeNav = changeNavigation{}

	if a.commitOpen == hash {
		if a.diffSource != "commit" && len(commit.Files) > 0 {
			a.selectCommitFile(ctx, hash, commit.Files[0].Path)

			return
		}

		a.commitOpen = ""
		a.commitFile = ""
		a.commitRows = nil
		a.commitPreview = nil
		a.hoverCommit = ""

		if a.diffSource == "commit" {
			a.diffSource = "working"
			a.revealChangePath(a.diffPath)
			a.rebuildDiffRows()
		}

		a.resetScroll()
		a.refresh()

		return
	}

	a.commitOpen = hash
	a.commitFile = ""
	a.focusCommitPage(hash)

	if len(commit.Files) > 0 {
		a.commitFile = commit.Files[0].Path
		a.ensureCommitFile(ctx, hash, a.commitFile)
	}

	a.diffSource = "commit"
	a.changesScroll.SetOffset(0, len(commit.Files), a.changeVisibleRows())
	a.revealChangePath(a.commitFile)
	a.rebuildCommitRows()
	a.resetScroll()
	a.refresh()
	if !a.jumpToFirstChange(a.commitFile) && a.commitDetails[commitDetailKey(hash, a.commitFile)] == nil && a.commitFile != "" {
		a.firstChangePending = commitDetailKey(hash, a.commitFile)
	}
}

// selectCommitFile selects one file inside an expanded commit.
func (a *App) selectCommitFile(ctx context.Context, hash, path string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	a.firstChangePending = ""
	if a.findCommit(hash) == nil {
		return
	}
	a.changeNav = changeNavigation{}

	a.commitOpen = hash
	a.commitFile = path
	a.diffSource = "commit"
	a.revealChangePath(path)
	a.focusCommitPage(hash)
	a.ensureCommitFile(ctx, hash, path)
	a.rebuildCommitRows()
	a.resetScroll()
	a.refresh()
	if !a.jumpToFirstChange(path) && a.commitDetails[commitDetailKey(hash, path)] == nil && path != "" {
		a.firstChangePending = commitDetailKey(hash, path)
	}
}

// openCommitDiff puts the selected commit file in the lower diff pane.
func (a *App) openCommitDiff(ctx context.Context, hash string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	commit := a.findCommit(hash)
	if commit == nil {
		return
	}

	path := a.commitFile
	if a.commitOpen != hash || path == "" {
		path = ""

		if len(commit.Files) > 0 {
			path = commit.Files[0].Path
		}
	}

	a.selectCommitFile(ctx, hash, path)
}

// ensureCommitFile requests one commit patch. The worker reads git off the
// page loop; pollPatches stores the result when it arrives.
func (a *App) ensureCommitFile(_ context.Context, hash, path string) {
	if path == "" || a.ws.Sample {
		return
	}

	key := commitDetailKey(hash, path)
	if a.commitDetails[key] != nil {
		return
	}

	// A previous failure for this file must not block a retry: reselecting
	// the file or pressing R clears the error below and asks again.
	delete(a.commitErrors, key)

	if a.patchLoader == nil {
		// This fallback exists for an App built by a test without New. The
		// worker lives for the app and Close cancels its in-flight read.
		a.patchLoader = NewCommitPatchLoader(a.ws.Root, maxCommitPatchCache) //nolint:contextcheck // app-lifetime patch worker
	}

	// The loader owns a process-lifetime context; this call is not tied to a
	// request, and Close cancels an in-flight read.
	a.patchLoader.Request(context.Background(), hash, path) //nolint:contextcheck // app-lifetime patch worker
}

// pollPatches drains finished commit patches on the page loop.
func (a *App) pollPatches(ctx context.Context) bool {
	if a.patchLoader == nil {
		return false
	}

	changed := false

	for {
		result, ok := a.patchLoader.Poll()
		if !ok {
			break
		}

		if result.Err != nil {
			if result.Key == a.firstChangePending {
				a.firstChangePending = ""
			}
			a.storeCommitError(result.Key, result.Err.Error())
			a.showToast("error", "Commit diff unavailable", result.Err.Error())
			changed = true

			continue
		}

		if result.File == nil {
			continue
		}

		delete(a.commitErrors, result.Key)
		a.commitDetails[result.Key] = result.File
		a.commitKeys = append(a.commitKeys, result.Key)

		for len(a.commitKeys) > maxCommitPatchCache {
			old := a.commitKeys[0]
			a.commitKeys = a.commitKeys[1:]
			delete(a.commitDetails, old)
		}

		changed = true
	}

	if changed {
		if a.diffSource == "commit" {
			a.rebuildCommitRows()
			if a.firstChangePending == commitDetailKey(a.commitOpen, a.commitFile) && a.commitDetails[a.firstChangePending] != nil {
				if a.scrollY == 0 {
					a.jumpToFirstChange(a.commitFile)
				}
				a.firstChangePending = ""
			}
			a.refresh()
		}

		_ = a.page.Redraw(ctx)
	}

	return changed
}

// storeCommitError remembers one failed patch so the commit pane shows the
// failure instead of spinning on "Loading" forever. The map stays bounded
// like the patch cache; eviction drops an arbitrary oldest entry.
func (a *App) storeCommitError(key, msg string) {
	if a.commitErrors == nil {
		a.commitErrors = map[string]string{}
	}

	if _, seen := a.commitErrors[key]; !seen && len(a.commitErrors) >= maxCommitPatchCache {
		for old := range a.commitErrors {
			delete(a.commitErrors, old)

			break
		}
	}

	a.commitErrors[key] = msg
}

// focusCommitPage scrolls the history rail to the commit with hash.
func (a *App) focusCommitPage(hash string) {
	for i, commit := range a.commits.Commits {
		if commit.Hash == hash {
			a.revealHistoryIndex(i)

			return
		}
	}
}

// revealHistoryIndex scrolls the commit rail so one row is visible.
func (a *App) revealHistoryIndex(index int) {
	total := len(a.commits.Commits)
	visible := a.historyVisibleRows()
	start, end := a.historyScroll.Rows(total, visible)

	switch {
	case index < start:
		a.historyScroll.SetOffset(index, total, visible)
	case index >= end:
		a.historyScroll.SetOffset(index-visible+1, total, visible)
	}
}

// scrollHistory moves the commit rail by rows and may load the next batch.
func (a *App) scrollHistory(ctx context.Context, rows int) {
	a.historyScroll.ScrollBy(rows, len(a.commits.Commits), a.historyVisibleRows())
	a.maybeLoadMoreHistory(ctx)
	a.refresh()
}

// maybeLoadMoreHistory asks for a larger commit log when the rail crosses
// half of the commits it already has. The git read runs off the page loop.
func (a *App) maybeLoadMoreHistory(ctx context.Context) {
	a.startHistoryLoad(ctx)
}

// rebuildCommitRows renders the selected commit file's patch.
func (a *App) rebuildCommitRows() {
	a.diffRowsGen++
	a.commitRows = nil
	a.commitPreview = nil

	file := a.commitDetails[commitDetailKey(a.commitOpen, a.commitFile)]
	if file == nil {
		return
	}

	if file.TotalLines == 0 && !file.Oversized {
		file.TotalLines = a.fileTotalLines(file.Path)
	}

	lang := languageOf(file.Path)
	a.commitPreview = diffRowsUnified(*file, lang)

	if a.diffSplit {
		a.commitRows = diffRowsSplit(*file, lang)
	} else {
		a.commitRows = a.commitPreview
	}
}

// setSplit switches between unified and split diff rows.
func (a *App) setSplit(split bool) {
	prev := a.view
	a.diffSplit = split
	a.rebuildDiffRows()
	a.resetScroll()
	a.refreshDiffOrPatch(prev)
}

// jumpHunk moves to the previous or next change block in the current diff.
// It shares fileNavChangeStep so the crumbs arrows and the bottom-center
// navigator use one highlight and one enabled state. A lone addition, or an
// adjacent addition and deletion, is one block, so both arrows stay off.
// With several blocks the down arrow starts on and the up arrow turns on
// after stepping down.
func (a *App) jumpHunk(delta int) {
	a.fileNavChangeStep(delta)
}

// showToast publishes one message card.
func (a *App) showToast(kind, title, message string) {
	a.recordNotification(kind, title, message)
	a.toast = toastView{Show: true, Kind: kind, Title: title, Message: message, until: time.Now().Add(toastLifetime)}

	// Wake the loop just after expiry so the card leaves without input. A
	// wake requested from inside the current frame is dropped when that
	// frame ends, so the timer fires it off-loop, as autosave does.
	if a.toastTimer != nil {
		a.toastTimer.Stop()
	}

	a.toastTimer = time.AfterFunc(toastLifetime+50*time.Millisecond, func() {
		if a.page != nil {
			a.page.WantFrameIn(0)
		}
	})
}

// toastLifetime is how long a message card stays before it dismisses itself.
const toastLifetime = 5 * time.Second

// pollToast hides the message card once its lifetime has elapsed.
func (a *App) pollToast() {
	if a.toast.Show && !a.toast.until.IsZero() && !time.Now().Before(a.toast.until) {
		a.clearToast()
	}
}

// clearToast hides the message card.
func (a *App) clearToast() {
	a.toast = toastView{}
	a.refresh()
}

// togglePreview switches a Markdown file between source and rendered rows.
func (a *App) togglePreview() {
	doc := a.activeDoc()
	if doc == nil || doc.Lang != langMarkdown || doc.Err != "" || doc.Binary {
		a.showToast("info", "Markdown preview", "Preview is available for Markdown files.")
		a.refresh()

		return
	}

	a.preview = !a.preview
	if a.preview {
		a.finishEdit()
		doc.ensurePreview(a.previewCols())
	}

	a.resetScroll()
	a.refresh()
}

// outlineLine jumps from the details outline to the source line. In changes
// mode the outline belongs to the selected diff file, so open it first.
func (a *App) outlineLine(line int) {
	if a.mode == "changes" && a.diffPath != "" {
		a.openFilePreview(a.diffPath)
	}

	a.scrollToSourceLine(line)
}

// scrollToSourceLine jumps to a source line, using the preview anchor when the
// rendered view is active.
func (a *App) scrollToSourceLine(line int) {
	target := line

	if doc := a.activeDoc(); a.preview && doc != nil && doc.Lang == langMarkdown && len(doc.PreviewLine) > 0 {
		if line >= 0 && line < len(doc.PreviewLine) && doc.PreviewLine[line] >= 0 {
			target = doc.PreviewLine[line]
		}
	} else if doc := a.activeDoc(); doc != nil {
		if line < 0 {
			line = 0
		}

		if line >= len(doc.Lines) {
			line = len(doc.Lines) - 1
		}

		doc.revealLine(line)
		target = a.rowOfLine(doc, a.activeGroup(), line)
	}

	a.scrollTo(target * a.zx(rowH))
}

// toggleDetails opens or closes the details drawer.
func (a *App) toggleDetails() {
	a.details = !a.details
	a.refresh()
}

// statusMap turns the change list into the badges the explorer shows.
func statusMap(cs changeSet) map[string]string {
	out := make(map[string]string, len(cs.Files)+len(cs.Conflicts))

	for _, file := range cs.Files {
		out[file.Path] = file.Status
	}

	for _, file := range cs.Conflicts {
		out[file.Path] = file.Status
	}

	return out
}
