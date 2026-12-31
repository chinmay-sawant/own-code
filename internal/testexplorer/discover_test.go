package testexplorer

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func tempTree(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("GOWORK", "")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, files)
	return dir
}

// listing renders every test as "importpath variant kind name".
func listing(c Catalog) []string {
	var out []string
	for _, m := range c.Modules {
		for _, p := range m.Packages {
			for _, x := range p.Tests {
				out = append(out, x.ID.Package+" "+string(x.ID.Variant)+" "+string(x.Kind)+" "+x.ID.Name)
			}
		}
	}
	slices.Sort(out)
	return out
}

func wantList(t *testing.T, c Catalog, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := listing(c); !slices.Equal(got, want) {
		t.Fatalf("tests:\n got %q\nwant %q\nerrors %q", got, want, c.Errors)
	}
}

func testFile(pkg string, names ...string) string {
	s := "package " + pkg + "\nimport \"testing\"\n"
	for _, n := range names {
		s += "func " + n + "(t *testing.T) {}\n"
	}
	return s
}

func TestDiscoverKindsAndSignatures(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	dir := tempTree(t, map[string]string{
		"go.mod": "module example.com/m // comment\n",
		"a_test.go": `package m
import (
	"fmt"
	"os"
	"testing"
)
var _ = os.WriteFile(` + "`" + marker + "`" + `, nil, 0o644)
func init() { _ = os.WriteFile(` + "`" + marker + "`" + `, nil, 0o644) }
func TestMain(m *testing.M) {}
func TestOne(t *testing.T) { t.Run("sub", func(t *testing.T) {}) }
func Test_two(*testing.T) {}
func Testlower(t *testing.T) {}
func TestBad(t int) {}
func TestGeneric[T any](t *testing.T) {}
func BenchmarkB(b *testing.B) {}
func FuzzF(f *testing.F) {}
func ExampleRuns() {
	fmt.Println("x")
	// Output: x
}
func ExampleUnordered() {
	// Unordered output:
}
func ExampleCompileOnly() {}
type s struct{}
func (s) TestMethod(t *testing.T) {}
`,
		"b_test.go": testFile("m_test", "TestExternal"),
	})
	c := Discover(context.Background(), []string{dir}, DiscoverOptions{})
	wantList(t, c,
		"example.com/m internal test TestOne",
		"example.com/m internal test Test_two",
		"example.com/m internal benchmark BenchmarkB",
		"example.com/m internal fuzz FuzzF",
		"example.com/m internal example ExampleRuns",
		"example.com/m internal example ExampleUnordered",
		"example.com/m external test TestExternal",
	)
	p := c.Modules[0].Packages[0]
	if len(p.Incomplete) != 2 || !strings.Contains(p.Incomplete[0], "wrong signature for TestBad") {
		t.Fatalf("incomplete = %q", p.Incomplete)
	}
	first := p.Tests[0]
	if first.Pos != (Position{File: filepath.Join(dir, "a_test.go"), Line: 10, Column: 6}) || first.Dynamic ||
		first.ID.Root != dir || first.ID.Module != dir {
		t.Fatalf("first = %+v", first)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("discovery executed package code: %v", err)
	}
}

func TestDiscoverConstraintsExclusionsAndBroken(t *testing.T) {
	dir := tempTree(t, map[string]string{
		"go.mod":                 "module m\nignore ./skipme\n",
		"a_test.go":              testFile("m", "TestA"),
		"b_windows_test.go":      testFile("m", "TestWindows"),
		"c_linux_arm64_test.go":  testFile("m", "TestArm"),
		"d_test.go":              "//go:build integration\n\n" + testFile("m", "TestTagged"),
		"_e_test.go":             testFile("m", "TestUnderscoreFile"),
		"vendor/v/v_test.go":     testFile("v", "TestVendor"),
		"testdata/t_test.go":     testFile("t", "TestData"),
		".hidden/h_test.go":      testFile("h", "TestHidden"),
		"_under/u_test.go":       testFile("u", "TestUnder"),
		"skipme/s_test.go":       testFile("s", "TestIgnored"),
		"custom/c_test.go":       testFile("c", "TestCustom"),
		"broken/ok_test.go":      testFile("broken", "TestOK"),
		"broken/x_test.go":       "package broken\nfunc TestHalf(t *testing.T) {\n",
		"helpers/helper_test.go": "package helpers\n",
	})
	opts := DiscoverOptions{GOOS: "linux", GOARCH: "amd64", Exclude: func(d string) bool { return filepath.Base(d) == "custom" }}
	c := Discover(context.Background(), []string{dir}, opts)
	wantList(t, c, "m internal test TestA", "m/broken internal test TestOK", "m/broken internal test TestHalf")
	if len(c.Modules[0].Packages) != 2 || len(c.Modules[0].Packages[1].Incomplete) == 0 {
		t.Fatalf("packages = %+v", c.Modules[0].Packages)
	}
	opts.GOOS, opts.GOARCH, opts.Tags = "windows", "amd64", "other,integration"
	c = Discover(context.Background(), []string{dir}, opts)
	wantList(t, c, "m internal test TestA", "m internal test TestWindows", "m internal test TestTagged",
		"m/broken internal test TestOK", "m/broken internal test TestHalf")
}

