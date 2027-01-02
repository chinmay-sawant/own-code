package app

// Multi-root search: every aggregate (content search, replace preview, symbols,
// quick open) goes root by root in manifest order, gives each root a fair share
// of the row budget, and says so when a root could not be read.

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/search"
)

// multiSearchState holds the root filters. An empty ID means every root.
type multiSearchState struct {
	search, symbols, problems multiroot.RootID
}

// rootBar is the root filter control of one panel.
type rootBar struct {
	Show  bool
	Label string
	Note  string // why the results are partial
}

// liveRootFilter drops a filter whose root left the workspace.
func (a *App) liveRootFilter(id multiroot.RootID) multiroot.RootID {
	if a.ws.composite() {
		if _, ok := a.ws.multi.reg.Root(id); ok {
			return id
		}
	}

	return ""
}

// nextRootFilter cycles all roots, then each root in manifest order.
func (a *App) nextRootFilter(cur multiroot.RootID) multiroot.RootID {
	if !a.ws.composite() {
		return ""
	}

	ids := []multiroot.RootID{""}
	for _, r := range a.ws.Roots() {
		if r.Duplicate == "" {
			ids = append(ids, r.ID)
		}
	}

	return ids[(slices.Index(ids, a.liveRootFilter(cur))+1)%len(ids)]
}

// rootBarFor describes the filter control for one panel.
func (a *App) rootBarFor(filter multiroot.RootID) rootBar {
	if !a.ws.composite() {
		return rootBar{}
	}

	filter = a.liveRootFilter(filter)
	bar := rootBar{Show: true, Label: "All folders"}

	var missing []string

	for _, r := range a.ws.Roots() {
		if filter != "" && r.ID != filter {
			continue
		}

		if filter != "" {
			bar.Label = r.Name
		}

		if r.Err != "" && r.Duplicate == "" {
			missing = append(missing, string(r.ID))
		}
	}

	bar.Note = partialNote(missing)

	return bar
}

func partialNote(missing []string) string {
	if len(missing) == 0 {
		return ""
	}

	return "Partial results: " + strings.Join(missing, ", ") + " unavailable."
}

// cycleSearchRoot narrows the content search to the next root.
func (a *App) cycleSearchRoot(ctx context.Context) {
	if a.replaceApplying {
		return
	}

	a.multiSearch.search = a.nextRootFilter(a.multiSearch.search)
	a.retireReplaceScan() // a reviewed plan belongs to the old scope
	a.replaceCheck = nil
	a.searchIndex = 0
	a.runWorkspaceSearch(ctx)
}

// searchRoot is one folder a search covers, captured on the UI thread.
type searchRoot struct {
	ID  multiroot.RootID
	Dir string
	// nested are root-relative folders that another root owns.
	nested []string
}

// owns reports whether rel is searched as part of this root.
func (r searchRoot) owns(rel string) bool {
	for _, dir := range r.nested {
		if rel == dir || strings.HasPrefix(rel, dir+"/") {
			return false
		}
	}

	return true
}

// searchRoots lists the folders in scope and those that cannot be searched.
func (w *workspace) searchRoots(filter multiroot.RootID) (roots []searchRoot, missing []string) {
	all := w.Roots()

	for _, r := range all {
		if r.Duplicate != "" || (filter != "" && r.ID != filter) {
			continue
		}

		if r.Err != "" {
			missing = append(missing, string(r.ID))

			continue
		}

		sr := searchRoot{ID: r.ID, Dir: r.Dir}

		for _, other := range all {
			if other.ID == r.ID || other.Duplicate != "" {
				continue
			}

			rel, err := relWorkspacePath(r.Dir, other.Dir)
			rel = filepath.ToSlash(rel)

			if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") {
				sr.nested = append(sr.nested, path.Clean(rel))
			}
		}

		roots = append(roots, sr)
	}

	return roots, missing
}

func rootReadable(dir string) bool {
	info, err := remote.Stat(dir)

	return err == nil && info.IsDir()
}

// fairShares splits limit across buckets holding sizes items: equal shares,
// with what a small bucket leaves over going to the others.
func fairShares(sizes []int, limit int) []int {
	out := make([]int, len(sizes))

	for moved := true; limit > 0 && moved; {
		moved = false

		for i, n := range sizes {
			if limit > 0 && out[i] < n {
				out[i]++
				limit--
				moved = true
			}
		}
	}

	return out
}

