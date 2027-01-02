package app

import (
	"context"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
	"github.com/chinmay-sawant/own-code/internal/search"
)

const (
	workspaceSearchLimit      = search.DefaultLimit
	workspaceSearchFileHits   = search.DefaultPerFile
	workspaceSearchTextRunes  = search.DefaultTextRunes
	workspaceSearchCancelNote = search.CancelNote
	// workspaceReplaceCeil is the hard ceiling for one workspace replace-all.
	workspaceReplaceCeil = search.DefaultReplaceCeil
	// replaceJournalCapBytes bounds the in-memory undo journal for one
	// workspace replace.
	replaceJournalCapBytes = filelimit.ReplaceUndoBytes
)

// workspaceHit is one occurrence of a workspace query.
type workspaceHit = search.Hit

// workspaceSearchResult is one pass over the workspace.
type workspaceSearchResult struct {
	Query     string
	Hits      []workspaceHit
	Files     int
	Truncated bool
	Note      string
	Total     int
	Capped    bool
	// Skipped counts the files the scan refused without reading fully.
	Skipped replaceSkipped
	// Partial names the workspace folders that could not be searched.
	Partial string
}

func fromSearchResult(r search.Result) workspaceSearchResult {
	return workspaceSearchResult{
		Query:     r.Query,
		Hits:      r.Hits,
		Files:     r.Files,
		Truncated: r.Truncated,
		Note:      r.Note,
		Total:     r.Total,
		Capped:    r.Capped,
		Skipped: replaceSkipped{
			Binary:   r.Skipped.Binary,
			Large:    r.Skipped.Large,
			Ignored:  r.Skipped.Ignored,
			Dirty:    r.Skipped.Dirty,
			ReadErr:  r.Skipped.ReadErr,
			Unloaded: r.Skipped.Unloaded,
			Changed:  r.Skipped.Changed,
		},
	}
}

// searchEligibleFile is the single size predicate shared by the preview
// scan and the replace apply pass: files past the editable size never match.
// ScanFiles and readReplaceable then apply the line rules to the content.
func searchEligibleFile(meta *fileMeta) bool {
	if meta == nil {
		return false
	}

	return meta.Size <= filelimit.EditBytes
}

// searchDecode reads a file the way opening it does, so UTF-16 and Latin-1
// files are searched as the text the editor shows.
func searchDecode(raw []byte) (string, bool) {
	text, _, _, ok := decodeText(raw)

	return text, ok
}

func searchWorkspace(ctx context.Context, ws *workspace, query string, caseSensitive bool, limit int) workspaceSearchResult {
	return searchWorkspaceFiltered(ctx, ws, query, caseSensitive, limit, nil)
}

func searchWorkspaceFiltered(ctx context.Context, ws *workspace, query string, caseSensitive bool, limit int, filter *scanExcludes) workspaceSearchResult {
	result := searchWorkspaceOptsFiltered(ctx, ws, query, searchOpts{Case: caseSensitive}, limit, workspaceSearchFileHits, filter)
	if filter != nil && result.Note != workspaceSearchCancelNote {
		if n := countCustomSearchExcluded(ws, filter); n > 0 {
			if result.Note != "" {
				result.Note += " "
			}
			result.Note += excludesSkippedNote(n)
		}
	}
	return result
}

func searchWorkspaceOpts(ctx context.Context, ws *workspace, query string, o searchOpts, limit, perFile int) workspaceSearchResult {
	return searchWorkspaceOptsFiltered(ctx, ws, query, o, limit, perFile, nil)
}

func searchWorkspaceOptsFiltered(ctx context.Context, ws *workspace, query string, o searchOpts, limit, perFile int, filter *scanExcludes) workspaceSearchResult {
	return searchWorkspaceOptsFilteredProgress(ctx, ws, query, o, limit, perFile, filter, nil)
}

func searchWorkspaceOptsFilteredProgress(ctx context.Context, ws *workspace, query string, o searchOpts, limit, perFile int, filter *scanExcludes, progress func(done, total int)) workspaceSearchResult {
	if ws == nil || query == "" {
		return workspaceSearchResult{Query: query}
	}

	candidates := make([]search.FileCandidate, len(ws.Files))
	for i, meta := range ws.Files {
		if meta == nil {
			candidates[i] = search.FileCandidate{Skip: true}
			continue
		}
		excluded := meta.Ignored
		if filter != nil {
			excluded = filter.excludedBySearch(ws.relInRoot(meta.Path), meta.Ignored)
		}
		// Listed only to show an ignored folder's contents; never searched.
		excluded = excluded || meta.Ignored && unlisted(meta.Name)
		candidates[i] = search.FileCandidate{
			Path:      meta.Path,
			Excluded:  excluded,
			Oversized: !searchEligibleFile(meta),
		}
	}

	res := search.ScanFiles(
		ctx,
		candidates,
		ws.readFile,
		query,
		search.Options{Case: o.Case, Regex: o.Regex, WholeWord: o.WholeWord},
		search.ScanConfig{
			Limit:        limit,
			PerFile:      perFile,
			ReplaceCeil:  workspaceReplaceCeil,
			MaxFileBytes: filelimit.EditBytes,
			Decode:       searchDecode,
			MaxTextRunes: workspaceSearchTextRunes,
		},
		progress,
	)

	return fromSearchResult(res)
}
