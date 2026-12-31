package coverage

import (
	"bytes"
	"errors"
	"go/scanner"
	"go/token"
	"slices"
	"sort"
	"unicode/utf8"
)

// tabCells is how many cells the editor draws for a tab.
const tabCells = 4

// Pos is an editor position. Line is 1-based. Col counts runes from 0, as in
// the edit buffer. Display counts cells from 0 with tabs expanded, as drawn.
type Pos struct {
	Line    int
	Col     int
	Display int
}

// Block is one instrumented range. End is exclusive.
type Block struct {
	Start, End Pos
	Statements int
	Count      uint64
}

// State says how a line ran. Blank, comment-only, brace-only and
// uninstrumented lines are all NotInstrumented.
type State uint8

// Line states. Mixed is Covered|Missed.
const (
	NotInstrumented State = iota
	Covered
	Missed
	Mixed
)

// Line is the lookup entry of one source line.
type Line struct {
	State State
	Hits  uint64 // highest hit count of the blocks with code on the line
}

var errMismatch = errors.New("profile positions do not fit this source")

type source struct {
	text   []byte
	starts []int    // byte offset of each line
	code   [][2]int // byte ranges of tokens other than braces and semicolons
}

func newSource(text []byte) *source {
	s := &source{text: text, starts: []int{0}}
	for i, c := range text {
		if c == '\n' {
			s.starts = append(s.starts, i+1)
		}
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(text))
	var sc scanner.Scanner
	sc.Init(file, text, nil, 0) // mode 0 skips comments
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			return s
		}
		if tok == token.SEMICOLON || tok == token.LBRACE || tok == token.RBRACE {
			continue
		}
		from := file.Offset(pos)
		n := len(lit)
		if n == 0 {
			n = len(tok.String())
		}
		if tok == token.STRING && text[from] == '`' {
			// The literal drops carriage returns, so measure the source.
			if end := bytes.IndexByte(text[from+1:], '`'); end >= 0 {
				n = end + 2
			}
		}
		s.code = append(s.code, [2]int{from, min(from+n, len(text))})
	}
}

// offset turns a 1-based line and byte column into a byte offset.
func (s *source) offset(line, col int) (int, error) {
	if line > len(s.starts) {
		return 0, errMismatch
	}
	off := s.starts[line-1] + col - 1
	end := len(s.text)
	if line < len(s.starts) {
		end = s.starts[line] - 1
	}
	if off > end || (off < len(s.text) && !utf8.RuneStart(s.text[off])) {
		return 0, errMismatch
	}
	return off, nil
}

func (s *source) pos(off int) Pos {
	line := sort.SearchInts(s.starts, off+1) // lines starting at or before off
	before := s.text[s.starts[line-1]:off]
	col := utf8.RuneCount(before)
	return Pos{line, col, col + (tabCells-1)*bytes.Count(before, []byte("\t"))}
}

// apply fills f's blocks, line table and missed positions from records sorted
// by position.
func (f *File) apply(s *source, records []Record) error {
	lines := len(s.starts)
	if len(s.text) > 0 && s.text[len(s.text)-1] == '\n' {
		lines--
	}
	f.lines = make([]Line, lines)
	for _, r := range records {
		from, err := s.offset(r.StartLine, r.StartCol)
		if err != nil {
			return err
		}
		to, err := s.offset(r.EndLine, r.EndCol)
		if err != nil {
			return err
		}
		f.Blocks = append(f.Blocks, Block{s.pos(from), s.pos(to), r.NumStmt, r.Count})
		if r.NumStmt == 0 {
			continue
		}
		f.Total.add(r.NumStmt, r.Count > 0)
		state := Missed
		if r.Count > 0 {
			state = Covered
		}
		i, _ := slices.BinarySearchFunc(s.code, from, func(c [2]int, off int) int { return c[1] - off - 1 })
		for first := true; i < len(s.code) && s.code[i][0] < to; i++ {
			start := max(s.code[i][0], from)
			if first && state == Missed {
				f.missed = append(f.missed, s.pos(start))
			}
			first = false
			for n := s.pos(start).Line; n <= s.pos(min(s.code[i][1], to)-1).Line && n <= lines; n++ {
				l := &f.lines[n-1]
				l.State |= state
				l.Hits = max(l.Hits, r.Count)
			}
		}
	}
	return nil
}

// Line returns the entry of a 1-based line in constant time.
func (f *File) Line(n int) Line {
	if f == nil || n < 1 || n > len(f.lines) {
		return Line{}
	}
	return f.lines[n-1]
}

// BlocksOn returns the blocks touching a line, for tooltips. The slice is part
// of the report and must not be changed.
func (f *File) BlocksOn(line int) []Block {
	if f == nil {
		return nil
	}
	// Blocks are sorted and do not overlap, so ends are sorted too.
	i := sort.Search(len(f.Blocks), func(i int) bool {
		e := f.Blocks[i].End
		return e.Line > line || (e.Line == line && e.Col > 0)
	})
	j := i
	for j < len(f.Blocks) && f.Blocks[j].Start.Line <= line {
		j++
	}
	return f.Blocks[i:j]
}

func comparePos(a Pos, line, col int) int {
	if a.Line != line {
		return a.Line - line
	}
	return a.Col - col
}

// NextMissed returns the first missed block after line and rune column,
// without wrapping.
func (f *File) NextMissed(line, col int) (Pos, bool) {
	i := sort.Search(len(f.missed), func(i int) bool { return comparePos(f.missed[i], line, col) > 0 })
	if i == len(f.missed) {
		return Pos{}, false
	}
	return f.missed[i], true
}

// PrevMissed returns the last missed block before line and rune column.
func (f *File) PrevMissed(line, col int) (Pos, bool) {
	i := sort.Search(len(f.missed), func(i int) bool { return comparePos(f.missed[i], line, col) >= 0 })
	if i == 0 {
		return Pos{}, false
	}
	return f.missed[i-1], true
}