// fairByRoot keeps at most limit items, a fair share per root, in input order.
func fairByRoot[T any](items []T, limit int, pathOf func(T) string) []T {
	if len(items) <= limit {
		return items
	}

	index := map[string]int{}

	var ids []string

	var sizes []int

	for _, item := range items {
		id, _, _ := strings.Cut(pathOf(item), "/")
		i, ok := index[id]
		if !ok {
			i = len(ids)
			index[id] = i
			ids, sizes = append(ids, id), append(sizes, 0)
		}

		sizes[i]++
	}

	shares := fairShares(sizes, limit)
	out := make([]T, 0, limit)

	for _, item := range items {
		id, _, _ := strings.Cut(pathOf(item), "/")
		if i := index[id]; shares[i] > 0 {
			shares[i]--
			out = append(out, item)
		}
	}

	return out
}

// searchComposite is one content search over several roots. Hits are grouped
// by root in manifest order, then by path, line and column.
func searchComposite(ctx context.Context, ws *workspace, roots []searchRoot, missing []string, query string,
	o searchOpts, filter *scanExcludes, fromDisk bool, progress func(done, total int), matches func(found int),
) workspaceSearchResult {
	out := workspaceSearchResult{Query: query}

	var perRoot [][]workspaceHit

	var loadedOnly []string

	truncated, found := false, 0

	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}

		if !rootReadable(root.Dir) {
			missing = append(missing, string(root.ID))

			continue
		}

		prefix := string(root.ID) + "/"

		var res workspaceSearchResult

		disk := false

		if fromDisk && !o.Regex && !o.WholeWord {
			before := found
			raw, ok := search.SearchRipgrepProgress(ctx, search.RipgrepConfig{
				Root: root.Dir, Query: query, CaseSensitive: o.Case,
				Limit: workspaceSearchLimit, PerFile: workspaceSearchFileHits,
				MaxTextRunes: workspaceSearchTextRunes, MaxFileBytes: filelimit.EditBytes,
				Decode: searchDecode, Sorted: true,
				Skip: func(rel string) bool { return !root.owns(rel) || filter.excludedBySearch(rel, false) },
			}, func(n int) {
				if matches != nil {
					matches(before + n)
				}
			})

			if disk = ok; ok {
				res = fromSearchResult(raw)
				for i := range res.Hits {
					res.Hits[i].Path = prefix + res.Hits[i].Path
				}
			}
		}

		if !disk {
			var files []search.FileCandidate

			for _, meta := range ws.Files {
				rel, ok := strings.CutPrefix(meta.Path, prefix)
				if !ok || !root.owns(rel) {
					continue
				}

				excluded := meta.Ignored
				if filter != nil {
					excluded = filter.excludedBySearch(rel, meta.Ignored)
				}
				excluded = excluded || meta.Ignored && unlisted(meta.Name)

				files = append(files, search.FileCandidate{Path: meta.Path, Excluded: excluded, Oversized: !searchEligibleFile(meta)})
			}

			res = fromSearchResult(search.ScanFiles(ctx, files, ws.readFile, query,
				search.Options{Case: o.Case, Regex: o.Regex, WholeWord: o.WholeWord},
				search.ScanConfig{
					Limit: workspaceSearchLimit, PerFile: workspaceSearchFileHits, ReplaceCeil: workspaceReplaceCeil,
					MaxFileBytes: filelimit.EditBytes, Decode: searchDecode, MaxTextRunes: workspaceSearchTextRunes,
				}, progress))
			if ws.Lazy {
				loadedOnly = append(loadedOnly, string(root.ID))
			}
		}

		sort.SliceStable(res.Hits, func(i, j int) bool {
			x, y := res.Hits[i], res.Hits[j]
			if x.Path != y.Path {
				return x.Path < y.Path
			}
			if x.Line != y.Line {
				return x.Line < y.Line
			}

			return x.Col < y.Col
		})

		perRoot = append(perRoot, res.Hits)
		found += len(res.Hits)
		out.Total += max(res.Total, len(res.Hits))
		out.Capped = out.Capped || res.Capped
		truncated = truncated || res.Truncated
		s := &out.Skipped
		s.Binary += res.Skipped.Binary
		s.Large += res.Skipped.Large
		s.Ignored += res.Skipped.Ignored
		s.ReadErr += res.Skipped.ReadErr
	}

	sizes := make([]int, len(perRoot))
	for i, hits := range perRoot {
		sizes[i] = len(hits)
	}

	for i, n := range fairShares(sizes, workspaceSearchLimit) {
		out.Hits = append(out.Hits, perRoot[i][:n]...)
		truncated = truncated || n < sizes[i]
	}

	out.Files = countSearchFiles(out.Hits)
	out.Truncated = truncated
	out.Partial = partialNote(missing)

	switch {
	case ctx.Err() != nil:
		out.Note = workspaceSearchCancelNote
	case len(loadedOnly) > 0:
		out.Note = "Covered loaded files only in: " + strings.Join(loadedOnly, ", ") + "."
	case fromDisk:
		out.Note = "Searched disk (includes unexpanded folders)."
	}

	return out
}

