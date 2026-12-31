package testexplorer

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// Discoverer keeps a catalog current. Invalidate, Rediscover and Configure only
// record changes and are cheap enough for the UI goroutine; Refresh does the
// I/O. Debouncing is the caller's job: invalidate on every event and call
// Refresh once the burst is over. Every change advances the generation, so a
// Refresh that started earlier is rejected and its work is redone by the next
// one.
type Discoverer struct {
	refresh sync.Mutex // serializes Refresh

	mu      sync.Mutex
	roots   []string
	opts    DiscoverOptions
	gen     uint64
	full    bool
	changed map[string]bool
	last    *scanner // nil until the first accepted pass; never mutated
}

// NewDiscoverer returns a Discoverer whose first Refresh discovers everything.
func NewDiscoverer(roots []string, opts DiscoverOptions) *Discoverer {
	d := &Discoverer{}
	d.Configure(roots, opts)
	return d
}

// Configure replaces the workspace folders and build configuration.
func (d *Discoverer) Configure(roots []string, opts DiscoverOptions) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.roots, d.opts = slices.Clone(roots), opts
	d.gen, d.full = d.gen+1, true
}

// Rediscover makes the next Refresh read everything again.
func (d *Discoverer) Rediscover() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gen, d.full = d.gen+1, true
}

// Invalidate records saved, created, renamed or deleted paths (both names of a
// rename), absolute and spelled like the roots. It reports whether a Refresh is
// now worthwhile.
func (d *Discoverer) Invalidate(paths ...string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	relevant := false
	for _, p := range paths {
		p = cleanDir(p)
		// A path without an extension may be a directory that was created,
		// renamed or deleted.
		if !AffectsDiscovery(p) && filepath.Ext(p) != "" && !d.knownDir(p) {
			continue
		}
		if d.changed == nil {
			d.changed = map[string]bool{}
		}
		d.changed[p] = true
		relevant = true
	}
	if relevant {
		d.gen++
	}
	return relevant
}

func (d *Discoverer) knownDir(p string) bool {
	if d.last == nil {
		return false
	}
	_, ok := d.last.dirs[p]
	return ok
}

// Generation is the generation a catalog must carry to be current.
func (d *Discoverer) Generation() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.gen
}

// Refresh brings the catalog up to date, rereading only the changed packages
// when it can. ok is false, and the catalog must be discarded, when ctx was
// canceled or another change arrived meanwhile. The returned catalog is shared:
// treat it as read only.
func (d *Discoverer) Refresh(ctx context.Context) (catalog Catalog, ok bool) {
	d.refresh.Lock()
	defer d.refresh.Unlock()

	d.mu.Lock()
	gen, full, last, roots, opts := d.gen, d.full, d.last, d.roots, d.opts
	changed := make([]string, 0, len(d.changed))
	for p := range d.changed {
		changed = append(changed, p)
	}
	d.mu.Unlock()

	var next *scanner
	if !full && last != nil {
		next = last.update(ctx, changed)
	}
	if next == nil {
		next = scan(ctx, roots, opts)
	}
	next.catalog.Generation = gen

	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil || d.gen != gen {
		return next.catalog, false
	}
	d.last, d.full, d.changed = next, false, nil
	return next.catalog, true
}

// update returns a copy of s with the packages holding changed files reread, or
// nil when only a full pass is safe.
func (s *scanner) update(ctx context.Context, changed []string) *scanner {
	dirs := map[string]bool{}
	for _, p := range changed {
		if s.isSkipped(p) {
			continue
		}
		switch base := baseName(p); {
		case base == "go.mod" || base == "go.work":
			return nil
		case strings.HasSuffix(base, ".go"):
			dir := parentDir(p)
			if _, ok := s.dirs[dir]; ok {
				dirs[dir] = true
			} else if s.related(dir) {
				return nil // a new directory
			}
		default:
			if _, ok := s.dirs[p]; ok {
				return nil // a directory was renamed or deleted
			}
			if info, err := remote.Stat(p); err == nil && info.IsDir() && s.related(p) {
				return nil // a directory appeared
			}
		}
	}

	next := *s
	next.ctx = ctx
	next.catalog.Modules = slices.Clone(s.catalog.Modules)
	next.catalog.Errors = slices.Clone(s.catalog.Errors)
	for dir := range dirs {
		key := s.dirs[dir]
		entries, err := remote.ReadDir(dir)
		if err != nil || key.dir == "" {
			return nil
		}
		m := &next.catalog.Modules[s.modules[key]]
		m.Packages = slices.DeleteFunc(slices.Clone(m.Packages), func(p Package) bool { return p.Dir == dir })
		if pkg, ok := next.scanPackage(key, dir, entries); ok {
			m.Packages = append(m.Packages, pkg)
			sort.Slice(m.Packages, func(a, b int) bool { return m.Packages[a].Dir < m.Packages[b].Dir })
		}
	}
	return &next
}

// isSkipped reports whether p is, or lies below, an excluded directory.
func (s *scanner) isSkipped(p string) bool {
	for {
		if _, walked := s.dirs[p]; walked {
			return false
		}
		if s.skipped[p] {
			return true
		}
		up := parentDir(p)
		if up == p {
			return false
		}
		p = up
	}
}

// related reports whether dir lies inside a walked directory.
func (s *scanner) related(dir string) bool {
	for {
		up := parentDir(dir)
		if _, ok := s.dirs[dir]; ok {
			return true
		}
		if up == dir {
			return false
		}
		dir = up
	}
}

func baseName(p string) string {
	return p[strings.LastIndexAny(p, `/\`)+1:]
}
