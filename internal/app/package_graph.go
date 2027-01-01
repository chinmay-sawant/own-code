package app

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// The import relationships between the packages of one Go module. Only import
// clauses are parsed, off the app loop. Test files are left out: their imports
// are not part of how the packages depend on each other.

const pkgMaxFiles = 5000

type pkgNode struct {
	path    string   // import path
	rel     string   // directory inside the module, "." for its root
	file    string   // absolute file that opening the package shows
	line    int      // line of its package clause
	imports []string // import paths inside the module, sorted
}

type pkgGraph struct {
	module string
	note   string // why the graph is empty or partial
	pkgs   []*pkgNode
}

type pkgLoad struct {
	seq   int
	graph *pkgGraph
}

func (g *pkgGraph) find(importPath string) *pkgNode {
	if g == nil {
		return nil
	}

	for _, p := range g.pkgs {
		if p.path == importPath {
			return p
		}
	}

	return nil
}

// edges lists the importer and imported pairs.
func (g *pkgGraph) edges() (out [][2]string) {
	for _, p := range g.pkgs {
		for _, to := range p.imports {
			out = append(out, [2]string{p.path, to})
		}
	}

	return out
}

// showPackageGraph is the palette command.
func (a *App) showPackageGraph(ctx context.Context) error {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		a.showToast("info", "Package graph", "Open a Go project folder first.")

		return a.navRedraw(ctx)
	}

	// The module is the nearest go.mod above the open file, else the root's.
	var dirs []string

	top := a.lspAbsPath(".")

	if doc := a.activeDocPath(); doc != "" {
		for d := filepath.Dir(a.lspAbsPath(doc)); d != filepath.Dir(d); d = filepath.Dir(d) {
			dirs = append(dirs, d)

			if d == top {
				break
			}
		}
	}

	dirs = append(dirs, top)

	a.openGraph(graphPackages)
	seq, out, page := a.graph.seq, a.graph.loaded, a.page

	go func() {
		out <- pkgLoad{seq, loadPackageGraph(dirs)}

		if page != nil {
			page.WantFrameIn(0)
		}
	}()

	return a.navRedraw(ctx)
}

// pollCodeGraph installs a finished package load.
func (a *App) pollCodeGraph(ctx context.Context) {
	if a.graph.loaded == nil {
		return
	}

	select {
	case res := <-a.graph.loaded:
		if res.seq != a.graph.seq {
			return
		}

		a.graph.pkg = res.graph

		a.refresh()

		if a.page != nil {
			_ = a.page.Redraw(ctx)
		}
	default:
	}
}

