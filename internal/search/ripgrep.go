package search

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/scm"
	"github.com/chinmay-sawant/own-code/internal/syntax"
)

// RipgrepConfig configures a SearchRipgrepProgress run.
type RipgrepConfig struct {
	Root          string
	Query         string
	CaseSensitive bool
	Limit         int
	PerFile       int
	MaxTextRunes  int
	MaxFileBytes  int64
}

// RipgrepSubmatch is one submatch inside a ripgrep JSON match record.
type RipgrepSubmatch struct {
	Text  string
	Start int
	End   int
}

// RipgrepMatch is one parsed `rg --json` match event.
type RipgrepMatch struct {
	Path       string
	LineNumber int
	LineText   string
	Submatches []RipgrepSubmatch
}

var errVimgrep = errors.New("vimgrep parse")

// RipgrepBaseArgs builds the common ripgrep flags for workspace search.
func RipgrepBaseArgs(query string, caseSensitive bool) []string {
	args := []string{"--hidden", "--glob", "!node_modules/**", "--glob", "!dist/**", "--glob", "!build/**", "--glob", "!.git/**"}
	if !caseSensitive {
		args = append(args, "--ignore-case")
	}
	return args
}

// ParseRipgrepJSONLine parses one line of `rg --json` output into a RipgrepMatch.
// Non-match records and malformed JSON return false.
func ParseRipgrepJSONLine(data []byte) (RipgrepMatch, bool) {
	var msg struct {
		Type string `json:"type"`
		Data struct {
			Path struct {
				Text string `json:"text"`
			} `json:"path"`
			LineNumber int `json:"line_number"`
			Submatches []struct {
				Match struct {
					Text string `json:"text"`
				} `json:"match"`
				Start int `json:"start"`
				End   int `json:"end"`
			} `json:"submatches"`
			Lines struct {
				Text string `json:"text"`
			} `json:"lines"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		return RipgrepMatch{}, false
	}
	if msg.Type != "match" {
		return RipgrepMatch{}, false
	}

	rel := filepath.ToSlash(msg.Data.Path.Text)
	rel = strings.TrimPrefix(rel, "./")
	lineText := strings.TrimRight(msg.Data.Lines.Text, "\r\n")

	subs := make([]RipgrepSubmatch, 0, len(msg.Data.Submatches))
	for _, sm := range msg.Data.Submatches {
		subs = append(subs, RipgrepSubmatch{
			Text:  sm.Match.Text,
			Start: sm.Start,
			End:   sm.End,
		})
	}

	return RipgrepMatch{
		Path:       rel,
		LineNumber: msg.Data.LineNumber,
		LineText:   lineText,
		Submatches: subs,
	}, true
}

// RipgrepJSONHits converts one RipgrepMatch into bounded Hit previews while
// enforcing per-file and total hit limits. It reports whether the total limit
// was reached.
func RipgrepJSONHits(match RipgrepMatch, perFileCount, perFileLimit, totalHits, totalLimit, maxTextRunes int) ([]Hit, bool) {
	if perFileLimit <= 0 {
		perFileLimit = DefaultPerFile
	}
	if totalLimit <= 0 {
		totalLimit = DefaultLimit
	}
	if maxTextRunes <= 0 {
		maxTextRunes = DefaultTextRunes
	}

	expanded := scm.ExpandTabs(match.LineText)
	runes := []rune(expanded)

	var hits []Hit
	limitStopped := false
	for _, sm := range match.Submatches {
		if perFileCount+len(hits) >= perFileLimit || totalHits+len(hits) >= totalLimit {
			if totalHits+len(hits) >= totalLimit {
				limitStopped = true
			}
			break
		}

		matchText := sm.Text
		if matchText == "" {
			continue
		}

		col := sm.Start + 1
		if idx := strings.Index(expanded, matchText); idx >= 0 {
			col = len([]rune(expanded[:idx])) + 1
		}
		start := col - 1
		end := start + len([]rune(matchText))
		if start < 0 {
			start = 0
		}
		if end > len(runes) {
			end = len(runes)
		}

		hit := BuildHit(match.Path, match.LineNumber, runes, start, end, maxTextRunes)
		previewStart := max(0, start-(maxTextRunes-min(len([]rune(matchText)), maxTextRunes))/2)
		previewStart = min(previewStart, max(0, len(runes)-maxTextRunes))
		previewEnd := min(len(runes), previewStart+maxTextRunes)
		matchEnd := min(end, previewEnd)
		if start > previewEnd || matchEnd < previewStart {
			continue
		}

		hits = append(hits, hit)
	}

	return hits, limitStopped
}

// ParseRipgrepVimgrepLine parses one `path:line:col:text` line from `rg --vimgrep`.
func ParseRipgrepVimgrepLine(line string) (rel string, lineNo, colNo int, text string, ok bool) {
	parts := strings.SplitN(line, ":", 4)
	if len(parts) < 4 {
		return "", 0, 0, "", false
	}

	l, c, err := ParseVimgrepInts(parts[1], parts[2])
	if err != nil {
		return "", 0, 0, "", false
	}

	rel = filepath.ToSlash(strings.TrimPrefix(parts[0], "./"))
	return rel, l, c, parts[3], true
}

// ParseVimgrepInts parses decimal line and column numbers from vimgrep output.
func ParseVimgrepInts(lineS, colS string) (int, int, error) {
	var l, c int
	for _, r := range lineS {
		if r < '0' || r > '9' {
			return 0, 0, errVimgrep
		}
		l = l*10 + int(r-'0')
	}
	for _, r := range colS {
		if r < '0' || r > '9' {
			return 0, 0, errVimgrep
		}
		c = c*10 + int(r-'0')
	}
	return l, c, nil
}

// SearchRipgrepProgress streams content hits from disk via ripgrep, covering
// unexpanded directories while respecting .gitignore and size/binary filters.
func SearchRipgrepProgress(ctx context.Context, cfg RipgrepConfig, progress func(found int)) (Result, bool) {
	result := Result{Query: cfg.Query}
	if cfg.Root == "" || cfg.Root == "sample" || cfg.Query == "" {
		return result, false
	}
	if cfg.Limit <= 0 {
		cfg.Limit = DefaultLimit
	}
	if cfg.PerFile <= 0 {
		cfg.PerFile = DefaultPerFile
	}
	if cfg.MaxTextRunes <= 0 {
		cfg.MaxTextRunes = DefaultTextRunes
	}
	if cfg.MaxFileBytes <= 0 {
		cfg.MaxFileBytes = DefaultMaxFileBytes
	}

	rgPath, err := remote.LookPath(cfg.Root, "rg")
	if err != nil {
		return result, false
	}

	if hits, ok := searchRipgrepJSONProgress(ctx, rgPath, cfg, progress); ok {
		return hits, true
	}

	return searchRipgrepVimgrepProgress(ctx, rgPath, cfg, progress)
}

func searchRipgrepJSONProgress(ctx context.Context, rgPath string, cfg RipgrepConfig, progress func(found int)) (Result, bool) {
	result := Result{Query: cfg.Query}
	args := append(RipgrepBaseArgs(cfg.Query, cfg.CaseSensitive), "--json", "--max-count", "8", "--max-filesize", "512K", "--", cfg.Query, ".")
	cmd := remote.CommandContext(ctx, rgPath, args...)
	cmd.Dir = cfg.Root
	hideConsoleWindow(cmd.Cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, false
	}
	if err := cmd.Start(); err != nil {
		return result, false
	}

	perFile := map[string]int{}
	limitStopped := false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 256*1024), 2*1024*1024)
	sawMatch := false

	for scanner.Scan() {
		if ctx.Err() != nil {
			_ = cmd.Kill()
			result.Truncated = false
			result.Note = CancelNote
			_ = cmd.Wait()
			return FinishResult(result), true
		}

		match, ok := ParseRipgrepJSONLine(scanner.Bytes())
		if !ok {
			continue
		}
		sawMatch = true

		if syntax.IsImagePath(match.Path) || SkipExt(match.Path) || IsHiddenExcluded(match.Path) {
			continue
		}
		if perFile[match.Path] >= cfg.PerFile {
			continue
		}
		if info, statErr := remote.Stat(filepath.Join(cfg.Root, filepath.FromSlash(match.Path))); statErr == nil {
			if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() > cfg.MaxFileBytes {
				continue
			}
		}
		if len(result.Hits) >= cfg.Limit {
			limitStopped = true
			break
		}

		hits, stopped := RipgrepJSONHits(match, perFile[match.Path], cfg.PerFile, len(result.Hits), cfg.Limit, cfg.MaxTextRunes)
		if stopped {
			limitStopped = true
		}
		result.Hits = append(result.Hits, hits...)
		perFile[match.Path] += len(hits)

		if progress != nil && len(result.Hits)%16 == 0 {
			progress(len(result.Hits))
		}
	}

	_ = cmd.Wait()
	if !sawMatch && len(result.Hits) == 0 {
		return result, false
	}

	result.Truncated = limitStopped
	if limitStopped {
		result.Note = SearchNote(true, false, cfg.Limit, cfg.PerFile)
	}
	if result.Note != "" {
		result.Note += " Searched disk (includes unexpanded folders)."
	} else {
		result.Note = "Searched disk (includes unexpanded folders)."
	}

	if progress != nil {
		progress(len(result.Hits))
	}
	return FinishResult(result), true
}

func searchRipgrepVimgrepProgress(ctx context.Context, rgPath string, cfg RipgrepConfig, progress func(found int)) (Result, bool) {
	result := Result{Query: cfg.Query}
	args := append(RipgrepBaseArgs(cfg.Query, cfg.CaseSensitive), "--vimgrep", "--max-count", "8", "--max-filesize", "512K", "--", cfg.Query, ".")
	cmd := remote.CommandContext(ctx, rgPath, args...)
	cmd.Dir = cfg.Root
	hideConsoleWindow(cmd.Cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, false
	}
	if err := cmd.Start(); err != nil {
		return result, false
	}

	perFile := map[string]int{}
	limitStopped := false
	sawLine := false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 256*1024), 2*1024*1024)

	for scanner.Scan() {
		if ctx.Err() != nil {
			_ = cmd.Kill()
			result.Note = CancelNote
			_ = cmd.Wait()
			return FinishResult(result), true
		}

		rel, lineNo, colNo, rawText, ok := ParseRipgrepVimgrepLine(scanner.Text())
		if !ok {
			continue
		}
		sawLine = true

		if syntax.IsImagePath(rel) || SkipExt(rel) {
			continue
		}
		if perFile[rel] >= cfg.PerFile {
			continue
		}
		if info, statErr := remote.Stat(filepath.Join(cfg.Root, filepath.FromSlash(rel))); statErr == nil {
			if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() > cfg.MaxFileBytes {
				continue
			}
		}
		if len(result.Hits) >= cfg.Limit {
			limitStopped = true
			break
		}

		runes := []rune(scm.ExpandTabs(rawText))
		start := colNo - 1
		if start < 0 {
			start = 0
		}
		if start > len(runes) {
			start = len(runes)
		}
		end := start + len([]rune(cfg.Query))
		if end > len(runes) {
			end = len(runes)
		}

		result.Hits = append(result.Hits, BuildHit(rel, lineNo, runes, start, end, cfg.MaxTextRunes))
		perFile[rel]++
		if progress != nil && len(result.Hits)%16 == 0 {
			progress(len(result.Hits))
		}
	}

	_ = cmd.Wait()
	if !sawLine {
		return result, false
	}

	result.Truncated = limitStopped
	if limitStopped {
		result.Note = SearchNote(true, false, cfg.Limit, cfg.PerFile)
	}
	if result.Note != "" {
		result.Note += " Searched disk (includes unexpanded folders)."
	} else {
		result.Note = "Searched disk (includes unexpanded folders)."
	}
	if progress != nil {
		progress(len(result.Hits))
	}

	return FinishResult(result), true
}