// scanCompositeReplace builds a replace plan from a fresh full scan of every
// root in scope. Plan paths are workspace paths, so the preview, the apply and
// the undo journal stay qualified by root.
func scanCompositeReplace(ctx context.Context, roots []searchRoot, missing []string, limit int, filter *scanExcludes,
	query string, o searchOpts, replacement string, progress func(done, total int),
) (*replacePlan, error) {
	plan := &replacePlan{
		Hits: map[string][]workspaceHit{}, Lookup: map[string][]workspaceHit{},
		Hashes: map[string][32]byte{}, UndoBytes: map[string]int{},
		Query: query, Replacement: replacement,
	}
	m := compileMatcher(query, o)

	total := 0

	for _, root := range roots {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		if !rootReadable(root.Dir) {
			missing = append(missing, string(root.ID))

			continue
		}

		sub, err := loadDiskWorkspaceWithLimitProgress(ctx, root.Dir, limit, filter, func(files int) {
			if progress != nil {
				progress(files, 0)
			}
		})
		if errors.Is(err, context.Canceled) {
			return nil, err
		}

		if err != nil {
			missing = append(missing, string(root.ID))

			continue
		}

		found := searchWorkspaceOptsFilteredProgress(ctx, sub, query, o, workspaceReplaceCeil+1, workspaceReplaceCeil+1, filter, progress)
		hits := found.Hits[:0]

		for _, hit := range found.Hits {
			if root.owns(hit.Path) {
				hits = append(hits, hit)
			}
		}

		found.Hits = hits
		total += len(hits)

		if found.Capped || total > workspaceReplaceCeil {
			return nil, fmt.Errorf("more than %d matches; narrow the query first", workspaceReplaceCeil)
		}

		part := replacePlanFromSearch(found)
		part.Replacement = replacement
		preflightReplace(ctx, part, sub, m)

		for _, file := range part.Files {
			key := string(root.ID) + "/" + file
			list := part.Hits[file]

			for i := range list {
				list[i].Path = key
			}

			plan.Files = append(plan.Files, key)
			plan.Hits[key], plan.Lookup[key] = list, list
			plan.Hashes[key], plan.UndoBytes[key] = part.Hashes[file], part.UndoBytes[file]
			plan.Total += len(list)
		}

		s, p := &plan.ScanSkipped, part.ScanSkipped
		s.Binary += p.Binary
		s.Large += p.Large
		s.Ignored += p.Ignored
		s.ReadErr += p.ReadErr
	}

	plan.Partial = partialNote(missing)

	return plan, ctx.Err()
}

// loadPlanFiles registers the planned files in the open workspace, which may
// not have listed their folders yet.
func (w *workspace) loadPlanFiles(files []string) {
	for _, file := range files {
		_, _ = w.ensureFile(file) // a miss is reported by the apply pass
	}
}

// compositeDiskFiles is the quick-open disk listing of a multi-root
// manifest: each root's files, interleaved so no root crowds out the rest.
func compositeDiskFiles(ctx context.Context, manifest string) ([]string, error) {
	m, err := multiroot.Load(manifest)
	if err != nil {
		return nil, err
	}

	reg := multiroot.NewRegistry(m.Folders)

	var lists [][]string

	longest := 0

	for _, root := range reg.Roots() {
		if root.Duplicate != "" || !rootReadable(root.Dir) {
			continue
		}

		found, err := diskSearchFiles(ctx, root.Dir)
		if err != nil {
			continue
		}

		list := make([]string, 0, len(found))

		for _, rel := range found {
			// A nested root lists its own files.
			key := string(root.ID) + "/" + filepath.ToSlash(rel)
			if ref, ok := reg.Match(joinWorkspacePath(root.Dir, rel)); ok && ref.Root != root.ID {
				continue
			}

			list = append(list, key)
		}

		sort.Strings(list)
		lists = append(lists, list)
		longest = max(longest, len(list))
	}

	var out []string

	for i := 0; i < longest; i++ {
		for _, list := range lists {
			if i < len(list) {
				out = append(out, list[i])
			}
		}
	}

	return out, ctx.Err()
}
