package search

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestCompileMatcherAndMatchLines(t *testing.T) {
	t.Parallel()

	m := CompileMatcher("  needle  ", Options{})
	if !m.Valid || m.Empty || m.Err != "" {
		t.Fatalf("unexpected matcher: %+v", m)
	}
	hits := MatchLines("a.txt", "\tNeedle here\nother\nneedle needle\n", m, DefaultTextRunes)
	if len(hits) != 3 {
		t.Fatalf("hits = %d, want 3: %+v", len(hits), hits)
	}
	if hits[0].Col != 5 || hits[0].Match != "Needle" || hits[0].Text != "    Needle here" {
		t.Fatalf("hit 0 = %+v", hits[0])
	}

	ww := CompileMatcher("cat", Options{Case: true, WholeWord: true})
	wwHits := MatchLines("a.txt", "cat scatter cat", ww, DefaultTextRunes)
	if len(wwHits) != 2 || wwHits[0].Col != 1 || wwHits[1].Col != 13 {
		t.Fatalf("whole word hits = %+v", wwHits)
	}

	re := CompileMatcher(`foo(\d+)`, Options{Regex: true})
	reHits := MatchLines("a.txt", "FOO12 bar", re, DefaultTextRunes)
	if len(reHits) != 1 || reHits[0].Match != "FOO12" {
		t.Fatalf("regex hits = %+v", reHits)
	}
	if got := re.ExpandReplacement("FOO12", "x$1"); got != "x12" {
		t.Fatalf("ExpandReplacement = %q, want x12", got)
	}

	bad := CompileMatcher("[unclosed", Options{Regex: true})
	if bad.Valid || bad.Err == "" {
		t.Fatalf("expected error for invalid regex, got %+v", bad)
	}
}

func TestScanFilesCapsAndFilters(t *testing.T) {
	t.Parallel()

	files := []FileCandidate{
		{Path: "b.txt"},
		{Path: "a.txt"},
		{Path: "ignored.txt", Excluded: true},
		{Path: "logo.png"},
		{Path: "big.txt", Oversized: true},
		{Path: "bin.dat"},
		{Path: "missing.txt"},
	}
	data := map[string][]byte{
		"a.txt":   []byte(strings.Repeat("needle\n", 10)),
		"b.txt":   []byte("needle\n"),
		"bin.dat": []byte("needle\x00binary"),
	}
	readFile := func(p string) ([]byte, error) {
		b, ok := data[p]
		if !ok {
			return nil, fmt.Errorf("missing %s", p)
		}
		return b, nil
	}

	res := ScanFiles(context.Background(), files, readFile, "needle", Options{Case: true}, ScanConfig{Limit: 20, PerFile: 8}, nil)
	if res.Files != 2 || len(res.Hits) != 9 || !res.Truncated {
		t.Fatalf("res = %+v", res)
	}
	if res.Skipped.Ignored != 1 || res.Skipped.Binary != 2 || res.Skipped.Large != 1 || res.Skipped.ReadErr != 1 {
		t.Fatalf("skipped = %+v", res.Skipped)
	}
	if res.Hits[0].Path != "a.txt" || res.Hits[8].Path != "b.txt" {
		t.Fatalf("hits not sorted: %+v", res.Hits)
	}

	groups := GroupHits(res.Hits)
	if len(groups) != 2 || groups[0].Path != "a.txt" || len(groups[0].Hits) != 8 || groups[1].Path != "b.txt" {
		t.Fatalf("groups = %+v", groups)
	}
}

func TestScanFilesCancel(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res := ScanFiles(ctx, []FileCandidate{{Path: "a.txt"}}, func(string) ([]byte, error) {
		return []byte("needle\n"), nil
	}, "needle", Options{}, ScanConfig{}, nil)

	if res.Note != CancelNote {
		t.Fatalf("note = %q, want %q", res.Note, CancelNote)
	}
}

func TestParseRipgrepJSONLineAndHits(t *testing.T) {
	t.Parallel()

	line := []byte(`{"type":"match","data":{"path":{"text":"./pkg/a.go"},"lines":{"text":"\tconst x = 1\n"},"line_number":4,"submatches":[{"match":{"text":"const"},"start":1,"end":6}]}}`)
	m, ok := ParseRipgrepJSONLine(line)
	if !ok {
		t.Fatal("ParseRipgrepJSONLine returned false")
	}
	if m.Path != "pkg/a.go" || m.LineNumber != 4 || m.LineText != "\tconst x = 1" {
		t.Fatalf("match = %+v", m)
	}

	hits, stopped := RipgrepJSONHits(m, 0, DefaultPerFile, 0, DefaultLimit, DefaultTextRunes)
	if stopped || len(hits) != 1 {
		t.Fatalf("hits = %+v stopped=%v", hits, stopped)
	}
	if hits[0].Col != 5 || hits[0].Match != "const" || hits[0].Text != "    const x = 1" {
		t.Fatalf("hit = %+v", hits[0])
	}

	if _, ok := ParseRipgrepJSONLine([]byte(`{"type":"begin","data":{}}`)); ok {
		t.Fatal("non-match JSON should return false")
	}
}

func TestParseRipgrepVimgrepLine(t *testing.T) {
	t.Parallel()

	rel, lineNo, colNo, text, ok := ParseRipgrepVimgrepLine("./dir/f.go:12:5:\tfoo bar")
	if !ok || rel != "dir/f.go" || lineNo != 12 || colNo != 5 || text != "\tfoo bar" {
		t.Fatalf("got (%q, %d, %d, %q, %v)", rel, lineNo, colNo, text, ok)
	}

	if _, _, _, _, ok := ParseRipgrepVimgrepLine("dir/f.go:bad:1:text"); ok {
		t.Fatal("expected parse failure for non-numeric line")
	}
}

func TestSkipExtAndHiddenExcluded(t *testing.T) {
	t.Parallel()

	if SkipExt("logo.png") {
		t.Fatal("supported image should not be skipped")
	}
	if !SkipExt("app.exe") || !SkipExt("bundle.zip") {
		t.Fatal("binary/archive should be skipped")
	}
	if IsHiddenExcluded(".gitignore") || IsHiddenExcluded("sub/.env.example") {
		t.Fatal(".gitignore and .env.example should remain searchable")
	}
	if !IsHiddenExcluded(".DS_Store") || !IsHiddenExcluded("sub/.hidden") {
		t.Fatal("other dotfiles should be excluded")
	}
}
