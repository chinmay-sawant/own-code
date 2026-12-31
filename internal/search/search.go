// Package search implements workspace content search, query matching
// (literal, regex, and whole-word), ripgrep output parsing, and result grouping.
package search

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
	"github.com/chinmay-sawant/own-code/internal/scm"
	"github.com/chinmay-sawant/own-code/internal/syntax"
)

const (
	DefaultLimit        = filelimit.SearchHits
	DefaultPerFile      = filelimit.SearchHitsFile
	DefaultTextRunes    = filelimit.PreviewRunes
	CancelNote          = "Search cancelled."
	DefaultReplaceCeil  = filelimit.ReplaceHits
	DefaultMaxFileBytes = filelimit.EditBytes
	// SkippedLargeNote explains the files counted in Skipped.Large.
	SkippedLargeNote = "over the search limit (4 MB, 100,000 lines, 32 KB per line)."
	MatcherQueryCap  = 500
)

// Hit is one occurrence of a workspace query. Line and Col are 1-based, and
// Col counts runes in the display line (with tabs expanded to four spaces).
type Hit struct {
	Path        string
	Line        int
	Col         int
	Text        string
	Before      string
	Match       string
	After       string
	Replacement string
}

// FileGroup groups sorted hits belonging to a single file path.
type FileGroup struct {
	Path string
	Hits []Hit
}

// GroupHits groups hits by Path in order of appearance.
func GroupHits(hits []Hit) []FileGroup {
	if len(hits) == 0 {
		return nil
	}

	var groups []FileGroup
	for _, hit := range hits {
		if n := len(groups); n > 0 && groups[n-1].Path == hit.Path {
			groups[n-1].Hits = append(groups[n-1].Hits, hit)
			continue
		}
		groups = append(groups, FileGroup{
			Path: hit.Path,
			Hits: []Hit{hit},
		})
	}

	return groups
}

// Skipped counts the files a workspace search or apply pass refused, by reason.
type Skipped struct {
	Binary   int
	Large    int
	Ignored  int
	Dirty    int
	ReadErr  int
	Unloaded int
	Changed  int // changed on disk after the replace preview
}

// Total counts every skipped file.
func (s Skipped) Total() int {
	return s.Binary + s.Large + s.Ignored + s.Dirty + s.ReadErr + s.Unloaded + s.Changed
}

// String renders the footer summary, or "" when nothing was skipped.
func (s Skipped) String() string {
	var parts []string

	add := func(n int, label string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, label))
		}
	}

	add(s.Binary, "binary")
	add(s.Large, "large")
	add(s.Ignored, "ignored")
	add(s.Dirty, "dirty")
	add(s.ReadErr, "unreadable")
	add(s.Unloaded, "unloaded")
	add(s.Changed, "changed on disk")

	if len(parts) == 0 {
		return ""
	}

	return "Skipped: " + strings.Join(parts, ", ")
}

// Result is one pass over the workspace or a ripgrep scan.
type Result struct {
	Query     string
	Hits      []Hit
	Files     int
	Truncated bool
	Note      string
	Total     int
	Capped    bool
	Skipped   Skipped
}

// Options is the shared match configuration for content search.
type Options struct {
	Case      bool
	Regex     bool
	WholeWord bool
}

// Span is one non-overlapping match in line-rune coordinates.
type Span struct {
	Start int
	End   int
}

// Matcher is one compiled query. A Matcher with Err set matches nothing.
type Matcher struct {
	Opts    Options
	literal []rune
	re      *regexp.Regexp
	Valid   bool
	Err     string
	Empty   bool
}

