package testexplorer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func runTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runAll(t *testing.T, r *Runner, c Catalog, targets []Target) Snapshot {
	t.Helper()
	run := r.Start(context.Background(), c, RunSpec{Targets: targets}, nil)
	select {
	case <-run.Done():
	case <-time.After(3 * time.Minute):
		run.Cancel()
		t.Fatal("run did not finish")
	}
	return run.Snapshot()
}

func plan(t *testing.T, c Catalog, scope Scope, sel Selection) []Target {
	t.Helper()
	targets, err := PlanTargets(c, scope, sel)
	if err != nil {
		t.Fatal(err)
	}
	return targets
}

const parseTest = `package parser

import "testing"

func TestParse(t *testing.T) {
	t.Run("valid", func(t *testing.T) {})
	t.Run("bad+input", func(t *testing.T) { BODY })
}

func TestParseOther(t *testing.T) {}
`

// The plan's worked failure: two modules, one failing subtest in module B.
func TestRunWorkedExample(t *testing.T) {
	broken := strings.Replace(parseTest, "BODY", `t.Error("assertion in B")`, 1)
	root := runTree(t, map[string]string{
		"a/go.mod":                "module a\n\ngo 1.24\n",
		"a/parser/parse_test.go":  strings.Replace(parseTest, "BODY", "", 1),
		"b/go.mod":                "module b\n\ngo 1.24\n",
		"b/parser/parse_test.go":  broken,
		"b/parser/other_test.go":  "package parser\nimport \"testing\"\nfunc TestElsewhere(t *testing.T) {}\n",
		"b/empty/empty_test.go":   "package empty\n",
		"b/nofiles/nofiles.go":    "package nofiles\n",
		"b/skip/skip_test.go":     "package skip\nimport \"testing\"\nfunc TestLater(t *testing.T) { t.Skip(\"later\") }\nfunc BenchmarkSum(b *testing.B) { for b.Loop() {} }\n",
		"b/fuzz/fuzz_test.go":     "package fuzz\nimport \"testing\"\nfunc FuzzIt(f *testing.F) { f.Add(1); f.Fuzz(func(t *testing.T, n int) {}) }\n",
		"b/special/sp_test.go":    "package special\nimport \"testing\"\nfunc TestS(t *testing.T) { for _, n := range []string{\"a[b]\", \"x|y\", \"p(q\", \"^$.*\", `back\\sl`, \"two words\", \"l1/l2\", \"ab\"} { t.Run(n, func(t *testing.T) {}) } }\n",
		"b/special/other_test.go": "package special\nimport \"testing\"\nfunc TestT(t *testing.T) { t.Run(\"ab\", func(t *testing.T) {}); t.Run(\"l2\", func(t *testing.T) {}) }\n",
	})
	discover := func() Catalog { return Discover(context.Background(), []string{root}, DiscoverOptions{}) }
	cat := discover()
	modB := filepath.Join(root, "b")
	id := func(pkg, name string) ID { return ID{Root: root, Module: modB, Package: pkg, Name: name} }
	var r Runner

	targets := plan(t, cat, ScopeTest, Selection{IDs: []ID{id("b/parser", "TestParse/bad+input")}})
	want := []string{"test", "-json", "-p", "1", "-count=1", "-run", "^TestParse$/^bad[+]input$", "./parser"}
	if len(targets) != 1 || targets[0].ModuleDir != modB || !slices.Equal(Args(RunSpec{}, targets[0]), want) || targets[0].Note == "" {
		t.Fatalf("targets = %+v", targets)
	}

	first := runAll(t, &r, cat, plan(t, cat, ScopeModule, Selection{Dir: modB}))
	got := byName(first.Results)
	bad := got["b/parser TestParse/bad+input"]
	if bad.Status != StatusFailed || got["b/parser TestParse/valid"].Status != StatusPassed ||
		got["b/skip TestLater"].Status != StatusSkipped || got["b/empty "].Status != StatusPassed ||
		got["b/nofiles "].Status != StatusSkipped || first.Spec.SourceRevision == "" || first.Spec.ID == 0 {
		t.Fatalf("results = %+v", got)
	}
	if pos, ok := Location(cat, bad); !ok || pos.File != filepath.Join(modB, "parser", "parse_test.go") || pos.Line != 7 {
		t.Fatalf("location = %v", pos)
	}
	if pos, ok := Location(cat, got["b/parser TestParse/valid"]); !ok || pos.Line != 5 {
		t.Fatalf("declaration fallback = %v %v", pos, ok)
	}
	if s := Summarize(first.Results); s.Failed != 1 || s.Skipped != 1 || len(s.PackageErrors) != 0 {
		t.Fatalf("summary = %+v", s)
	}

	rerun, notes := RerunFailed(cat, first)
	if len(rerun) != 1 || rerun[0].ModuleDir != modB || rerun[0].Run != "^TestParse$/^bad[+]input$" || len(notes) != 0 {
		t.Fatalf("rerun = %+v %v", rerun, notes)
	}
	second := runAll(t, &r, cat, rerun)
	got = byName(second.Results)
	if _, ran := got["b/parser TestParse/valid"]; ran || got["b/parser TestParse/bad+input"].Status != StatusFailed ||
		got["b/parser TestParseOther"].Status != "" || second.Spec.ID <= first.Spec.ID || len(second.Missing) != 0 {
		t.Fatalf("rerun results = %+v", got)
	}

	// A compile error, then the fix.
	src := filepath.Join(modB, "parser", "parse_test.go")
	write := func(body string) {
		if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Replace(parseTest, "BODY", "missing()", 1))
	third := runAll(t, &r, cat, rerun)
	s := Summarize(third.Results)
	if s.Failed != 0 || len(s.PackageErrors) != 1 || !s.PackageErrors[0].Build || third.Spec.SourceRevision == second.Spec.SourceRevision {
		t.Fatalf("build failure summary = %+v", s)
	}
	if pos, ok := Location(cat, byName(third.Results)["b/parser "]); !ok || pos.File != src || pos.Line != 7 || pos.Column == 0 {
		t.Fatalf("build location = %v", pos)
	}
	again, notes := RerunFailed(cat, third)
	if len(again) != 1 || again[0].Run != rerun[0].Run || len(notes) != 1 || !strings.Contains(notes[0], "failed to build") {
		t.Fatalf("rerun after build failure = %+v %v", again, notes)
	}
	write(strings.Replace(parseTest, "BODY", "", 1))
	fixed := runAll(t, &r, discover(), again)
	if s := Summarize(fixed.Results); s.Failed != 0 || s.Passed != 1 || len(s.PackageErrors) != 0 {
		t.Fatalf("fixed = %+v", byName(fixed.Results))
	}
	if left, _ := RerunFailed(cat, fixed); len(left) != 0 {
		t.Fatalf("failure not cleared: %+v", left)
	}

	// Renamed: a removed parent is explained, a removed subtest is reported.
	write(strings.ReplaceAll(strings.Replace(parseTest, "BODY", "", 1), "func TestParse(", "func TestRead("))
	gone, notes := RerunFailed(discover(), first)
	if len(gone) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "removed or renamed") {
		t.Fatalf("removed = %+v %v", gone, notes)
	}
	missing := runAll(t, &r, discover(), plan(t, discover(), ScopeTest, Selection{IDs: []ID{id("b/parser", "TestRead/gone")}}))
	if len(missing.Missing) != 1 {
		t.Fatalf("missing = %+v", missing.Missing)
	}

	// Exact filters for awkward names, without cross combinations.
	names := []string{"TestS/a[b]", "TestS/x|y", "TestS/p(q", "TestS/^$.*", `TestS/back\sl`, "TestS/two_words", "TestS/l1/l2", "TestT/ab"}
	var ids []ID
	for _, n := range names {
		ids = append(ids, id("b/special", n))
	}
	exact := runAll(t, &r, cat, plan(t, cat, ScopeTest, Selection{IDs: ids}))
	var ran []string
	for _, res := range counted(exact.Results) {
		ran = append(ran, res.ID.Name)
	}
	slices.Sort(ran)
	slices.Sort(names)
	if !slices.Equal(ran, names) || len(exact.Missing) != 0 {
		t.Fatalf("ran %q\nwant %q\nrun=%s", ran, names, exact.Spec.Targets[0].Run)
	}

	// Benchmarks and fuzz seeds.
	mixed := runAll(t, &r, cat, plan(t, cat, ScopeTest, Selection{IDs: []ID{id("b/skip", "BenchmarkSum"), id("b/fuzz", "FuzzIt")}}))
	got = byName(mixed.Results)
	if got["b/skip BenchmarkSum"].Status != StatusPassed || got["b/fuzz FuzzIt"].Status != StatusPassed ||
		got["b/skip TestLater"].Status != "" || len(mixed.Missing) != 0 {
		t.Fatalf("mixed = %+v missing %v", got, mixed.Missing)
	}
}

