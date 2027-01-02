package codereview

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestConfigureSkipAndBudget(t *testing.T) {
	lenses := Configure(Lenses(nil), []string{"Tests"}, []Custom{{Name: "Mine", Focus: "naming"}})
	deps := Changes{Files: []FileDiff{{Path: "go.mod", Lines: 2}, {Path: "go.sum", Lines: 4}}}
	run, skipped := Applicable(slices.Clone(lenses), deps)
	var names []string
	for _, l := range run {
		names = append(names, l.Name)
	}
	if strings.Join(names, ",") != "Edge cases,Mine" || strings.Join(skipped, ",") != "Concurrency,Error handling,Performance" {
		t.Fatalf("run %v skipped %v", names, skipped)
	}
	if run, _ := Applicable(lenses, Changes{Files: []FileDiff{{Path: "go.mod"}, {Path: "a.go"}}}); len(run) != len(lenses) {
		t.Fatalf("code change ran %d of %d", len(run), len(lenses))
	}
	if small, big := ToolBudget(deps), ToolBudget(Changes{Files: []FileDiff{{Lines: 100000}}}); small > 6 || big != 24 {
		t.Fatalf("budgets %d %d", small, big)
	}
}

func TestCollectIncludesSurroundingCode(t *testing.T) {
	ctx := context.Background()
	dir, git := repo(t)
	old := "package p\n\nfunc F() {\n" + strings.Repeat("\t_ = 0\n", 30) + "\t_ = 1\n}\n"
	write(t, dir, "a.go", old)
	for _, args := range [][]string{{"add", "a.go"}, {"commit", "-qm", "one"}} {
		if _, err := git(ctx, args...); err != nil {
			t.Fatal(args, err)
		}
	}
	write(t, dir, "a.go", strings.Replace(old, "_ = 1", "_ = 2", 1))
	got, err := Collect(ctx, dir, ScopeWorking, "", git)
	if err != nil || len(got.Files) != 1 || got.Files[0].Lines != 2 || !strings.Contains(got.Files[0].Patch, "func F() {") {
		t.Fatalf("%+v, %v", got, err)
	}
}
