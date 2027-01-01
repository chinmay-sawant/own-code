package app

import (
	"context"
	"fmt"
	"strings"
)

// Palette ids for the git extras. Typed ids carry their argument after the
// colon, the same way compare and stash-apply do.
const (
	paletteCmdReview          = "git-review"
	paletteCmdAmend           = "git-amend"
	paletteCmdBranchNew       = "git-branch-new"
	paletteCmdBranchDeletePck = "git-branch-delete-pick"
	paletteCmdBranchCreatePfx = "branch-create:"
	paletteCmdBranchDeletePfx = "branch-delete:"

	confirmBranchDelete = "branch-delete"
)

// gitExtraCatalog lists the static palette rows of the git extras.
func gitExtraCatalog() []paletteRow {
	return []paletteRow{
		{Cmd: paletteCmdReview, Name: "Git: Review Changes", Dir: "Reviewer subagents check staged or uncommitted changes before you commit"},
		{Cmd: paletteCmdAmend, Name: "Git: Amend Last Commit", Dir: "Replace the last commit with the staged changes and a new message"},
		{Cmd: paletteCmdBranchNew, Name: "Git: Create Branch…", Dir: "Create a branch at HEAD and switch to it"},
		{Cmd: paletteCmdBranchDeletePck, Name: "Git: Delete Branch…", Dir: "Delete a merged local branch (asks first)"},
	}
}

// parseBranchQuery reads "create branch x", "new branch x", "branch create x"
// and "delete branch [filter]". The optional "git:" prefix is ignored.
func parseBranchQuery(query string) (verb, arg string, ok bool) {
	fields := strings.Fields(query)
	if len(fields) > 0 && strings.EqualFold(fields[0], "git:") {
		fields = fields[1:]
	}

	if len(fields) < 2 {
		return "", "", false
	}

	first, second := strings.ToLower(fields[0]), strings.ToLower(fields[1])

	switch {
	case second == "branch" && (first == "create" || first == "new"):
		verb = "create"
	case second == "branch" && first == "delete":
		verb = "delete"
	case first == "branch" && (second == "create" || second == "new"):
		verb = "create"
	case first == "branch" && second == "delete":
		verb = "delete"
	default:
		return "", "", false
	}

	return verb, strings.Join(fields[2:], " "), true
}

// validBranchName accepts a conservative branch spelling: no spaces, no
// leading dash, no "..", and nothing git itself rejects below.
func validBranchName(name string) bool {
	if !validRefArg(name) || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".lock") || strings.Contains(name, "@{") {
		return false
	}

	return !strings.HasPrefix(name, "/") && !strings.Contains(name, "//") && name != "HEAD"
}

// branchExtraRows turns a typed branch query into palette rows.
func (a *App) branchExtraRows(query string) []paletteRow {
	verb, arg, ok := parseBranchQuery(query)
	if !ok {
		return nil
	}

	if verb == "create" {
		if !validBranchName(arg) {
			return nil
		}

		return []paletteRow{{
			Cmd:  paletteCmdBranchCreatePfx + arg,
			Name: "Git: Create Branch " + arg,
			Dir:  a.inRepo("git switch -c " + arg + " (from HEAD)"),
		}}
	}

	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()

	a.ensureRepo()
	rows, _, err := loadBranches(ctx, a.gitDir())
	if err != nil {
		return nil
	}

	var out []paletteRow

	for _, row := range rows {
		if !row.Local || row.CheckedOut || !strings.Contains(strings.ToLower(row.Name), strings.ToLower(arg)) {
			continue
		}

		out = append(out, paletteRow{
			Cmd:  paletteCmdBranchDeletePfx + row.Name,
			Name: "Git: Delete Branch " + row.Name,
			Dir:  a.inRepo("Delete the local branch after you confirm"),
		})
	}

	return out
}

