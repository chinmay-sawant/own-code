package testexplorer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// maxTestFile bounds how much of one source file discovery reads.
const maxTestFile = 4 << 20

// DiscoverOptions selects the build configuration discovery matches files
// against.
type DiscoverOptions struct {
	// Tags are go build tags, separated by commas or spaces.
	Tags string
	// GOOS and GOARCH default to this process's build context, also for ssh
	// roots: set them when the remote platform differs.
	GOOS, GOARCH string
	// Exclude, if set, skips a directory and everything below it.
	Exclude func(dir string) bool
}

func (o DiscoverOptions) context() build.Context {
	c := build.Default
	if o.GOOS != "" && o.GOOS != c.GOOS {
		c.GOOS, c.CgoEnabled = o.GOOS, false
	}
	if o.GOARCH != "" && o.GOARCH != c.GOARCH {
		c.GOARCH, c.CgoEnabled = o.GOARCH, false
	}
	c.BuildTags = strings.FieldsFunc(o.Tags, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	return c
}

// AffectsDiscovery reports whether a change to the file at path can change the
// catalog. Directory renames and deletions are handled by Discoverer.Invalidate.
func AffectsDiscovery(path string) bool {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	return path == "go.mod" || path == "go.work" || strings.HasSuffix(path, ".go")
}

// Discover lists the Go tests below roots by reading and parsing files only; it
// never runs the go tool or any project code. A canceled context yields a
// partial catalog with the context error in Errors.
func Discover(ctx context.Context, roots []string, opts DiscoverOptions) Catalog {
	return scan(ctx, roots, opts).catalog
}

// moduleKey names one Module entry of a catalog.
type moduleKey struct{ root, dir string }

type goModule struct {
	path    string
	ignores []string
	err     string
}

type scanner struct {
	ctx     context.Context
	opts    DiscoverOptions
	build   build.Context
	catalog Catalog

	// dirs maps every walked directory to its module (zero outside modules);
	// skipped holds the excluded directories. Both drive partial refresh.
	dirs    map[string]moduleKey
	skipped map[string]bool

	visited map[string]bool      // canonical directories
	modules map[moduleKey]int    // index into catalog.Modules
	parsed  map[string]*goModule // by module directory
	works   map[string][]string  // go.work file -> member directories
	workAt  map[string]string    // directory -> governing go.work
	pending []struct{ root, work string }
}

func scan(ctx context.Context, roots []string, opts DiscoverOptions) *scanner {
	s := &scanner{
		ctx: ctx, opts: opts, build: opts.context(),
		dirs: map[string]moduleKey{}, skipped: map[string]bool{},
		visited: map[string]bool{}, modules: map[moduleKey]int{},
		parsed: map[string]*goModule{}, works: map[string][]string{}, workAt: map[string]string{},
	}
	type rootDir struct{ dir, real string }
	list := make([]rootDir, 0, len(roots))
	for _, r := range roots {
		dir := cleanDir(r)
		if remote.IsSSHPath(dir) && !remote.IsRemotePath(dir) {
			s.fail("%s: remote host is not reachable; tests not discovered", r)
			continue
		}
		list = append(list, rootDir{dir, realDir(dir)})
	}
	// Deepest first, so a nested root owns its packages and the outer root
	// skips them.
	sort.SliceStable(list, func(i, j int) bool { return len(list[i].real) > len(list[j].real) })
	for _, r := range list {
		// The folder may sit inside a module whose go.mod is above it.
		key := moduleKey{root: r.dir, dir: s.findUp(r.dir, "go.mod")}
		s.walk(r.dir, r.real, key)
	}
	// go.work members may lie outside the folder that lists them.
	for i := 0; i < len(s.pending); i++ {
		p := s.pending[i]
		for _, dir := range s.works[p.work] {
			s.walk(dir, realDir(dir), moduleKey{root: p.root})
		}
	}
	s.finish()
	return s
}

func (s *scanner) fail(format string, args ...any) {
	s.catalog.Errors = append(s.catalog.Errors, fmt.Sprintf(format, args...))
}

// walk visits dir, whose enclosing module (if any) is key.
func (s *scanner) walk(dir, real string, key moduleKey) {
	if s.ctx.Err() != nil || s.visited[real] {
		return
	}
	s.visited[real] = true
	entries, err := remote.ReadDir(dir)
	if err != nil {
		s.fail("%s: %v", dir, err)
		return
	}
	for _, e := range entries {
		switch {
		case e.IsDir():
		case e.Name() == "go.mod":
			key.dir = dir
		case e.Name() == "go.work":
			s.addWork(key.root, joinDir(dir, "go.work"))
		}
	}
	var mod *goModule
	if key.dir == "" {
		s.dirs[dir] = moduleKey{}
		if slices.ContainsFunc(entries, isTestFile) {
			s.fail("%s: test files outside any Go module are not listed", dir)
		}
	} else {
		s.dirs[dir] = key
		mod = s.module(key)
		if pkg, ok := s.scanPackage(key, dir, entries); ok {
			m := &s.catalog.Modules[s.modules[key]]
			m.Packages = append(m.Packages, pkg)
		}
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name, sub := e.Name(), joinDir(dir, e.Name())
		if excludedName(name) || (mod != nil && mod.ignored(relDir(key.dir, sub))) ||
			(s.opts.Exclude != nil && s.opts.Exclude(sub)) {
			s.skipped[sub] = true
			continue
		}
		s.walk(sub, joinDir(real, name), key)
	}
}

// excludedName mirrors what ./... leaves out.
func excludedName(name string) bool {
	return name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

func isTestFile(e fs.DirEntry) bool {
	n := e.Name()
	return !e.IsDir() && strings.HasSuffix(n, "_test.go") && n[0] != '.' && n[0] != '_'
}

// module reads dir's go.mod once and registers the (root, module) entry.
func (s *scanner) module(key moduleKey) *goModule {
	mod := s.parsed[key.dir]
	if mod == nil {
		mod = &goModule{}
		file := joinDir(key.dir, "go.mod")
		data, err := remote.ReadFileCapped(file, maxTestFile)
		if err != nil {
			mod.err = err.Error()
		} else {
			d := directives(data)
			if len(d["module"]) > 0 {
				mod.path = d["module"][0]
			} else {
				mod.err = file + ": no module directive"
			}
			mod.ignores = d["ignore"]
		}
		s.parsed[key.dir] = mod
	}
	if _, ok := s.modules[key]; !ok {
		s.modules[key] = len(s.catalog.Modules)
		s.catalog.Modules = append(s.catalog.Modules, Module{Root: key.root, Dir: key.dir, Path: mod.path, Err: mod.err})
	}
	return mod
}

// ignored applies go.mod ignore directives to a slash path inside the module.
func (m *goModule) ignored(rel string) bool {
	for _, p := range m.ignores {
		if local, ok := strings.CutPrefix(p, "./"); ok {
			if rel == path.Clean(local) {
				return true
			}
		} else if p = path.Clean(p); rel == p || strings.HasSuffix(rel, "/"+p) {
			return true
		}
	}
	return false
}

// directives returns the arguments of go.mod or go.work directives, covering
// both the single line and the parenthesized block form.
func directives(data []byte) map[string][]string {
	out := map[string][]string{}
	block := ""
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "//")
		f := strings.Fields(line)
		verb := block
		switch {
		case len(f) == 0:
			continue
		case block != "" && f[0] == ")":
			block = ""
			continue
		case block == "" && len(f) == 2 && f[1] == "(":
			block = f[0]
			continue
		case block == "":
			verb, f = f[0], f[1:]
		}
		if len(f) > 0 {
			arg := f[0]
			if q, err := strconv.Unquote(arg); err == nil {
				arg = q
			}
			out[verb] = append(out[verb], arg)
		}
	}
	return out
}

