package coverage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func build(t *testing.T, id uint64, dirs []PackageDir, profile string, targets ...testexplorer.Target) *Report {
	t.Helper()
	snap, err := Capture(context.Background(), dirs)
	if err != nil {
		t.Fatal(err)
	}
	b := NewBuilder(testexplorer.RunSpec{ID: id, Targets: targets}, dirs, snap)
	p, err := Parse([]byte(profile))
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range targets {
		if err := b.Add(target, p); err != nil {
			t.Fatal(err)
		}
	}
	r, err := b.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestParseRejects(t *testing.T) {
	for name, c := range map[string][2]string{
		"empty":        {"", "empty"},
		"no header":    {"a/b.go:1.1,1.2 1 1\n", "header"},
		"bad mode":     {"mode: sum\n", "unsupported mode"},
		"negative":     {"mode: count\na/b.go:1.1,1.2 -1 1\n", "negative"},
		"neg count":    {"mode: count\na/b.go:1.1,1.2 1 -1\n", "negative"},
		"reversed":     {"mode: set\na/b.go:2.1,1.2 1 1\n", "reversed"},
		"reversed col": {"mode: set\na/b.go:1.5,1.2 1 1\n", "reversed"},
		"overflow":     {"mode: count\na/b.go:1.1,1.2 1 99999999999999999999\n", "overflows"},
		"big line":     {"mode: set\na/b.go:4294967296.1,4294967297.2 1 1\n", "overflows"},
		"no newline":   {"mode: set\na/b.go:1.1,1.2 1 1", "truncated"},
		"short":        {"mode: set\na/b.go:1.1,1.2 1\n", "truncated or malformed"},
		"cut range":    {"mode: set\na/b.go:1.1\n", "truncated or malformed"},
		"zero column":  {"mode: set\na/b.go:1.0,1.2 1 1\n", "at least 1"},
		"set count":    {"mode: set\na/b.go:1.1,1.2 1 2\n", "set mode"},
	} {
		if _, err := Parse([]byte(c[0])); err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: got %v, want %q", name, err, c[1])
		}
	}
	for _, mode := range []string{"set", "count", "atomic"} {
		p, err := Parse([]byte("mode: " + mode + "\nC:/x/b.go:1.1,2.1 1 1\n"))
		if err != nil || p.Records[0].File != "C:/x/b.go" {
			t.Errorf("%s: %v", mode, err)
		}
	}
}

const worked = "package demo\n\nfunc F(x int) {\n\tif x > 100 { x = 2000 }\n\t_ = x+12\n}\n"

const workedProfile = `mode: set
example.org/demo/calc.go:3.15,4.12 2 1
example.org/demo/calc.go:4.13,4.25 1 0
example.org/demo/calc.go:5.2,5.10 1 1
`

func demo(root string) ([]PackageDir, testexplorer.Target) {
	return []PackageDir{{Root: root, ModuleDir: root, ImportPath: "example.org/demo", Dir: root, Files: []string{"calc.go"}}},
		testexplorer.Target{Root: root, ModuleDir: root}
}