// createBranch makes a branch at HEAD and switches to it. The working tree
// travels with the switch, so uncommitted edits are kept.
func (a *App) createBranch(ctx context.Context, name string) {
	if a.scmGuard() {
		return
	}

	if !validBranchName(name) {
		a.showToast("error", "Invalid branch name", name)

		return
	}

	if _, err := gitBytes(ctx, a.gitDir(), "switch", "-c", name); err != nil {
		a.showToast("error", "Create branch failed", err.Error())

		return
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Branch created", a.inRepo(name))
}

// requestDeleteBranch opens the confirm dialog for one local branch.
func (a *App) requestDeleteBranch(name string) {
	if a.scmGuard() {
		return
	}

	if !validBranchName(name) {
		a.showToast("error", "Invalid branch name", name)

		return
	}

	a.confirmOpen = true
	a.confirmKind = confirmBranchDelete
	a.confirmPaths = []string{name}
	a.confirmTitle = a.inRepo("Delete branch " + name + "?")
	a.confirmMsg = "Git refuses when the branch has commits that are not merged. The checked-out branch cannot be deleted."
	a.refresh()
}

// deleteBranchConfirmed runs a safe delete (git branch -d), never -D.
func (a *App) deleteBranchConfirmed(ctx context.Context, names []string) error {
	for _, name := range names {
		if _, err := gitBytes(ctx, a.gitDir(), "branch", "-d", name); err != nil {
			a.showToast("error", "Delete branch failed", err.Error())
			a.refresh()

			return nil
		}

		a.showToast("success", "Branch deleted", a.inRepo(name))
	}

	a.refreshAfterSCMMutation(ctx)
	a.refresh()

	return nil
}

// openAmendDialog opens the commit dialog on the last commit's message. The
// current draft is kept and comes back when the dialog is cancelled.
func (a *App) openAmendDialog(ctx context.Context) error {
	if a.scmGuard() {
		return nil
	}

	msg, err := gitText(ctx, a.gitDir(), "log", "-1", "--format=%B")
	if err != nil || msg == "" {
		a.showToast("info", "Nothing to amend", "This repository has no commit yet.")
		a.refresh()

		return nil
	}

	if !a.commitDialogAmend {
		a.commitAmendDraft = a.commitDialogMsg
	}

	a.commitDialogAmend = true
	a.commitDialogMsg = msg
	a.commitDialogNote = ""

	if pushed, _ := gitText(ctx, a.gitDir(), "branch", "-r", "--contains", "HEAD"); pushed != "" {
		a.commitDialogNote = "This commit is already on a remote branch. Amending it rewrites history."
	}

	a.commitDialogOpen = true
	a.commitDialogErr = ""
	a.refresh()

	return a.page.Form().Focus(ctx, "commit-message")
}

// endAmend leaves amend mode and restores the saved draft.
func (a *App) endAmend(keepMsg bool) {
	if !a.commitDialogAmend {
		return
	}

	a.commitDialogAmend = false
	a.commitDialogNote = ""

	if !keepMsg {
		a.commitDialogMsg = a.commitAmendDraft
	}

	a.commitAmendDraft = ""
}

// amendArgs builds the git arguments of the amend commit.
func amendArgs(msg string) []string {
	subject, body := splitCommitMessage(msg)
	args := []string{"commit", "--amend", "-m", subject}

	if body != "" {
		args = append(args, "-m", body)
	}

	return args
}

// doAmend replaces the last commit with the index and the dialog message.
func (a *App) doAmend(ctx context.Context) error {
	msg := strings.TrimSpace(a.commitDialogMsg)
	if msg == "" {
		a.commitDialogErr = "Write a commit message before amending."
		a.refresh()

		return nil
	}

	if a.scmGuard() {
		return nil
	}

	if a.outsideStaged() {
		return nil
	}

	committed := a.beforeCommit(ctx)
	if _, err := gitBytes(ctx, a.gitDir(), amendArgs(msg)...); err != nil {
		a.commitDialogErr = err.Error()
		a.refreshAfterSCMMutation(ctx)
		a.refresh()

		return nil
	}

	subject, _ := splitCommitMessage(msg)

	a.commitDialogOpen = false
	a.endAmend(false)
	a.commitDialogErr = ""
	committed(subject)
	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Commit amended", a.inRepo(fmt.Sprint(subject)))
	a.refresh()

	return nil
}