// moduleName returns the module path declared in a go.mod, or "".
func moduleName(gomod []byte) string {
	for _, line := range strings.Split(string(gomod), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`)
		}
	}

	return ""
}

// loadPackageGraph reads the module of the first of dirs that has a go.mod.
func loadPackageGraph(dirs []string) *pkgGraph {
	var root, module string

	for _, d := range dirs {
		if data, err := remote.ReadFile(filepath.Join(d, "go.mod")); err == nil {
			if module = moduleName(data); module != "" {
				root = d

				break
			}
		}
	}

	if root == "" {
		return &pkgGraph{module: "this folder", note: "No go.mod with a module line was found."}
	}

	g := &pkgGraph{module: module}
	byRel := map[string]*pkgNode{}
	imports := map[string]map[string]bool{}
	files, tooMany := 0, errors.New("too many files")

	err := remote.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped
		}

		name := d.Name()

		if d.IsDir() {
			if file == root {
				return nil
			}

			if name == "vendor" || name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return fs.SkipDir
			}

			if _, err := remote.Stat(filepath.Join(file, "go.mod")); err == nil {
				return fs.SkipDir // a nested module
			}

			return nil
		}

		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return nil
		}

		if files++; files > pkgMaxFiles {
			return tooMany
		}

		src, err := remote.ReadFileCapped(file, maxEditableBytes)
		if err != nil {
			return nil
		}

		fset := token.NewFileSet()

		// A file with errors still yields its package clause and imports.
		parsed, _ := parser.ParseFile(fset, file, src, parser.ImportsOnly)
		if parsed == nil || parsed.Name == nil || parsed.Name.Name == "" {
			return nil
		}

		rel, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil {
			return nil
		}

		rel = filepath.ToSlash(rel)
		p := byRel[rel]

		if p == nil {
			p = &pkgNode{path: path.Join(module, rel), rel: rel}
			byRel[rel] = p
			imports[p.path] = map[string]bool{}
		}

		// doc.go, else the file named like the package, else the first one.
		if p.file == "" || name == "doc.go" || name == parsed.Name.Name+".go" && filepath.Base(p.file) != "doc.go" {
			p.file, p.line = file, fset.Position(parsed.Package).Line
		}

		for _, spec := range parsed.Imports {
			if to, err := strconv.Unquote(spec.Path.Value); err == nil && (to == module || strings.HasPrefix(to, module+"/")) {
				imports[p.path][to] = true
			}
		}

		return nil
	})

	switch {
	case errors.Is(err, tooMany):
		g.note = fmt.Sprintf("Truncated: only the first %d Go files were read.", pkgMaxFiles)
	case err != nil:
		g.note = "Reading the module failed: " + err.Error()
	case len(byRel) == 0:
		g.note = "No Go packages were found."
	}

	known := map[string]bool{}
	for _, p := range byRel {
		known[p.path] = true
		g.pkgs = append(g.pkgs, p)
	}

	for _, p := range g.pkgs {
		for to := range imports[p.path] {
			if known[to] && to != p.path {
				p.imports = append(p.imports, to)
			}
		}

		slices.Sort(p.imports)
	}

	slices.SortFunc(g.pkgs, func(x, y *pkgNode) int { return strings.Compare(x.path, y.path) })

	return g
}

// packageNodes turns the loaded module into boxes. A package sits one layer
// below the lowest package importing it. total counts every package.
func (a *App) packageNodes() (nodes []graphBox, edges []graphLink, total int) {
	g := a.graph.pkg
	importers, degree := map[string]int{}, map[string]int{}

	for _, e := range g.edges() {
		importers[e[1]]++
		degree[e[0]]++
		degree[e[1]]++
	}

	shown := slices.Clone(g.pkgs)
	slices.SortStableFunc(shown, func(x, y *pkgNode) int { return degree[y.path] - degree[x.path] })
	shown = shown[:min(len(shown), graphMaxNodes)]
	slices.SortFunc(shown, func(x, y *pkgNode) int { return strings.Compare(x.path, y.path) })

	index := map[string]int{}

	for i, p := range shown {
		label := p.rel
		if label == "." {
			label = path.Base(g.module)
		}

		index[p.path] = i
		nodes = append(nodes, graphBox{
			key: p.path, id: p.path, label: label, title: p.path,
			sub:  fmt.Sprintf("imports %d · used by %d", len(p.imports), importers[p.path]),
			more: "◎", moreTitle: "Highlight imports and importers",
			main: p.path == a.graph.selected,
		})
	}

	for i, p := range shown {
		for _, to := range p.imports {
			if j, ok := index[to]; ok {
				edges = append(edges, graphLink{i, j})

				if p.path == a.graph.selected {
					nodes[j].on = true
				}

				if to == a.graph.selected {
					nodes[i].on = true
				}
			}
		}
	}

	// Longest path from the top. Go forbids import cycles; the pass limit
	// only stops broken code from looping.
	for pass := 0; pass < len(nodes); pass++ {
		changed := false

		for _, e := range edges {
			if nodes[e.to].layer <= nodes[e.from].layer {
				nodes[e.to].layer, changed = nodes[e.from].layer+1, true
			}
		}

		if !changed {
			break
		}
	}

	return nodes, edges, len(g.pkgs)
}