func TestWorkedProfileAndTwoRoots(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeTree(t, a, map[string]string{"calc.go": worked})
	writeTree(t, b, map[string]string{"calc.go": strings.ReplaceAll(worked, "\n", "\r\n")})
	da, ta := demo(a)
	db, tb := demo(b)
	r := build(t, 1, append(da, db...), workedProfile, ta, tb)
	if len(r.Files) != 2 || len(r.Partial) != 0 {
		t.Fatalf("files %d partial %v", len(r.Files), r.Partial)
	}
	for _, root := range []string{a, b} {
		f := r.File(root, filepath.Join(root, "calc.go"))
		if pct, ok := f.Total.Percent(); !ok || pct != 75 || f.Total != (Ratio{3, 4}) {
			t.Fatalf("total %+v", f.Total)
		}
		var got []State
		for n := 1; n <= 7; n++ {
			got = append(got, f.Line(n).State)
		}
		if want := []State{0, 0, 0, Mixed, Covered, 0, 0}; !slices.Equal(got, want) {
			t.Fatalf("lines %v", got)
		}
		if n := len(f.BlocksOn(4)); n != 2 || f.Line(4).Hits != 1 {
			t.Fatalf("blocks on 4: %d", n)
		}
		// The position is the statement inside the missed block; tab = 4 cells.
		if p, ok := f.NextMissed(1, 0); !ok || p != (Pos{4, 14, 17}) {
			t.Fatalf("missed %+v", p)
		}
	}
	var tr Tracker
	tr.Begin(1)
	tr.Publish(r)
	first, second := r.Files[0], r.Files[1]
	loc, ok := tr.NextMissed(first.Root, first.Path, 4, 14)
	if !ok || loc.Root != second.Root || loc.Path != second.Path {
		t.Fatalf("next %+v", loc)
	}
	if loc, _ = tr.NextMissed(second.Root, second.Path, 4, 14); loc.Root != first.Root {
		t.Fatalf("wrap %+v", loc)
	}
	if loc, _ = tr.PrevMissed(first.Root, first.Path, 4, 14); loc.Root != second.Root {
		t.Fatalf("prev wrap %+v", loc)
	}
	tr.Invalidate(second.Root, second.Path)
	if loc, ok = tr.NextMissed(first.Root, first.Path, 4, 14); !ok || loc.Root != first.Root {
		t.Fatalf("skip stale %+v", loc)
	}
}

func TestColumnsUnicodeTabsAndColumnOne(t *testing.T) {
	root := t.TempDir()
	// The block on line 3 starts after a multibyte identifier; the last block
	// ends at column 1 of line 6, which must stay neutral.
	writeTree(t, root, map[string]string{"calc.go": "package demo\n\n\tvar ñandú = 1; x()\n\n\ty()\nz := 2\n"})
	dirs, target := demo(root)
	line := "\tvar ñandú = 1; "
	col := strconv.Itoa(len(line) + 1)
	r := build(t, 1, dirs, "mode: count\nexample.org/demo/calc.go:3."+col+",3."+strconv.Itoa(len(line)+4)+" 1 0\n"+
		"example.org/demo/calc.go:5.2,6.1 1 7\n", target)
	f := r.Files[0]
	want := Pos{3, 16, 19} // runes, not the 19th byte
	if got := f.Blocks[0].Start; got != want {
		t.Fatalf("start %+v", got)
	}
	if f.Line(5) != (Line{Covered, 7}) || f.Line(6) != (Line{}) || len(f.BlocksOn(6)) != 0 || f.Line(4) != (Line{}) {
		t.Fatalf("line5 %+v line6 %+v", f.Line(5), f.Line(6))
	}
}

func TestMergeAndRefusals(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"calc.go": worked})
	dirs, target := demo(root)
	add := func(b *Builder, text string) error {
		p, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return b.Add(target, p)
	}
	snap, _ := Capture(context.Background(), dirs)
	const rec = "example.org/demo/calc.go:5.2,5.10 1 "
	b := NewBuilder(testexplorer.RunSpec{}, dirs, snap)
	for _, s := range []string{"mode: count\n" + rec + "2\n", "mode: atomic\n" + rec + "3\n"} {
		if err := add(b, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := add(b, "mode: set\n"+rec+"1\n"); err == nil {
		t.Fatal("set merged with count")
	}
	if err := add(b, "mode: count\nexample.org/demo/calc.go:5.2,5.10 2 1\n"); err == nil {
		t.Fatal("statement mismatch merged")
	}
	r, err := b.Report(context.Background())
	if err != nil || r.Total != (Ratio{1, 1}) || r.Files[0].Blocks[0].Count != 5 {
		t.Fatalf("%v %+v", err, r)
	}
	b = NewBuilder(testexplorer.RunSpec{}, dirs, snap)
	for _, s := range []string{"mode: set\n" + rec + "0\n", "mode: set\n" + rec + "1\n", "mode: set\n" + rec + "0\n"} {
		if err := add(b, s); err != nil {
			t.Fatal(err)
		}
	}
	if r, err = b.Report(context.Background()); err != nil || r.Total != (Ratio{1, 1}) {
		t.Fatalf("set union %v %+v", err, r)
	}
	if err := add(b, "mode: set\nexample.org/demo/calc.go:5.4,5.9 1 1\n"); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Report(context.Background()); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("overlap: %v", err)
	}
}