func TestPlanScopes(t *testing.T) {
	cat := Catalog{Modules: []Module{
		{Root: "/r", Dir: "/r/m", Path: "m", Packages: []Package{{ImportPath: "m", Dir: "/r/m"}, {ImportPath: "m/a/b", Dir: "/r/m/a/b"}}},
		{Root: "/r", Dir: "/r/m/a/n", Path: "n", Packages: []Package{{ImportPath: "n", Dir: "/r/m/a/n"}}},
		{Root: "/s", Dir: "/s", Path: "s"},
	}}
	for _, c := range []struct {
		scope Scope
		sel   Selection
		want  string
	}{
		{ScopePackage, Selection{IDs: []ID{{Module: "/r/m", Package: "m"}, {Module: "/r/m", Package: "m/a/b"}}}, "/r/m . ./a/b"},
		{ScopeFolder, Selection{Dir: "/r/m/a"}, "/r/m ./a/...;/r/m/a/n ./..."},
		{ScopeModule, Selection{Dir: "/r/m"}, "/r/m ./..."},
		{ScopeRoot, Selection{Dir: "/r"}, "/r/m ./...;/r/m/a/n ./..."},
		{ScopeWorkspace, Selection{}, "/r/m ./...;/r/m/a/n ./..."}, // /s has no packages
	} {
		var got []string
		for _, target := range plan(t, cat, c.scope, c.sel) {
			got = append(got, target.ModuleDir+" "+strings.Join(target.Patterns, " "))
		}
		if s := strings.Join(got, ";"); s != c.want {
			t.Errorf("%s = %q, want %q", c.scope, s, c.want)
		}
	}
	if _, err := PlanTargets(cat, ScopeModule, Selection{Dir: "/gone"}); err == nil {
		t.Error("empty scope planned")
	}
}