// CompileMatcher builds a Matcher for query. Literal queries trim surrounding
// whitespace; regex queries use Go RE2 and are never trimmed.
func CompileMatcher(query string, opts Options) *Matcher {
	m := &Matcher{Opts: opts}

	if opts.Regex {
		if len([]rune(query)) > MatcherQueryCap {
			m.Err = "Pattern is too long (over 500 characters)."
			return m
		}

		if query == "" {
			m.Empty = true
			m.Valid = true
			return m
		}

		pattern := query
		if !opts.Case {
			pattern = "(?i)" + pattern
		}

		re, err := regexp.Compile(pattern)
		if err != nil {
			m.Err = "Invalid pattern: " + err.Error()
			return m
		}

		m.re = re
		m.Valid = true
		return m
	}

	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		m.Empty = true
		m.Valid = true
		return m
	}

	m.literal = []rune(trimmed)
	m.Valid = true
	return m
}

// SpansInLine returns the non-overlapping matches in one line's runes.
func (m *Matcher) SpansInLine(line []rune) []Span {
	if m == nil || !m.Valid || m.Empty {
		return nil
	}

	if m.re != nil {
		return m.regexSpans(line)
	}

	return m.literalSpans(line)
}

func (m *Matcher) literalSpans(line []rune) []Span {
	needle := m.literal
	if len(needle) == 0 || len(needle) > len(line) {
		return nil
	}

	var out []Span

	for start := 0; start+len(needle) <= len(line); {
		if !matchRunesAt(line[start:start+len(needle)], needle, m.Opts.Case) {
			start++
			continue
		}

		end := start + len(needle)
		if m.Opts.WholeWord && !wordBoundary(line, start, end) {
			start++
			continue
		}

		out = append(out, Span{Start: start, End: end})
		start = end
	}

	return out
}

func (m *Matcher) regexSpans(line []rune) []Span {
	if len(line) == 0 {
		if loc := m.re.FindStringIndex(""); loc != nil && loc[0] == 0 && loc[1] == 0 {
			if !m.Opts.WholeWord || wordBoundary(line, 0, 0) {
				return []Span{{Start: 0, End: 0}}
			}
		}
		return nil
	}

	text := string(line)
	byteToRune := make([]int, len(text)+1)
	runeIndex := 0
	for i := range text {
		byteToRune[i] = runeIndex
		runeIndex++
	}
	byteToRune[len(text)] = runeIndex

	var out []Span
	for _, loc := range m.re.FindAllStringIndex(text, -1) {
		start, end := byteToRune[loc[0]], byteToRune[loc[1]]
		if m.Opts.WholeWord && !wordBoundary(line, start, end) {
			continue
		}
		out = append(out, Span{Start: start, End: end})
	}

	return out
}

// ExpandReplacement renders the replacement for one matched substring.
func (m *Matcher) ExpandReplacement(matched, replacement string) string {
	if m == nil || !m.Valid || m.re == nil {
		return replacement
	}

	return m.re.ReplaceAllString(matched, replacement)
}

func matchRunesAt(candidate, needle []rune, caseSensitive bool) bool {
	for i, r := range needle {
		if caseSensitive {
			if candidate[i] != r {
				return false
			}
			continue
		}
		if !runeEqualFold(candidate[i], r) {
			return false
		}
	}
	return true
}

func runeEqualFold(a, b rune) bool {
	if a == b {
		return true
	}

	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}

	return false
}

