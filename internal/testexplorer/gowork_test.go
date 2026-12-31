package testexplorer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRunModuleOutsideGoWork(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"go.work":       "go 1.24\n\nuse ./in\n",
		"in/go.mod":     "module example.org/in\n\ngo 1.24\n",
		"out/go.mod":    "module example.org/out\n\ngo 1.24\n",
		"out/a_test.go": "package out\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := Discover(context.Background(), []string{root}, DiscoverOptions{})
	targets, err := PlanTargets(c, ScopeWorkspace, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	var r Runner
	run := r.Start(context.Background(), c, RunSpec{Scope: ScopeWorkspace, Targets: targets}, func() {})
	<-run.Done()
	s := run.Snapshot()
	sum := Summarize(s.Results)
	if sum.Passed != 1 || len(sum.PackageErrors) != 0 {
		t.Fatalf("summary = %+v", sum)
	}
}