func TestArgsFlags(t *testing.T) {
	spec := RunSpec{ID: 3, Tags: "integration", Targets: []Target{{Patterns: []string{"./p"}, Fuzz: "^FuzzX$", CoverProfile: "/c.out"}}}
	got := strings.Join(Args(spec, spec.Targets[0]), " ")
	want := "test -json -p 1 -count=1 -tags integration -fuzz ^FuzzX$ -fuzztime 10s -run ^$ -coverprofile /c.out ./p"
	if got != want {
		t.Errorf("args = %q", got)
	}
	if a := spec.Artifacts(); len(a) != 1 || a[0].RunID != 3 || a[0].Path != "/c.out" {
		t.Errorf("artifacts = %+v", a)
	}
}

func TestRunUnsupportedWithoutToolchain(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var r Runner
	s := runAll(t, &r, Catalog{}, []Target{{ModuleDir: t.TempDir(), Patterns: []string{"./..."}}})
	if !s.Done || s.Unsupported == "" || len(s.Results) != 0 {
		t.Errorf("snapshot = %+v", s)
	}
}

func TestRunPanic(t *testing.T) {
	root := runTree(t, map[string]string{
		"go.mod":    "module boom\n\ngo 1.24\n",
		"b_test.go": "package boom\nimport \"testing\"\nfunc TestFine(t *testing.T) {}\nfunc TestBoom(t *testing.T) {\n\tpanic(\"kaboom\")\n}\n",
	})
	cat := Discover(context.Background(), []string{root}, DiscoverOptions{})
	var r Runner
	s := runAll(t, &r, cat, plan(t, cat, ScopeWorkspace, Selection{}))
	got := byName(s.Results)["boom TestBoom"]
	want := Position{File: filepath.Join(root, "b_test.go"), Line: 5}
	sum := Summarize(s.Results)
	if got.Status != StatusFailed || !strings.Contains(got.Output, "kaboom") || len(got.Failures) == 0 ||
		got.Failures[0] != want || sum.Failed != 1 || sum.Running != 0 || len(sum.PackageErrors) != 0 {
		t.Fatalf("snapshot = %+v, summary = %+v", s, sum)
	}
}