func TestDiscoverModulesWorkAndNestedRoots(t *testing.T) {
	dir := tempTree(t, map[string]string{
		"ws/go.work":            "go 1.26\nuse (\n\t./a // first\n\t\"../outside\"\n\t./missing\n)\n",
		"ws/a/go.mod":           "module example.com/a\n",
		"ws/a/a_test.go":        testFile("a", "TestA"),
		"ws/a/sub/s_test.go":    testFile("sub", "TestSub"),
		"ws/a/nested/go.mod":    "module (\n\texample.com/nested\n)\n",
		"ws/a/nested/n_test.go": testFile("nested", "TestNested"),
		"outside/go.mod":        "module example.com/out\n",
		"outside/o_test.go":     testFile("out", "TestOut"),
		"loose/l_test.go":       testFile("loose", "TestLoose"),
	})
	ws := filepath.Join(dir, "ws")
	sub := filepath.Join(ws, "a", "sub") // root inside a module and inside ws
	if err := os.Symlink(ws, filepath.Join(dir, "alias")); err != nil {
		t.Skip(err)
	}
	c := Discover(context.Background(), []string{ws, sub, filepath.Join(dir, "alias"), filepath.Join(dir, "loose")}, DiscoverOptions{})
	wantList(t, c,
		"example.com/a internal test TestA",
		"example.com/a/sub internal test TestSub",
		"example.com/nested internal test TestNested",
		"example.com/out internal test TestOut",
	)
	got := map[string]bool{}
	for _, m := range c.Modules {
		rel, _ := filepath.Rel(dir, m.Dir)
		root, _ := filepath.Rel(dir, m.Root)
		got[filepath.ToSlash(root+" "+rel)] = m.InWork
		if m.Work != filepath.Join(ws, "go.work") && rel != "outside" {
			t.Errorf("%s: work = %q", rel, m.Work)
		}
	}
	want := map[string]bool{"ws ws/a": true, "ws/a/sub ws/a": true, "ws ws/a/nested": false, "ws outside": false}
	for k, v := range want {
		if in, ok := got[k]; !ok || in != v {
			t.Errorf("module %q: present %v InWork %v, want %v (all %v)", k, ok, in, v, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("modules = %v", got)
	}
	errs := strings.Join(c.Errors, "\n")
	if !strings.Contains(errs, "outside any Go module") || !strings.Contains(errs, "use ./missing") {
		t.Errorf("errors = %q", c.Errors)
	}
}

func TestDiscovererRefresh(t *testing.T) {
	dir := tempTree(t, map[string]string{
		"go.mod":        "module m\n",
		"a/a_test.go":   testFile("a", "TestA"),
		"b/b_test.go":   testFile("b", "TestB"),
		"vendor/v/v.go": "package v\n",
	})
	ctx := context.Background()
	d := NewDiscoverer([]string{dir}, DiscoverOptions{})
	refresh := func() Catalog {
		t.Helper()
		c, ok := d.Refresh(ctx)
		if !ok || c.Generation != d.Generation() {
			t.Fatalf("refresh rejected: %v generation %d/%d", ok, c.Generation, d.Generation())
		}
		return c
	}
	path := func(p string) string { return filepath.Join(dir, filepath.FromSlash(p)) }
	first := refresh()
	wantList(t, first, "m/a internal test TestA", "m/b internal test TestB")

	// Only the invalidated package is reread.
	writeTree(t, dir, map[string]string{"a/a_test.go": testFile("a", "TestA2"), "b/b_test.go": testFile("b", "TestB2")})
	if !d.Invalidate(path("a/a_test.go")) || d.Generation() == first.Generation {
		t.Fatal("save did not invalidate")
	}
	wantList(t, refresh(), "m/a internal test TestA2", "m/b internal test TestB")
	wantList(t, first, "m/a internal test TestA", "m/b internal test TestB") // not mutated

	if d.Invalidate(path("README.md")) || !d.Invalidate(path("vendor/v/v.go")) {
		t.Fatal("relevance")
	}
	wantList(t, refresh(), "m/a internal test TestA2", "m/b internal test TestB")

	// New directory, rename and delete.
	writeTree(t, dir, map[string]string{"c/c_test.go": testFile("c", "TestC")})
	d.Invalidate(path("c/c_test.go"))
	wantList(t, refresh(), "m/a internal test TestA2", "m/b internal test TestB2", "m/c internal test TestC")
	if err := os.Rename(path("c"), path("e")); err != nil {
		t.Fatal(err)
	}
	d.Invalidate(path("c"), path("e"))
	wantList(t, refresh(), "m/a internal test TestA2", "m/b internal test TestB2", "m/e internal test TestC")
	if err := os.Remove(path("e/c_test.go")); err != nil {
		t.Fatal(err)
	}
	d.Invalidate(path("e/c_test.go"))
	wantList(t, refresh(), "m/a internal test TestA2", "m/b internal test TestB2")

	// Module file, configuration, root and manual changes rediscover.
	writeTree(t, dir, map[string]string{"go.mod": "module n\n"})
	d.Invalidate(path("go.mod"))
	wantList(t, refresh(), "n/a internal test TestA2", "n/b internal test TestB2")
	d.Configure([]string{path("a")}, DiscoverOptions{})
	wantList(t, refresh(), "n/a internal test TestA2")
	writeTree(t, dir, map[string]string{"a/a_test.go": testFile("a", "TestA3")})
	d.Rediscover()
	wantList(t, refresh(), "n/a internal test TestA3")

	// A change during a pass rejects it, and nothing is lost.
	d.Configure([]string{dir}, DiscoverOptions{Exclude: func(p string) bool {
		if filepath.Base(p) == "b" {
			d.Invalidate(path("a/a_test.go"))
		}
		return false
	}})
	if _, ok := d.Refresh(ctx); ok {
		t.Fatal("stale result accepted")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, ok := d.Refresh(canceled); ok {
		t.Fatal("canceled result accepted")
	}
}

func TestDiscoverOverSSH(t *testing.T) {
	dir := tempTree(t, map[string]string{"go.mod": "module m\n", "p/p_test.go": testFile("p", "TestRemote")})
	previous := remote.DialSSH
	t.Cleanup(func() { remote.CloseAll(); remote.DialSSH = previous })
	remote.DialSSH = func(target string) (*remote.Client, error) {
		cr, sw := io.Pipe()
		sr, cw := io.Pipe()
		go func() {
			_ = remote.Serve(sr, sw)
			_ = sw.Close()
		}()
		cl, err := remote.NewClient(cr, cw, cw.Close)
		if cl != nil {
			cl.SSHTarget = target
		}
		return cl, err
	}
	root := "ssh://discover.invalid" + filepath.ToSlash(dir)
	c := Discover(context.Background(), []string{root}, DiscoverOptions{})
	wantList(t, c, "m/p internal test TestRemote")
	if got := c.Modules[0].Packages[0].Tests[0].Pos.File; got != root+"/p/p_test.go" {
		t.Fatalf("file = %q", got)
	}
}

func TestAffectsDiscovery(t *testing.T) {
	for p, want := range map[string]bool{
		"/w/a_test.go": true, "/w/a.go": true, "go.mod": true, `C:\w\go.work`: true,
		"/w/go.sum": false, "/w/a.md": false, "/w/mygo.mod": false,
	} {
		if AffectsDiscovery(p) != want {
			t.Errorf("AffectsDiscovery(%q) = %v", p, !want)
		}
	}
}
