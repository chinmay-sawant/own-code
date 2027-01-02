package codereview

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestConfigureSkipAndBudget(t *testing.T) {
	var lenses []Lens
	for _, r := range (Settings{Disabled: []string{"Tests"}, Custom: []Custom{{Name: "Mine", Focus: "naming"}}}).Reviewers(Lenses(nil)) {
		if r.On {
			lenses = append(lenses, r.Configured(""))
		}
	}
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

func TestEditedReviewers(t *testing.T) {
	defaults := Lenses([]Skill{{Name: "my-review", Body: "- one\r\n- two\n"}, {Name: "Mine", Body: "hidden"}})
	s := Settings{
		Edited: []Custom{{Name: "Concurrency", Focus: "only channels"}, {Name: "Tests", File: "t.md"}, {Name: "gone-review", Focus: "x"}},
		Custom: []Custom{{Name: "mine", Focus: "naming"}},
	}
	got := map[string]Reviewer{}
	for _, r := range s.Reviewers(defaults) {
		got[r.Name] = r
	}
	if len(got) != 7 {
		t.Fatalf("reviewers = %v", got)
	}
	// An edit changes the text and nothing else.
	if l := got["Concurrency"].Configured(""); l.Focus != "only channels" || l.Category != CategoryConcurrency || l.Skill != "" {
		t.Errorf("edited = %+v", l)
	}
	// A file adds to the default text.
	if l := got["Tests"].Configured("from the file"); !strings.Contains(l.Skill, "changed behaviour") || !strings.Contains(l.Skill, "from the file") {
		t.Errorf("with a file = %+v", l)
	}
	if r := got["my-review"]; r.Edited || r.Instructions() != "- one\n- two" || r.Configured("").Skill != defaults[5].Skill {
		t.Errorf("unedited skill = %+v", r)
	}
	if r := got["mine"]; !r.Own || r.Instructions() != "naming" {
		t.Errorf("own = %+v", r)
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