func TestUnresolvedAndStaleSource(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret.go")
	writeTree(t, root, map[string]string{"calc.go": worked})
	writeTree(t, filepath.Dir(secret), map[string]string{"secret.go": "package s\n"})
	dirs, target := demo(root)
	r := build(t, 1, dirs, "mode: set\n"+secret+":1.1,1.5 1 1\n"+
		"example.org/demo/../x.go:1.1,1.5 1 1\nexample.org/demo/other.go:1.1,1.5 1 1\n"+
		"example.org/demo/calc.go:90.1,91.5 1 1\n", target)
	if len(r.Files) != 0 || len(r.Unresolved) != 4 || len(r.Partial) != 1 {
		t.Fatalf("%+v", r)
	}
	if _, ok := r.Total.Percent(); ok {
		t.Fatal("no data shown as a percentage")
	}
	// Changed during the run.
	snap, _ := Capture(context.Background(), dirs)
	writeTree(t, root, map[string]string{"calc.go": worked + "// edited\n"})
	b := NewBuilder(testexplorer.RunSpec{}, dirs, snap)
	p, _ := Parse([]byte(workedProfile))
	if err := b.Add(target, p); err != nil {
		t.Fatal(err)
	}
	r, err := b.Report(context.Background())
	if err != nil || len(r.Files) != 0 || !strings.Contains(r.Unresolved[0].Reason, "changed") {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestWindowsPathsAndAmbiguity(t *testing.T) {
	b := NewBuilder(testexplorer.RunSpec{}, []PackageDir{
		{Root: `C:\w`, ModuleDir: `C:\w`, ImportPath: "m/p", Dir: `C:\w\p`, Files: []string{"a.go"}},
		{Root: "r", ModuleDir: "r/1", ImportPath: "m/p", Dir: "r/1/p", Files: []string{"a.go"}},
		{Root: "r", ModuleDir: "r/2", ImportPath: "m/p", Dir: "r/2/p", Files: []string{"a.go"}},
	}, nil)
	if _, path, _ := b.resolve(testexplorer.Target{Root: `C:\w`, ModuleDir: `C:\w`}, "m/p/a.go"); path != `C:\w\p\a.go` {
		t.Fatal(path)
	}
	if _, path, _ := b.resolve(testexplorer.Target{Root: "r", ModuleDir: "r/2"}, "m/p/a.go"); path != "r/2/p/a.go" {
		t.Fatal(path)
	}
	if _, path, reason := b.resolve(testexplorer.Target{Root: "r", ModuleDir: "r"}, "m/p/a.go"); path != "" || !strings.Contains(reason, "more than one") {
		t.Fatal(path, reason)
	}
}

func TestTrackerOrderingAndStaleness(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"calc.go": worked})
	dirs, target := demo(root)
	path := filepath.Join(root, "calc.go")
	one, two, three := build(t, 1, dirs, workedProfile, target), build(t, 2, dirs, workedProfile, target), build(t, 3, dirs, workedProfile, target)
	var tr Tracker
	tr.Begin(1)
	if !tr.Publish(one) || tr.LastComplete() != one {
		t.Fatal("publish")
	}
	tr.Begin(2)
	tr.Begin(3)
	if tr.Publish(two) || tr.Latest() != one {
		t.Fatal("older worker replaced")
	}
	tr.Cancel(3)
	if tr.Publish(three) || tr.Latest() != one {
		t.Fatal("canceled run published")
	}
	tr.Begin(4)
	partial := *two
	partial.RunID, partial.Partial = 4, []string{"a test failed"}
	if !tr.Publish(&partial) || tr.Latest() != &partial || tr.LastComplete() != one {
		t.Fatal("partial replaced the complete report")
	}
	if tr.Stale() {
		t.Fatal("fresh is stale")
	}
	tr.Invalidate(root, path)
	if _, stale := tr.File(root, path); !stale || !tr.Stale() {
		t.Fatal("dirty edit kept")
	}
	if tr.Check(root, path, []byte(strings.ReplaceAll(worked, "\n", "\r\n"))) {
		t.Fatal("matching content not reused")
	}
	if !tr.Check(root, path, []byte("package demo\n")) || !tr.Check(root, path, nil) {
		t.Fatal("changed or moved content reused")
	}
	tr.Check(root, path, []byte(worked))
	tr.InvalidateRoot(root)
	if _, stale := tr.File(root, path); !stale {
		t.Fatal("branch change")
	}
	tr.Clear()
	if tr.Latest() != nil || tr.Publish(&partial) {
		t.Fatal("clear")
	}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	base, root := t.TempDir(), t.TempDir()
	old := time.Now().Add(-time.Hour)
	stale := filepath.Join(base, dirPrefix+"dead")
	writeTree(t, stale, map[string]string{profileName: "x"})
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("stale directory kept")
	}
	a, err := s.Allocate(ctx, 7, root, root)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Allocate(ctx, 7, root, root)
	if a.Path == b.Path || !within(a.Path, base) {
		t.Fatal(a.Path, b.Path)
	}
	if info, _ := os.Stat(filepath.Dir(a.Path)); info.Mode().Perm() != 0o700 {
		t.Fatal(info.Mode())
	}
	if _, err := a.Read(ctx); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	// A live directory survives cleanup however old it is.
	if err := os.Chtimes(filepath.Dir(a.Path), old, old); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Path, []byte("mode: set\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Read(ctx); err != nil || string(got) != "mode: set\n" {
		t.Fatal(string(got), err)
	}
	for _, x := range []*Artifact{a, a, b} {
		if err := x.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if left, _ := os.ReadDir(base); len(left) != 0 {
		t.Fatal(left)
	}
	inside, err := NewStore(filepath.Join(root, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := inside.Allocate(ctx, 8, root, root)
	if err != nil || within(c.Path, root) {
		t.Fatal("artifact inside the checkout", err)
	}
	_ = c.Close()
}

// A real module with a go.work sibling, a replaced module, a nested package
// without tests, compared with go tool cover.
func TestRealModuleAgainstCoverFunc(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.work":       "go 1.22\n\nuse (\n\t./app\n\t./lib\n)\n",
		"lib/go.mod":    "module example.org/lib\n\ngo 1.22\n",
		"lib/lib.go":    "package lib\n\nfunc Double(n int) int {\n\tif n == 0 {\n\t\treturn 0\n\t}\n\treturn 2 * n\n}\n",
		"app/go.mod":    "module example.org/app\n\ngo 1.22\n",
		"app/bare/b.go": "package bare\n\nfunc Unused() int { return 1 }\n",
		"app/calc.go": `package app

import "example.org/lib"

// Grade classifies n.
func Grade(n int) string {
	ñandú := func(v int) bool { return v > 0 }
	switch {
	case !ñandú(n):
		return "none"
	case n > 100:
		// never tested

		return ` + "`big\n\nraw`" + `
	default:
	}
	for i := 0; i < n; i++ {
		if i > 3 { break } else if i == 99 {
			panic("x")
		}
	}
	return "ok" + string(rune(lib.Double(n)))
}

func Never() {
	println("never")
}
`,
		"app/calc_test.go": "package app\n\nimport \"testing\"\n\nfunc TestGrade(t *testing.T) { Grade(5); Grade(-1) }\nfunc TestFail(t *testing.T) { t.Fail() }\n",
	})
	moduleDir := filepath.Join(root, "app")
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	art, err := store.Allocate(ctx, 1, root, moduleDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = art.Close() }()
	patterns := []string{"./...", "example.org/lib"}
	dirs, err := ListPackages(ctx, root, moduleDir, patterns, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := Capture(ctx, dirs)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-p", "1", "-coverprofile="+art.Path, "-coverpkg=./...,example.org/lib", "./...")
	cmd.Dir = moduleDir
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected the failing test: %s", out)
	}
	data, err := art.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	target := testexplorer.Target{Root: root, ModuleDir: moduleDir, Patterns: []string{"./..."}}
	b := NewBuilder(testexplorer.RunSpec{ID: 1, Targets: []testexplorer.Target{target, target}}, dirs, snap)
	b.MarkPartial("tests failed")
	// The same target twice must not count statements twice.
	for range 2 {
		if err := b.Add(target, p); err != nil {
			t.Fatal(err)
		}
	}
	r, err := b.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unresolved) != 0 || len(r.Files) != 3 || len(r.Partial) != 1 {
		t.Fatalf("unresolved %v files %d", r.Unresolved, len(r.Files))
	}
	compare := func(name string, records []string, got Ratio) {
		t.Helper()
		file := filepath.Join(t.TempDir(), "p.out")
		if err := os.WriteFile(file, []byte("mode: "+string(p.Mode)+"\n"+strings.Join(records, "")), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "tool", "cover", "-func="+file)
		cmd.Dir = moduleDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s", out)
		}
		fields := strings.Fields(string(out))
		pct, _ := got.Percent()
		if want := fields[len(fields)-1]; want != strconv.FormatFloat(pct, 'f', 1, 64)+"%" {
			t.Fatalf("%s: ours %v (%.1f%%), go tool cover %s", name, got, pct, want)
		}
		t.Logf("%s: %d/%d = %s", name, got.Covered, got.Total, fields[len(fields)-1])
	}
	all := strings.SplitAfter(string(data), "\n")[1:]
	compare("total", all, r.Total)
	for _, f := range r.Files {
		name := f.ImportPath + "/" + filepath.Base(f.Path) + ":"
		compare(name, slices.DeleteFunc(slices.Clone(all), func(s string) bool { return !strings.HasPrefix(s, name) }), f.Total)
	}
	calc := r.File(root, filepath.Join(moduleDir, "calc.go"))
	text, _ := os.ReadFile(calc.Path)
	for i, line := range strings.Split(string(text), "\n") {
		trim := strings.TrimSpace(line)
		if (trim == "" && !strings.Contains(string(text), "`big")) || strings.HasPrefix(trim, "//") || trim == "}" {
			if s := calc.Line(i + 1).State; s != NotInstrumented {
				t.Errorf("line %d %q is %d", i+1, line, s)
			}
		}
	}
}

