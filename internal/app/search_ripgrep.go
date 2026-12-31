package app

import (
	"context"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
	"github.com/chinmay-sawant/own-code/internal/search"
)

// searchRipgrepProgress streams content hits from disk via ripgrep, covering
// unexpanded (lazy) directories.
func searchRipgrepProgress(ctx context.Context, root, query string, caseSensitive bool, limit int, progress func(found int), skip ...func(rel string) bool) (workspaceSearchResult, bool) {
	if limit <= 0 {
		limit = workspaceSearchLimit
	}

	cfg := search.RipgrepConfig{
		Root:          root,
		Query:         query,
		CaseSensitive: caseSensitive,
		Limit:         limit,
		PerFile:       workspaceSearchFileHits,
		MaxTextRunes:  workspaceSearchTextRunes,
		MaxFileBytes:  filelimit.EditBytes,
		Decode:        searchDecode,
	}
	if len(skip) > 0 {
		cfg.Skip = skip[0]
	}
	res, ok := search.SearchRipgrepProgress(ctx, cfg, progress)

	return fromSearchResult(res), ok
}