func (s *scanner) addWork(root, file string) {
	if os.Getenv("GOWORK") == "off" {
		return
	}
	if _, ok := s.works[file]; ok {
		return
	}
	s.readWork(file)
	s.pending = append(s.pending, struct{ root, work string }{root, file})
}

func (s *scanner) readWork(file string) []string {
	if members, ok := s.works[file]; ok {
		return members
	}
	data, err := remote.ReadFileCapped(file, maxTestFile)
	if err != nil {
		s.fail("%s: %v", file, err)
	}
	members := []string{}
	base := parentDir(file)
	for _, use := range directives(data)["use"] {
		dir := joinDir(base, use)
		if !remote.IsSSHPath(base) && filepath.IsAbs(use) {
			dir = filepath.Clean(use)
		}
		if _, err := remote.Stat(joinDir(dir, "go.mod")); err != nil {
			s.fail("%s: use %s: no go.mod found", file, use)
			continue
		}
		members = append(members, dir)
	}
	s.works[file] = members
	return members
}

// findUp returns the nearest directory at or above dir that holds name.
func (s *scanner) findUp(dir, name string) string {
	for {
		if info, err := remote.Stat(joinDir(dir, name)); err == nil && !info.IsDir() {
			return dir
		}
		up := parentDir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

// finish resolves go.work membership and orders the modules.
func (s *scanner) finish() {
	for i := range s.catalog.Modules {
		m := &s.catalog.Modules[i]
		s.setWork(m)
		sort.Slice(m.Packages, func(a, b int) bool { return m.Packages[a].Dir < m.Packages[b].Dir })
	}
	sort.Slice(s.catalog.Modules, func(i, j int) bool {
		a, b := s.catalog.Modules[i], s.catalog.Modules[j]
		if a.Root != b.Root {
			return a.Root < b.Root
		}
		return a.Dir < b.Dir
	})
	for i, m := range s.catalog.Modules {
		s.modules[moduleKey{m.Root, m.Dir}] = i
	}
	if err := s.ctx.Err(); err != nil {
		s.fail("discovery stopped: %v", err)
	}
}

func (s *scanner) setWork(m *Module) {
	if os.Getenv("GOWORK") == "off" {
		return
	}
	work, ok := s.workAt[m.Dir]
	if !ok {
		if dir := s.findUp(m.Dir, "go.work"); dir != "" {
			work = joinDir(dir, "go.work")
		}
		s.workAt[m.Dir] = work
	}
	if work == "" {
		return
	}
	m.Work = work
	real := realDir(m.Dir)
	m.InWork = slices.ContainsFunc(s.readWork(work), func(d string) bool { return realDir(d) == real })
}

// scanPackage lists the tests of one directory. ok is false when there is
// nothing to show.
func (s *scanner) scanPackage(key moduleKey, dir string, entries []fs.DirEntry) (Package, bool) {
	mod := s.parsed[key.dir]
	if mod.path == "" {
		return Package{}, false
	}
	pkg := Package{Root: key.root, ModuleDir: key.dir, ModulePath: mod.path, ImportPath: mod.path, Dir: dir}
	if rel := relDir(key.dir, dir); rel != "" {
		pkg.ImportPath += "/" + rel
	}
	for _, e := range entries {
		if s.ctx.Err() != nil {
			break
		}
		if isTestFile(e) {
			s.scanFile(&pkg, joinDir(dir, e.Name()), e.Name())
		}
	}
	return pkg, len(pkg.Tests) > 0 || len(pkg.Incomplete) > 0
}

func (s *scanner) scanFile(pkg *Package, file, name string) {
	incomplete := func(err error) { pkg.Incomplete = append(pkg.Incomplete, err.Error()) }
	// Opening a FIFO blocks for good.
	if info, err := os.Stat(file); err == nil && !info.Mode().IsRegular() {
		incomplete(errors.New(file + ": not a regular file"))
		return
	}
	data, err := remote.ReadFileCapped(file, maxTestFile+1)
	if err != nil {
		incomplete(err)
		return
	}
	if len(data) > maxTestFile {
		incomplete(errors.New(file + ": file is too large to parse"))
		return
	}
	ctxt := s.build
	ctxt.JoinPath = func(...string) string { return file }
	ctxt.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
	match, err := ctxt.MatchFile(pkg.Dir, name)
	if err != nil {
		incomplete(fmt.Errorf("%s: %w", file, err))
	} else if !match {
		return
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, data, parser.ParseComments)
	if err != nil {
		incomplete(err) // keep whatever the parser recovered
	}
	if f == nil {
		return
	}
	variant := VariantInternal
	if f.Name != nil && strings.HasSuffix(f.Name.Name, "_test") {
		variant = VariantExternal
	}
	add := func(kind Kind, decl *ast.FuncDecl) {
		p := fset.Position(decl.Name.Pos())
		pkg.Tests = append(pkg.Tests, Test{
			ID:   ID{Root: pkg.Root, Module: pkg.ModuleDir, Package: pkg.ImportPath, Variant: variant, Name: decl.Name.Name},
			Kind: kind,
			Pos:  Position{File: file, Line: p.Line, Column: p.Column},
		})
	}
	runnable := map[string]bool{}
	for _, ex := range doc.Examples(f) {
		if ex.Output != "" || ex.EmptyOutput {
			runnable["Example"+ex.Name] = true
		}
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		n := fn.Name.Name
		if runnable[n] {
			add(KindExample, fn)
			continue
		}
		var kind Kind
		var param string
		switch {
		case n == "TestMain" && hasParam(fn, "M"):
			continue
		case isTestName(n, "Test"):
			kind, param = KindTest, "T"
		case isTestName(n, "Benchmark"):
			kind, param = KindBenchmark, "B"
		case isTestName(n, "Fuzz"):
			kind, param = KindFuzz, "F"
		default:
			continue
		}
		if !hasParam(fn, param) {
			incomplete(fmt.Errorf("%s: wrong signature for %s, must be func(*testing.%s)", fset.Position(fn.Pos()), n, param))
			continue
		}
		add(kind, fn)
	}
}

// isTestName follows cmd/go: TestX and Test_x count, Testx does not.
func isTestName(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok || rest == "" {
		return ok
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return !unicode.IsLower(r)
}

// hasParam reports whether fn is func(x *T) or func(x *pkg.T) with no results
// or type parameters, the check cmd/go applies.
func hasParam(fn *ast.FuncDecl, typ string) bool {
	t := fn.Type
	if t.TypeParams != nil || (t.Results != nil && len(t.Results.List) > 0) ||
		t.Params == nil || len(t.Params.List) != 1 || len(t.Params.List[0].Names) > 1 {
		return false
	}
	star, ok := t.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch x := star.X.(type) {
	case *ast.Ident:
		return x.Name == typ
	case *ast.SelectorExpr:
		return x.Sel.Name == typ
	}
	return false
}

// The path helpers below keep ssh://host intact, which package filepath would
// collapse to ssh:/host.

func cleanDir(p string) string {
	if target, sub, ok := remote.ParseSSHPath(p); ok {
		return "ssh://" + target + sub
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

func joinDir(dir, elem string) string {
	if target, sub, ok := remote.ParseSSHPath(dir); ok {
		return "ssh://" + target + path.Join(sub, filepath.ToSlash(elem))
	}
	return filepath.Join(dir, elem)
}

func parentDir(p string) string {
	if target, sub, ok := remote.ParseSSHPath(p); ok {
		return "ssh://" + target + path.Dir(sub)
	}
	return filepath.Dir(p)
}

// relDir is the slash path of dir below base, empty for base itself.
func relDir(base, dir string) string {
	return strings.Trim(filepath.ToSlash(strings.TrimPrefix(dir, base)), "/")
}

// realDir identifies a local directory across symlinks and spellings.
func realDir(dir string) string {
	if remote.IsSSHPath(dir) || remote.IsRemotePath(dir) {
		return dir
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}
