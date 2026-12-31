package testexplorer

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Selection says what a run action points at. Test and package scopes use
// IDs; folder, module and root scopes use Dir; workspace scope uses neither.
type Selection struct {
	IDs []ID
	Dir string
}

type pkgKey struct{ module, pkg string }

func findPackage(c Catalog, k pkgKey) (Module, Package, bool) {
	for _, m := range c.Modules {
		if m.Dir != k.module {
			continue
		}
		for _, p := range m.Packages {
			if p.ImportPath == k.pkg {
				return m, p, true
			}
		}
	}
	return Module{}, Package{}, false
}

// within returns dir relative to base when dir is base or below it.
func within(base, dir string) (string, bool) {
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func relPattern(rel string) string {
	if rel == "." {
		return "."
	}
	return "./" + rel
}

func moduleTarget(m Module, patterns ...string) Target {
	return Target{Root: m.Root, ModuleDir: m.Dir, ModulePath: m.Path, Patterns: patterns, NoWorkspace: m.Work != "" && !m.InWork}
}

// PlanTargets turns a scope into go test invocations, one per package for
// named tests so that filters never combine across packages.
func PlanTargets(c Catalog, scope Scope, sel Selection) ([]Target, error) {
	var out []Target
	switch scope {
	case ScopeTest:
		return planTests(c, sel.IDs)
	case ScopePackage:
		for _, id := range sel.IDs {
			m, p, ok := findPackage(c, pkgKey{id.Module, id.Package})
			if !ok {
				return nil, fmt.Errorf("testexplorer: package %s is no longer present", id.Package)
			}
			rel, ok := within(m.Dir, p.Dir)
			if !ok {
				return nil, fmt.Errorf("testexplorer: package %s is outside its module", id.Package)
			}
			i := slices.IndexFunc(out, func(t Target) bool { return t.ModuleDir == m.Dir })
			if i < 0 {
				out = append(out, moduleTarget(m, relPattern(rel)))
			} else if !slices.Contains(out[i].Patterns, relPattern(rel)) {
				out[i].Patterns = append(out[i].Patterns, relPattern(rel))
			}
		}
	case ScopeFolder:
		for _, m := range c.Modules {
			if rel, ok := within(m.Dir, sel.Dir); ok {
				hasPackage := slices.ContainsFunc(m.Packages, func(p Package) bool {
					_, in := within(sel.Dir, p.Dir)
					return in
				})
				if !hasPackage {
					continue
				}
				if rel == "." {
					out = append(out, moduleTarget(m, "./..."))
				} else {
					out = append(out, moduleTarget(m, "./"+rel+"/..."))
				}
			} else if _, ok := within(sel.Dir, m.Dir); ok {
				out = append(out, moduleTarget(m, "./..."))
			}
		}
	case ScopeModule, ScopeRoot, ScopeWorkspace:
		for _, m := range c.Modules {
			selected := scope == ScopeWorkspace || (scope == ScopeModule && m.Dir == sel.Dir) || (scope == ScopeRoot && m.Root == sel.Dir)
			// go reports an error for a module with no packages at all.
			if selected && len(m.Packages) > 0 {
				out = append(out, moduleTarget(m, "./..."))
			}
		}
	default:
		return nil, fmt.Errorf("testexplorer: unknown scope %q", scope)
	}
	if len(out) == 0 {
		return nil, errors.New("testexplorer: nothing to run in this scope")
	}
	return out, nil
}

// covered reports whether an ancestor of name is in names.
func covered(name string, names []string) bool {
	for i := range name {
		if name[i] == '/' && slices.Contains(names, name[:i]) {
			return true
		}
	}
	return false
}

func planTests(c Catalog, ids []ID) ([]Target, error) {
	var order []pkgKey
	groups := map[pkgKey][]ID{}
	for _, id := range ids {
		if id.Name == "" {
			return nil, errors.New("testexplorer: test scope needs a test name")
		}
		k := pkgKey{id.Module, id.Package}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], id)
	}
	var out []Target
	for _, k := range order {
		m, p, ok := findPackage(c, k)
		if !ok {
			return nil, fmt.Errorf("testexplorer: package %s is no longer present", k.pkg)
		}
		rel, ok := within(m.Dir, p.Dir)
		if !ok {
			return nil, fmt.Errorf("testexplorer: package %s is outside its module", k.pkg)
		}
		t := moduleTarget(m, relPattern(rel))
		var names []string
		for _, id := range groups[k] {
			names = append(names, id.Name)
		}
		var run, bench, parents []string
		fuzz := false
		for _, id := range groups[k] {
			top, _, sub := strings.Cut(id.Name, "/")
			if covered(id.Name, names) || slices.Contains(run, id.Name) || slices.Contains(bench, id.Name) {
				continue
			}
			t.Tests = append(t.Tests, id)
			if strings.HasPrefix(top, "Benchmark") {
				bench = append(bench, id.Name)
			} else {
				run = append(run, id.Name)
			}
			fuzz = fuzz || strings.HasPrefix(top, "Fuzz")
			if sub && !slices.Contains(parents, top) {
				parents = append(parents, top)
			}
		}
		t.Run = pattern(run)
		if len(bench) > 0 {
			t.Bench = pattern(bench)
			if len(run) == 0 {
				t.Run = "^$"
			}
		}
		var notes []string
		if len(parents) > 0 {
			notes = append(notes, "Go also runs the parent "+strings.Join(parents, ", ")+" to reach the selected subtests.")
		}
		if fuzz {
			notes = append(notes, "Fuzz targets run their seed corpus only.")
		}
		t.Note = strings.Join(notes, " ")
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, errors.New("testexplorer: nothing to run in this scope")
	}
	return out, nil
}

