package app

import (
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
)

// TestLargeSearchIndependentLimits: the request limits that are not file
// eligibility keep their own bounds.
func TestLargeSearchIndependentLimits(t *testing.T) {
	t.Parallel()

	if taskMaxFileBytes != 1<<20 || openCodeProposalMaxFileBytes != 256<<10 || maxWorkspaceSymbols != 20000 {
		t.Fatal("an independent limit moved; update the list in package filelimit")
	}
	// The older names still agree with the shared policy.
	if maxEditableBytes != filelimit.EditBytes || maxEditableLines != filelimit.EditLines ||
		maxLineBytes != filelimit.LineBytes || maxLargeFileBytes != filelimit.ViewBytes {
		t.Fatal("app constants drifted from package filelimit")
	}

	// A Makefile past the scan budget lists only the targets inside it.
	dir := t.TempDir()
	writeFile(t, dir, "Makefile", "early:\n"+strings.Repeat("# pad\n", taskMaxFileBytes/6+1)+"late:\n")
	tasks := makeTasks(dir)
	if len(tasks) != 1 || tasks[0].ID != "make:early" {
		t.Fatalf("tasks = %+v", tasks)
	}
}