func isWordChar(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func wordBoundary(line []rune, start, end int) bool {
	if start > 0 && isWordChar(line[start-1]) {
		return false
	}
	if end < len(line) && isWordChar(line[end]) {
		return false
	}
	if start == end {
		before := start > 0 && isWordChar(line[start-1])
		after := end < len(line) && isWordChar(line[end])
		return before != after
	}
	return true
}

// BuildHit constructs a bounded Hit preview centered around [start,end) in line.
func BuildHit(path string, lineNo int, line []rune, start, end, maxRunes int) Hit {
	if maxRunes <= 0 {
		maxRunes = DefaultTextRunes
	}
	if start < 0 {
		start = 0
	}
	if start > len(line) {
		start = len(line)
	}
	if end < start {
		end = start
	}
	if end > len(line) {
		end = len(line)
	}

	previewStart := max(0, start-(maxRunes-min(end-start, maxRunes))/2)
	previewStart = min(previewStart, max(0, len(line)-maxRunes))
	previewEnd := min(len(line), previewStart+maxRunes)
	matchEnd := min(end, previewEnd)

	return Hit{
		Path:   path,
		Line:   lineNo,
		Col:    start + 1,
		Text:   string(line[previewStart:previewEnd]),
		Before: string(line[previewStart:start]),
		Match:  string(line[start:matchEnd]),
		After:  string(line[matchEnd:previewEnd]),
	}
}

// MatchLines scans text line by line and returns all matches for m.
func MatchLines(path, text string, m *Matcher, maxRunes int) []Hit {
	if m == nil || !m.Valid || m.Empty {
		return nil
	}

	text = strings.TrimPrefix(text, "\ufeff")
	var hits []Hit
	for lineIndex, rawLine := range strings.Split(text, "\n") {
		line := []rune(scm.ExpandTabs(rawLine))
		for _, span := range m.SpansInLine(line) {
			hits = append(hits, BuildHit(path, lineIndex+1, line, span.Start, span.End, maxRunes))
		}
	}

	return hits
}

// FileCandidate describes one workspace file considered by ScanFiles.
type FileCandidate struct {
	Path      string
	Skip      bool
	Excluded  bool
	Oversized bool
}

// ScanConfig bounds a ScanFiles pass. Zero fields fall back to package defaults.
type ScanConfig struct {
	Limit        int
	PerFile      int
	ReplaceCeil  int
	MaxFileBytes int
	MaxTextRunes int
	// Decode turns file bytes into LF text and reports false for binary
	// content. Nil reads the bytes as UTF-8.
	Decode func([]byte) (string, bool)
}

// decodeFile applies decode, or the UTF-8 default, to one file.
func decodeFile(raw []byte, decode func([]byte) (string, bool)) (string, bool) {
	if decode != nil {
		return decode(raw)
	}

	if IsBinary(raw) {
		return "", false
	}

	return strings.TrimPrefix(string(raw), "\ufeff"), true
}

// ScanFiles scans candidate files using readFile, respecting cancellation,
// exclusion, binary detection, per-file caps, and total hit caps.
func ScanFiles(ctx context.Context, files []FileCandidate, readFile func(string) ([]byte, error), query string, opts Options, cfg ScanConfig, progress func(done, total int)) Result {
	result := Result{Query: query}
	if len(files) == 0 || query == "" {
		return result
	}

	if cfg.Limit <= 0 {
		cfg.Limit = DefaultLimit
	}
	if cfg.PerFile <= 0 {
		cfg.PerFile = DefaultPerFile
	}
	if cfg.ReplaceCeil <= 0 {
		cfg.ReplaceCeil = DefaultReplaceCeil
	}
	if cfg.MaxFileBytes <= 0 {
		cfg.MaxFileBytes = DefaultMaxFileBytes
	}
	if cfg.MaxTextRunes <= 0 {
		cfg.MaxTextRunes = DefaultTextRunes
	}

	m := CompileMatcher(query, opts)
	if !m.Valid || m.Err != "" || m.Empty {
		return result
	}

	limitStopped := false
	perFileStopped := false

search:
	for fileIndex, candidate := range files {
		if progress != nil {
			progress(fileIndex, len(files))
		}
		if candidate.Skip {
			continue
		}

		if ctx.Err() != nil {
			result.Truncated = perFileStopped
			result.Note = CancelNote

			return FinishResult(result)
		}

		if candidate.Excluded {
			result.Skipped.Ignored++
			continue
		}

		if syntax.IsImagePath(candidate.Path) {
			result.Skipped.Binary++
			continue
		}

		if candidate.Oversized {
			result.Skipped.Large++
			continue
		}

		raw, err := readFile(candidate.Path)
		if err != nil {
			result.Skipped.ReadErr++
			continue
		}

		if len(raw) > cfg.MaxFileBytes {
			result.Skipped.Large++
			continue
		}

		text, ok := decodeFile(raw, cfg.Decode)
		if !ok {
			result.Skipped.Binary++
			continue
		}

		if filelimit.Classify(int64(len(raw)), text) != filelimit.Editable {
			result.Skipped.Large++
			continue
		}

		fileHits := 0

		for lineIndex, rawLine := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			if ctx.Err() != nil {
				result.Truncated = perFileStopped
				result.Note = CancelNote

				return FinishResult(result)
			}

			line := []rune(scm.ExpandTabs(rawLine))
			spans := m.SpansInLine(line)
			if len(spans) == 0 {
				continue
			}

			for _, span := range spans {
				if result.Total >= cfg.ReplaceCeil {
					result.Capped = true

					break search
				}

				result.Total++

				if len(result.Hits) >= cfg.Limit {
					limitStopped = true
					continue
				}

				if fileHits >= cfg.PerFile {
					perFileStopped = true
					continue
				}

				result.Hits = append(result.Hits, BuildHit(candidate.Path, lineIndex+1, line, span.Start, span.End, cfg.MaxTextRunes))
				fileHits++
			}
		}
	}

	if progress != nil {
		progress(len(files), len(files))
	}

	result.Truncated = limitStopped || perFileStopped
	result.Note = SearchNote(limitStopped, perFileStopped, cfg.Limit, cfg.PerFile)

	return FinishResult(result)
}