// RerunFailed plans a run of what failed in a snapshot. The notes explain what
// was left out or widened. No targets means there is nothing to rerun.
func RerunFailed(c Catalog, s Snapshot) ([]Target, []string) {
	var ids []ID
	var notes []string
	for _, r := range failedLeaves(s.Results) {
		k := pkgKey{r.ID.Module, r.ID.Package}
		_, p, ok := findPackage(c, k)
		top, _, _ := strings.Cut(r.ID.Name, "/")
		known := ok && (len(p.Incomplete) > 0 || slices.ContainsFunc(p.Tests, func(t Test) bool { return t.ID.Name == top }))
		if !known {
			notes = append(notes, fmt.Sprintf("%s in %s was removed or renamed.", r.ID.Name, r.ID.Package))
			continue
		}
		ids = append(ids, r.ID)
	}
	var out []Target
	if len(ids) > 0 {
		planned, err := planTests(c, ids)
		if err != nil {
			notes = append(notes, err.Error())
		}
		out = planned
	}
	for _, r := range packageFailures(s.Results) {
		what := "failed"
		if r.BuildFailed {
			what = "failed to build"
		}
		i := slices.IndexFunc(s.Spec.Targets, func(t Target) bool { return t.ModuleDir == r.ID.Module })
		if i < 0 {
			continue
		}
		t := s.Spec.Targets[i]
		t.CoverProfile = ""
		// A filtered target names one package; keep its filter. Prefer the
		// original target that asked for tests in this package.
		for _, o := range s.Spec.Targets {
			if strings.Join(o.Patterns, " ") == r.ID.Package || slices.ContainsFunc(o.Tests, func(id ID) bool { return id.Module == r.ID.Module && id.Package == r.ID.Package }) {
				t, t.CoverProfile = o, ""
			}
		}
		if m, p, ok := findPackage(c, pkgKey{r.ID.Module, r.ID.Package}); ok {
			if rel, in := within(m.Dir, p.Dir); in {
				t.Patterns = []string{relPattern(rel)}
			}
			notes = append(notes, fmt.Sprintf("Package %s %s; it is run again.", r.ID.Package, what))
		} else {
			notes = append(notes, fmt.Sprintf("Package %s %s and is not listed; the original target %s is run again.", r.ID.Package, what, strings.Join(t.Patterns, " ")))
		}
		if !slices.ContainsFunc(out, func(o Target) bool {
			return o.ModuleDir == t.ModuleDir && o.Run == t.Run && o.Bench == t.Bench && slices.Equal(o.Patterns, t.Patterns)
		}) {
			out = append(out, t)
		}
	}
	return out, notes
}