// Without tests go test still writes a profile; a build failure writes none.
func TestNoTests(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"go.mod": "module example.org/demo\n\ngo 1.22\n", "calc.go": worked})
	out := filepath.Join(t.TempDir(), "c.out")
	cmd := exec.Command("go", "test", "-p", "1", "-coverprofile="+out, "./...")
	cmd.Dir = root
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s", msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := ListPackages(context.Background(), root, root, []string{"./..."}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := build(t, 1, dirs, string(data), testexplorer.Target{Root: root, ModuleDir: root})
	if pct, ok := r.Total.Percent(); ok && pct != 0 {
		t.Fatalf("%+v", r.Total)
	}
	t.Logf("no tests: %q -> %+v", data, r.Total)
}

func TestReplacedAndNestedModules(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"app/go.mod":        "module example.org/app\n\ngo 1.22\n\nrequire example.org/dep v0.0.0\n\nreplace example.org/dep => ../dep\n",
		"app/a.go":          "package app\n\nimport _ \"example.org/dep\"\n",
		"app/nested/go.mod": "module example.org/app/nested\n\ngo 1.22\n",
		"app/nested/a.go":   "package nested\n",
		"dep/go.mod":        "module example.org/dep\n\ngo 1.22\n",
		"dep/a.go":          "package dep\n",
	})
	list := func(module string, patterns ...string) map[string]string {
		dirs, err := ListPackages(context.Background(), root, filepath.Join(root, module), patterns, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, d := range dirs {
			m[d.ImportPath] = d.Dir
		}
		return m
	}
	got := list("app", "./...", "example.org/dep")
	if len(got) != 2 || got["example.org/dep"] != filepath.Join(root, "dep") {
		t.Fatal(got)
	}
	if got = list("app/nested", "./..."); got["example.org/app/nested"] != filepath.Join(root, "app", "nested") {
		t.Fatal(got)
	}
}

// The host commands are plain sh, cat and rm, so a local directory runs them.
func TestHostCommands(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	old := filepath.Join(tmp, dirPrefix+"old")
	writeTree(t, old, map[string]string{profileName: "x"})
	past := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	a, err := allocateRemote(ctx, 3, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("stale host directory kept")
	}
	if _, err := a.Read(ctx); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.Path, []byte("mode: set\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Read(ctx); err != nil || string(got) != "mode: set\n" {
		t.Fatal(string(got), err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatal(left)
	}
}