// SearchNote describes why a pass stopped before its last match.
func SearchNote(limitStopped, perFileStopped bool, limit, perFile int) string {
	var notes []string

	if limitStopped {
		notes = append(notes, fmt.Sprintf("Showing the first %d matches; more were found.", limit))
	}

	if perFileStopped {
		if perFile <= 0 {
			perFile = DefaultPerFile
		}
		notes = append(notes, fmt.Sprintf("Some files have more than %d matches.", perFile))
	}

	return strings.Join(notes, " ")
}

// FinishResult orders the hits and counts the distinct files they came from.
func FinishResult(result Result) Result {
	sort.Slice(result.Hits, func(i, j int) bool {
		a, b := result.Hits[i], result.Hits[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}

		if a.Line != b.Line {
			return a.Line < b.Line
		}

		return a.Col < b.Col
	})

	for i, hit := range result.Hits {
		if i == 0 || hit.Path != result.Hits[i-1].Path {
			result.Files++
		}
	}

	return result
}

// IsBinary reports whether the first 8 KiB block contains a NUL byte.
func IsBinary(raw []byte) bool {
	const probe = 8192

	if len(raw) > probe {
		raw = raw[:probe]
	}

	for _, b := range raw {
		if b == 0 {
			return true
		}
	}

	return false
}

// SkipExt reports whether a file is binary or an archive. Supported images
// (PNG, JPEG, GIF, SVG) are deliberately absent.
func SkipExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".7z", ".a", ".apk", ".avi", ".bmp", ".bz2", ".class", ".db", ".dll",
		".dylib", ".exe", ".gz", ".ico", ".jar", ".m4a", ".mkv", ".mov", ".mp3",
		".mp4", ".o", ".ogg", ".otf", ".pdf", ".so", ".sqlite", ".tar", ".tgz",
		".ttf", ".wav", ".webm", ".webp", ".woff", ".woff2", ".xz", ".zip":
		return true
	}

	return false
}

// IsHiddenExcluded reports whether a slash-separated relative path has a hidden
// filename other than .gitignore or .env.example.
func IsHiddenExcluded(rel string) bool {
	base := rel
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		base = rel[i+1:]
	}
	return strings.HasPrefix(base, ".") && base != ".gitignore" && base != ".env.example"
}
