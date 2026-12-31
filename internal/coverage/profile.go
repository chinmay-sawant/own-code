// Package coverage ingests Go cover profiles and explains them against exact
// source snapshots, without depending on the UI.
package coverage

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Mode is the cover mode named in a profile header.
type Mode string

// Cover modes.
const (
	ModeSet    Mode = "set"
	ModeCount  Mode = "count"
	ModeAtomic Mode = "atomic"
)

// MaxProfileBytes is the largest profile that is read.
const MaxProfileBytes = 64 << 20

// Record is one profile line. Lines and columns are 1-based, columns count
// bytes and the end is exclusive.
type Record struct {
	File      string // import path plus file name, exactly as written
	StartLine int
	StartCol  int
	EndLine   int
	EndCol    int
	NumStmt   int
	Count     uint64
}

// Profile is a parsed cover profile.
type Profile struct {
	Mode    Mode
	Records []Record
}

// ParseError says which profile line was rejected and why.
type ParseError struct {
	Line   int
	Reason string
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("cover profile line %d: %s", e.Line, e.Reason)
}

// Parse reads a whole profile. Any bad line rejects the profile.
func Parse(data []byte) (*Profile, error) {
	if len(data) == 0 {
		return nil, &ParseError{1, "profile is empty; the run probably stopped before writing it"}
	}
	if len(data) > MaxProfileBytes {
		return nil, &ParseError{1, "profile is larger than 64 MiB; narrow the run scope"}
	}
	lines := strings.Split(string(data), "\n")
	// go test ends every line with a newline, so a missing one means the file
	// was cut, possibly inside the last count.
	if lines[len(lines)-1] != "" {
		return nil, &ParseError{len(lines), "truncated record (no final newline); rerun with coverage"}
	}
	lines = lines[:len(lines)-1]
	mode, ok := strings.CutPrefix(strings.TrimSuffix(lines[0], "\r"), "mode: ")
	p := &Profile{Mode: Mode(mode)}
	if !ok {
		return nil, &ParseError{1, `missing "mode:" header`}
	}
	if p.Mode != ModeSet && p.Mode != ModeCount && p.Mode != ModeAtomic {
		return nil, &ParseError{1, fmt.Sprintf("unsupported mode %q (want set, count or atomic)", mode)}
	}
	for i, line := range lines[1:] {
		r, reason := parseRecord(strings.TrimSuffix(line, "\r"))
		if reason == "" && p.Mode == ModeSet && r.Count > 1 {
			reason = "count above 1 in set mode"
		}
		if reason != "" {
			return nil, &ParseError{i + 2, reason}
		}
		p.Records = append(p.Records, r)
	}
	return p, nil
}

func parseRecord(line string) (Record, string) {
	var r Record
	const shape = `truncated or malformed record, want "file:line.col,line.col statements count"`
	colon := strings.LastIndexByte(line, ':')
	if colon <= 0 {
		return r, shape
	}
	r.File = line[:colon]
	fields := strings.Split(line[colon+1:], " ")
	if len(fields) != 3 {
		return r, shape
	}
	start, end, ok := strings.Cut(fields[0], ",")
	sl, sc, ok1 := strings.Cut(start, ".")
	el, ec, ok2 := strings.Cut(end, ".")
	if !ok || !ok1 || !ok2 {
		return r, shape
	}
	for _, n := range []struct {
		text string
		dst  *int
		min  uint64
		name string
	}{
		{sl, &r.StartLine, 1, "start line"},
		{sc, &r.StartCol, 1, "start column"},
		{el, &r.EndLine, 1, "end line"},
		{ec, &r.EndCol, 1, "end column"},
		{fields[1], &r.NumStmt, 0, "statement count"},
	} {
		v, err := strconv.ParseUint(n.text, 10, 64)
		switch {
		case err != nil:
			return r, numberError(n.name, n.text, err)
		case v > math.MaxInt32:
			return r, fmt.Sprintf("%s %s overflows", n.name, n.text)
		case v < n.min:
			return r, fmt.Sprintf("%s must be at least %d", n.name, n.min)
		}
		*n.dst = int(v)
	}
	count, err := strconv.ParseUint(fields[2], 10, 64)
	if err != nil {
		return r, numberError("hit count", fields[2], err)
	}
	r.Count = count
	if r.EndLine < r.StartLine || (r.EndLine == r.StartLine && r.EndCol < r.StartCol) {
		return r, "reversed range: block ends before it starts"
	}
	return r, ""
}

func numberError(name, text string, err error) string {
	switch {
	case strings.HasPrefix(text, "-"):
		return name + " is negative: " + text
	case strings.Contains(err.Error(), "out of range"):
		return name + " overflows: " + text
	}
	return fmt.Sprintf("%s is not a number: %q", name, text)
}
