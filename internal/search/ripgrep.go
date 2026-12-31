package search

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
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
	Decode        func([]byte) (string, bool) // as ScanConfig.Decode
	Skip          func(rel string) bool       // custom search excludes
	Encoding      string                      // forced for the Latin-1 pass
	Sorted        bool                        // walk paths in order, so a cut list repeats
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

// ripgrepArgs is the argument list for one literal search. format is
// "--json" or "--vimgrep". One line past PerFile reveals a per-file cut.
func ripgrepArgs(cfg RipgrepConfig, format string) []string {
	args := RipgrepBaseArgs(cfg.Query, cfg.CaseSensitive)
	if cfg.Encoding != "" {
		args = append(args, "--encoding", cfg.Encoding)
	}
	if cfg.Sorted {
		args = append(args, "--sort", "path")
	}
	return append(args, format, "--fixed-strings",
		"--max-count", strconv.Itoa(cfg.PerFile+1),
		"--max-filesize", strconv.FormatInt(cfg.MaxFileBytes, 10),
		"--", cfg.Query, ".")
}

// maxRipgrepRecord bounds one output record. A line inside the 32 KiB guard
// stays well under it, so a longer record comes from an ineligible file.
const maxRipgrepRecord = 4 << 20

var ripgrepPathRE = regexp.MustCompile(`"path":\{"text":"((?:[^"\\]|\\.)*)"`)

// readRecord returns the next output line. An overlong one is drained and
// returned cut off with long set, so ripgrep never blocks on a full pipe.
func readRecord(r *bufio.Reader) (line []byte, long, ok bool) {
	for {
		part, err := r.ReadSlice('\n')
		if !long {
			line = append(line, part...)
			long = len(line) > maxRipgrepRecord
		}

		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}

		return line, long, err == nil || len(line) > 0
	}
}

