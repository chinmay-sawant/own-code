package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/dap"
)

func multiRootToolsApp(t *testing.T) (*App, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest, base := multiRootFixture(t)
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.cancelAllOpenCodeRuns(); a.Close() })
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	return a, base
}

func waitFileText(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(path); err == nil && strings.HasSuffix(string(raw), "\n") {
			return strings.TrimSpace(string(raw))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no output in %s", path)
	return ""
}

func TestMultiRootTerminalAndTasksStayInTheirFolder(t *testing.T) {
	t.Setenv("OWN_CODE_SHELL", "/bin/sh")
	a, base := multiRootToolsApp(t)
	ctx := context.Background()
	for _, repo := range []string{"own-code", "ownframe"} {
		mk := "mark:\n\tsleep 1; pwd > mark.out\n"
		if err := os.WriteFile(filepath.Join(base, repo, "Makefile"), []byte(mk), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, task := range a.workspaceTasks() {
		if strings.HasSuffix(task.ID, "/make:mark") {
			ids = append(ids, task.ID)
			if task.Dir == "" || !strings.Contains(taskRowHint(task), task.Dir) {
				t.Fatalf("task hides its folder: %+v", task)
			}
		}
	}
	if want := []string{"own-code/make:mark", "ownframe/make:mark"}; !slices.Equal(ids, want) {
		t.Fatalf("task ids = %v", ids)
	}

	a.openFile("own-code/go.mod")
	a.startTerminalSession(ctx)
	_, first := a.term.Active()
	if first == nil || first.Info().Dir != filepath.Join(base, "own-code") {
		t.Fatalf("shell dir = %+v", first)
	}

	// A task of another folder never types into that shell.
	a.runTask(ctx, "ownframe/make:mark")
	_, task := a.term.Active()
	if task.Info().Dir != filepath.Join(base, "ownframe") || task.ID() == first.ID() {
		t.Fatalf("task shell = %+v", task.Info())
	}
	a.openFile("blinkless/go.mod") // focus moves while it runs
	if got := waitFileText(t, filepath.Join(base, "ownframe", "mark.out")); got != filepath.Join(base, "ownframe") {
		t.Fatalf("task ran in %q", got)
	}
	for _, other := range []string{"own-code", "blinkless"} {
		if _, err := os.Stat(filepath.Join(base, other, "mark.out")); err == nil {
			t.Fatalf("task also ran in %s", other)
		}
	}

	// Relative links in the output resolve against the shell, not the focus.
	open, abs := a.resolveTermLink("go.mod")
	if open != "ownframe/go.mod" || !a.termLinkInsideWorkspace(abs) {
		t.Fatalf("link = %q %q", open, abs)
	}
	if a.termLinkInsideWorkspace(filepath.Join(base, "all.own-code-workspace")) {
		t.Fatal("a file outside every folder was allowed")
	}
	var titles []string
	for _, tab := range a.terminalView().Sessions {
		titles = append(titles, tab.Title)
	}
	if len(titles) != 2 || !strings.HasSuffix(titles[0], "· own-code") || !strings.HasSuffix(titles[1], "· ownframe") {
		t.Fatalf("tab titles = %v", titles)
	}
}

func TestMultiRootTerminalRefusesMissingFolder(t *testing.T) {
	t.Setenv("OWN_CODE_SHELL", "/bin/sh")
	a, _ := multiRootToolsApp(t)
	if a.startTerminalIn(context.Background(), "/bin/sh", "") {
		t.Fatal("a shell started without a folder")
	}
	if sessions := a.term.Sessions(); len(sessions) != 0 {
		t.Fatalf("sessions = %+v", sessions)
	}
}

func TestMultiRootDebugBindsProgramFolder(t *testing.T) {
	a, base := multiRootToolsApp(t)
	ctx := context.Background()
	fake := newFakeDAPAdapter()
	var dirs []string
	a.ensureDebug().debugAdapterDial = func(ctx context.Context, cmd string, args []string, dir string, opts dap.Options) (*dap.Client, error) {
		dirs = append(dirs, dir)
		return fake.dial(ctx, cmd, args, dir, opts)
	}
	t.Cleanup(func() { _ = a.debugStop(context.Background()) })

	a.openFile("ownframe/pkg/x_test.go")
	if err := a.debugStartDefault(ctx); err != nil {
		t.Fatal(err)
	}
	a.openFile("blinkless/go.mod")
	if want := filepath.Join(base, "ownframe"); len(dirs) != 1 || dirs[0] != want {
		t.Fatalf("adapter dirs = %v", dirs)
	}
	if got := a.debugWorkspacePath(filepath.Join(base, "ownframe", "go.mod")); got != "ownframe/go.mod" {
		t.Fatalf("frame path = %q", got)
	}
	if got := a.debugAdapterPath("blinkless/go.mod"); got != filepath.Join(base, "blinkless", "go.mod") {
		t.Fatalf("adapter path = %q", got)
	}
	if !slices.Contains(a.ensureDebug().output, "Debugging in "+filepath.Join(base, "ownframe")) {
		t.Fatalf("output = %q", a.ensureDebug().output)
	}
	// An unavailable folder is refused, not replaced by another one.
	if err := a.startDebugSession(ctx, "dlv", nil, "gone"); err == nil {
		t.Fatal("debugged a missing folder")
	}
	if len(dirs) != 1 {
		t.Fatalf("adapter dirs = %v", dirs)
	}
}

func TestMultiRootAgentNeedsFolderGrant(t *testing.T) {
	a, base := multiRootToolsApp(t)
	ctx := context.Background()

	if _, err := canonicalWorkspaceRoot(a.ws.Root); err == nil {
		t.Fatal("the manifest file was accepted as an agent root")
	}
	refused := func(when string) {
		t.Helper()
		if root, ok := a.agentRoot(); ok {
			t.Fatalf("%s: agent can access %s", when, root)
		}
		if _, err := a.openCodeChipRoot(); err == nil {
			t.Fatalf("%s: context can be attached", when)
		}
		if a.openCodeStateDir() != "" || a.openCodePanelView().WorkspaceAvailable {
			t.Fatalf("%s: panel is usable", when)
		}
		for _, p := range a.openCodeEnvFilePaths() {
			if strings.HasPrefix(p, base) {
				t.Fatalf("%s: reads %s", when, p)
			}
		}
	}
	a.openFile("own-code/go.mod")
	refused("on open")
	if err := a.opencodePanelAction(ctx, paletteCmdOpenCodePanel); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.openCode.panelStatus, "OpenCode: Use Folder") {
		t.Fatalf("status = %q", a.openCode.panelStatus)
	}

	var rows []string
	for _, r := range a.agentFolderRows() {
		rows = append(rows, strings.TrimPrefix(r.Cmd, paletteCmdOCFolderPrefix))
	}
	if want := []string{"own-code", "ownframe", "blinkless", "nested"}; !slices.Equal(rows, want) {
		t.Fatalf("folder rows = %v", rows)
	}
	if err := a.runOpenCodeAction(ctx, paletteCmdOCFolderPrefix+"ownframe"); err != nil {
		t.Fatal(err)
	}
	a.openFile("blinkless/go.mod") // focus does not move the grant
	want := filepath.Join(base, "ownframe")
	if root, ok := a.agentRoot(); !ok || root != want {
		t.Fatalf("root = %q %v", root, ok)
	}
	if a.openCodeStateDir() != filepath.Join(want, ".own-code") {
		t.Fatalf("state dir = %q", a.openCodeStateDir())
	}
	// Equal names stay apart: only the granted folder's file is offered.
	var mentions []string
	for _, c := range a.openCodeMentionCandidates("go.mod") {
		if c.Kind == openCodeChipFile {
			mentions = append(mentions, c.Path)
		}
	}
	if !slices.Equal(mentions, []string{"go.mod"}) {
		t.Fatalf("mentions = %v", mentions)
	}
	if _, ok := a.agentRel("own-code/go.mod"); ok {
		t.Fatal("a file of another folder is inside the grant")
	}
	if got := a.agentKey("go.mod"); got != "ownframe/go.mod" {
		t.Fatalf("key = %q", got)
	}
	chip, err := a.captureOpenCodeChip(openCodeMentionCandidate{Kind: openCodeChipFile, Path: "go.mod"})
	if err != nil || chip.Root != want || !strings.Contains(chip.Text, "module ownframe") {
		t.Fatalf("chip = %+v %v", chip, err)
	}
	if _, err := a.captureOpenCodeChip(openCodeMentionCandidate{Kind: openCodeChipFile}); err == nil {
		t.Fatal("attached the focused file of another folder")
	}

	// Losing the folder revokes the grant; getting it back does not restore it.
	a.ws.markRootUnavailable(a.ws.rootNode("ownframe"), "test")
	refused("unavailable")
	a.ws.markRootAvailable(a.ws.rootNode("ownframe"))
	refused("back again")
}

func TestMultiRootAgentProposalsAndDirtyGuards(t *testing.T) {
	a, base := multiRootToolsApp(t)
	repo := filepath.Join(base, "ownframe")
	e2eGit(t, repo, "init", "-q")
	e2eGit(t, repo, "add", ".")
	e2eGit(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "base")
	if !a.grantAgentFolder("ownframe") {
		t.Fatal(a.openCode.panelStatus)
	}
	a.openCode.selectedSessionID = "s1"
	for _, p := range []string{"own-code/go.mod", "ownframe/go.mod", "blinkless/go.mod"} {
		a.openFile(p)
	}

	a.dirty["own-code/go.mod"] = true
	a.dirty["blinkless/go.mod"] = true
	if a.dirtyBufferFor(repo, "go.mod") {
		t.Fatal("another folder's unsaved go.mod blocks this one")
	}
	if got := a.dirtyRelPaths(repo); len(got) != 0 {
		t.Fatalf("dirty = %v", got)
	}
	a.dirty["ownframe/go.mod"] = true
	if !a.dirtyBufferFor(repo, "go.mod") {
		t.Fatal("unsaved go.mod was not guarded")
	}
	if got := a.dirtyRelPaths(repo); !slices.Equal(got, []string{"go.mod"}) {
		t.Fatalf("dirty = %v", got)
	}

	proposal := e2eProposal(t, repo, "go.mod", "module agent\n")
	a.addAgentProposal("s1", proposal)
	id := openCodeAgentProposalID(proposal)
	if err := a.acceptOpenCodeProposal(id); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.openCode.panelStatus, "unsaved edits") {
		t.Fatalf("status = %q", a.openCode.panelStatus)
	}
	delete(a.dirty, "ownframe/go.mod")
	if err := a.acceptOpenCodeProposal(id); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(repo, "go.mod")); got != "module agent\n" {
		t.Fatalf("ownframe go.mod = %q (%s)", got, a.openCode.panelStatus)
	}
	if got := strings.Join(a.docs["ownframe/go.mod"].Lines, "\n"); !strings.Contains(got, "module agent") {
		t.Fatalf("open buffer = %q", got)
	}
	for _, other := range []string{"own-code", "blinkless"} {
		if got := readText(t, filepath.Join(base, other, "go.mod")); got != "module "+other+"\n" {
			t.Fatalf("%s changed: %q", other, got)
		}
		if _, err := os.Stat(filepath.Join(base, other, ".own-code")); err == nil {
			t.Fatalf("agent state written into %s", other)
		}
	}
}