// ripgrepEligible applies the file policy to one file ripgrep matched.
func ripgrepEligible(cfg RipgrepConfig, rel string) bool {
	full := filepath.Join(cfg.Root, filepath.FromSlash(rel))
	info, err := remote.Stat(full)
	if err != nil {
		return true
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() > cfg.MaxFileBytes {
		return false
	}
	// A small file cannot break the line rules. Remote files are not
	// downloaded just to count lines.
	if info.Size() <= filelimit.LineBytes/4 || remote.IsSSHPath(cfg.Root) {
		return true
	}
	raw, err := remote.ReadFile(full)
	if err != nil {
		return true
	}
	text, ok := decodeFile(raw, cfg.Decode)

	return ok && filelimit.Classify(int64(len(raw)), text) == filelimit.Editable
}

// finishRipgrep labels the result of a disk search.
func finishRipgrep(result Result, cfg RipgrepConfig, limitStopped, perFileStopped bool, progress func(found int)) Result {
	result.Total = len(result.Hits)
	result.Truncated = limitStopped || perFileStopped
	notes := []string{}
	if note := SearchNote(limitStopped, perFileStopped, cfg.Limit, cfg.PerFile); note != "" {
		notes = append(notes, note)
	}
	notes = append(notes, "Searched disk (includes unexpanded folders). Files over "+
		strconv.FormatInt(cfg.MaxFileBytes>>20, 10)+" MB are not searched.")
	result.Note = strings.Join(notes, " ")
	if progress != nil {
		progress(len(result.Hits))
	}

	return FinishResult(result)
}

// ripgrepColumn converts a byte offset in the raw line to a display rune index.
func ripgrepColumn(line string, offset int) int {
	return len([]rune(scm.ExpandTabs(line[:max(0, min(offset, len(line)))])))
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

		start := ripgrepColumn(match.LineText, sm.Start)
		end := start + len([]rune(scm.ExpandTabs(matchText)))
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

	found, ok := searchRipgrep(ctx, rgPath, cfg, progress)
	if !latin1Query(cfg.Query) || len(found.Hits) >= cfg.Limit || ctx.Err() != nil {
		return found, ok
	}
	// ripgrep reads BOM-less files as UTF-8, so look again as Latin-1. UTF-8
	// text decoded that way cannot match an accented query, so nothing repeats.
	rest := cfg
	rest.Encoding, rest.Limit = "latin1", cfg.Limit-len(found.Hits)
	more, moreOK := searchRipgrep(ctx, rgPath, rest, nil)
	if !moreOK {
		return found, ok
	}
	if !ok {
		return more, true
	}
	found.Hits = append(found.Hits, more.Hits...)
	found.Total = len(found.Hits)
	found.Truncated = found.Truncated || more.Truncated

	return FinishResult(found), true
}

func searchRipgrep(ctx context.Context, rgPath string, cfg RipgrepConfig, progress func(found int)) (Result, bool) {
	if hits, ok := searchRipgrepJSONProgress(ctx, rgPath, cfg, progress); ok {
		return hits, true
	}

	return searchRipgrepVimgrepProgress(ctx, rgPath, cfg, progress)
}

// latin1Query reports whether query has non-ASCII text a Latin-1 file can hold.
func latin1Query(query string) bool {
	accented := false
	for _, r := range query {
		if r > 0xFF {
			return false
		}
		accented = accented || r > 0x7F
	}

	return accented
}

func searchRipgrepJSONProgress(ctx context.Context, rgPath string, cfg RipgrepConfig, progress func(found int)) (Result, bool) {
	result := Result{Query: cfg.Query}
	cmd := remote.CommandContext(ctx, rgPath, ripgrepArgs(cfg, "--json")...)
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
	eligible := map[string]bool{}
	allowed := func(path string) bool {
		ok, seen := eligible[path]
		if !seen {
			ok = ripgrepEligible(cfg, path)
			eligible[path] = ok
			if !ok {
				result.Skipped.Large++
			}
		}
		return ok
	}
	limitStopped, perFileStopped, sawSummary := false, false, false
	reader := bufio.NewReaderSize(stdout, 256*1024)

	for {
		record, long, ok := readRecord(reader)
		if !ok {
			break
		}
		if ctx.Err() != nil {
			break
		}
		if long {
			if found := ripgrepPathRE.FindSubmatch(record); found != nil {
				path := strings.TrimPrefix(filepath.ToSlash(string(found[1])), "./")
				if _, seen := eligible[path]; !seen {
					eligible[path] = false
					result.Skipped.Large++
				}
			}
			continue
		}
		if bytes.Contains(record, []byte(`"type":"summary"`)) {
			sawSummary = true
		}

		match, ok := ParseRipgrepJSONLine(record)
		if !ok {
			continue
		}

		if syntax.IsImagePath(match.Path) || SkipExt(match.Path) || IsHiddenExcluded(match.Path) || cfg.Skip != nil && cfg.Skip(match.Path) || !allowed(match.Path) {
			continue
		}
		if perFile[match.Path] >= cfg.PerFile {
			perFileStopped = true
			continue
		}
		if len(result.Hits) >= cfg.Limit {
			limitStopped = true
			break
		}

		hits, stopped := RipgrepJSONHits(match, perFile[match.Path], cfg.PerFile, len(result.Hits), cfg.Limit, cfg.MaxTextRunes)
		if stopped {
			limitStopped = true
		} else if len(hits) < len(match.Submatches) {
			perFileStopped = true
		}
		result.Hits = append(result.Hits, hits...)
		perFile[match.Path] += len(hits)

		if progress != nil && len(result.Hits)%16 == 0 {
			progress(len(result.Hits))
		}
	}

	if limitStopped || ctx.Err() != nil {
		_ = cmd.Kill() // unread output would otherwise block Wait
	}
	_ = cmd.Wait()
	if ctx.Err() != nil {
		result.Total = len(result.Hits)
		result.Note = CancelNote
		return FinishResult(result), true
	}
	if !sawSummary && len(result.Hits) == 0 {
		return result, false
	}

	return finishRipgrep(result, cfg, limitStopped, perFileStopped, progress), true
}

func searchRipgrepVimgrepProgress(ctx context.Context, rgPath string, cfg RipgrepConfig, progress func(found int)) (Result, bool) {
	result := Result{Query: cfg.Query}
	cmd := remote.CommandContext(ctx, rgPath, ripgrepArgs(cfg, "--vimgrep")...)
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
	eligible := map[string]bool{}
	limitStopped, perFileStopped, sawLine := false, false, false
	reader := bufio.NewReaderSize(stdout, 256*1024)

	for {
		record, long, ok := readRecord(reader)
		if !ok || ctx.Err() != nil {
			break
		}

		rel, lineNo, colNo, rawText, ok := ParseRipgrepVimgrepLine(strings.TrimRight(string(record), "\r\n"))
		if !ok {
			continue
		}
		sawLine = true

		if syntax.IsImagePath(rel) || SkipExt(rel) || IsHiddenExcluded(rel) || cfg.Skip != nil && cfg.Skip(rel) {
			continue
		}
		allowed, seen := eligible[rel]
		if !seen {
			allowed = !long && ripgrepEligible(cfg, rel)
			eligible[rel] = allowed
			if !allowed {
				result.Skipped.Large++
			}
		}
		if !allowed || long {
			continue
		}
		if perFile[rel] >= cfg.PerFile {
			perFileStopped = true
			continue
		}
		if len(result.Hits) >= cfg.Limit {
			limitStopped = true
			break
		}

		runes := []rune(scm.ExpandTabs(rawText))
		start := min(ripgrepColumn(rawText, colNo-1), len(runes))
		end := min(start+len([]rune(scm.ExpandTabs(cfg.Query))), len(runes))

		result.Hits = append(result.Hits, BuildHit(rel, lineNo, runes, start, end, cfg.MaxTextRunes))
		perFile[rel]++
		if progress != nil && len(result.Hits)%16 == 0 {
			progress(len(result.Hits))
		}
	}

	if limitStopped || ctx.Err() != nil {
		_ = cmd.Kill()
	}
	_ = cmd.Wait()
	if ctx.Err() != nil {
		result.Total = len(result.Hits)
		result.Note = CancelNote
		return FinishResult(result), true
	}
	if !sawLine {
		return result, false
	}

	return finishRipgrep(result, cfg, limitStopped, perFileStopped, progress), true
}
