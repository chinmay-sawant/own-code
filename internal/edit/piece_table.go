package edit

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

type pieceSource uint8

const (
	pieceOrig pieceSource = iota
	pieceAdd
)

type piece struct {
	src        pieceSource
	start      int
	byteLen    int
	runeLen    int
	lineBreaks int
}

type lineEntry struct {
	byteStart int
	byteLen   int
	runeStart int
	runeLen   int
}

var newlineByte = []byte{'\n'}
var crlfBytes = []byte("\r\n")

// PieceTable is an immutable-original + append-only-add text buffer backed by
// a piece list and a lazy line-offset cache.
//
// Line endings are normalized from CRLF ("\r\n") to LF ("\n") on construction
// and on inserted text. Unlike Buffer (which strips and re-appends a trailing
// newline sentinel), PieceTable preserves exact text and trailing-newline
// presence so Edit.Apply and SelectionLines match identically: an empty buffer
// has LineCount() == 1 with Line(0) == "", and "a\n" has two lines ("a", "").
type PieceTable struct {
	orig            []byte
	add             []byte
	pieces          []piece
	totalBytes      int
	totalRunes      int
	totalLineBreaks int
	lines           []lineEntry
	linesValid      bool
	cachedText      string
	textValid       bool
}

// NewPieceTable builds a PieceTable from raw bytes, normalizing CRLF to LF.
func NewPieceTable(raw []byte) *PieceTable {
	return newPieceTableFromNormalized(normalizeCRLFBytes(raw))
}

func newPieceTableFromNormalized(orig []byte) *PieceTable {
	pt := &PieceTable{
		orig: orig,
	}

	if len(orig) > 0 {
		runes := utf8.RuneCount(orig)
		breaks := bytes.Count(orig, newlineByte)
		pt.pieces = []piece{{
			src:        pieceOrig,
			start:      0,
			byteLen:    len(orig),
			runeLen:    runes,
			lineBreaks: breaks,
		}}
		pt.totalBytes = len(orig)
		pt.totalRunes = runes
		pt.totalLineBreaks = breaks
	}

	return pt
}

// Text returns the full buffer contents as a string.
func (pt *PieceTable) Text() string {
	if pt == nil || pt.totalBytes == 0 {
		return ""
	}
	if pt.textValid {
		return pt.cachedText
	}

	var s string
	if len(pt.pieces) == 1 {
		s = string(pt.pieceBytes(pt.pieces[0]))
	} else {
		var b strings.Builder
		b.Grow(pt.totalBytes)
		for _, p := range pt.pieces {
			b.Write(pt.pieceBytes(p))
		}
		s = b.String()
	}

	pt.cachedText = s
	pt.textValid = true

	return s
}

// Bytes returns a fresh copy of the full buffer contents.
func (pt *PieceTable) Bytes() []byte {
	if pt == nil || pt.totalBytes == 0 {
		return []byte{}
	}

	out := make([]byte, pt.totalBytes)
	off := 0
	for _, p := range pt.pieces {
		b := pt.pieceBytes(p)
		copy(out[off:], b)
		off += len(b)
	}

	return out
}

// RuneLen returns the total number of runes in the buffer.
func (pt *PieceTable) RuneLen() int {
	if pt == nil {
		return 0
	}

	return pt.totalRunes
}

// ByteLen returns the total number of UTF-8 bytes in the buffer.
func (pt *PieceTable) ByteLen() int {
	if pt == nil {
		return 0
	}

	return pt.totalBytes
}

// LineCount returns the number of lines in the buffer (always >= 1).
func (pt *PieceTable) LineCount() int {
	if pt == nil {
		return 1
	}

	return pt.totalLineBreaks + 1
}

// Line returns the text of the zero-based line at index without its line break,
// or "" if index is out of range.
func (pt *PieceTable) Line(index int) string {
	if pt == nil || index < 0 || index >= pt.LineCount() {
		return ""
	}

	pt.ensureLineCache()
	le := pt.lines[index]

	return pt.sliceBytesRange(le.byteStart, le.byteStart+le.byteLen)
}

// Lines returns all lines in the buffer without their line breaks.
func (pt *PieceTable) Lines() []string {
	if pt == nil || pt.totalBytes == 0 {
		return []string{""}
	}

	return strings.Split(pt.Text(), "\n")
}

// Slice returns the substring spanning [startRune, endRune), clamped to [0, RuneLen()].
func (pt *PieceTable) Slice(startRune, endRune int) string {
	if pt == nil || pt.totalRunes == 0 {
		return ""
	}

	startRune = ClampPos(startRune, pt.totalRunes)
	endRune = ClampPos(endRune, pt.totalRunes)
	if endRune <= startRune {
		return ""
	}

	var b strings.Builder
	curRune := 0

	for _, p := range pt.pieces {
		pEnd := curRune + p.runeLen
		if pEnd <= startRune {
			curRune = pEnd
			continue
		}
		if curRune >= endRune {
			break
		}

		localStart := startRune - curRune
		if localStart < 0 {
			localStart = 0
		}

		localEnd := endRune - curRune
		if localEnd > p.runeLen {
			localEnd = p.runeLen
		}

		chunk := pt.pieceBytes(p)
		sb := byteOffsetForRune(chunk, p.runeLen, localStart)
		eb := sb + byteOffsetForRune(chunk[sb:], p.runeLen-localStart, localEnd-localStart)

		if startRune >= curRune && endRune <= pEnd {
			return string(chunk[sb:eb])
		}

		b.Write(chunk[sb:eb])
		curRune = pEnd
	}

	return b.String()
}

// Insert inserts text at runePos (clamped to [0, RuneLen()]).
func (pt *PieceTable) Insert(runePos int, text string) {
	pt.replaceRange(runePos, runePos, text)
}

// Delete removes the runes in [startRune, endRune) (clamped to [0, RuneLen()]).
func (pt *PieceTable) Delete(startRune, endRune int) {
	pt.replaceRange(startRune, endRune, "")
}

// Replace replaces [startRune, endRune) with text (clamped to [0, RuneLen()]).
func (pt *PieceTable) Replace(startRune, endRune int, text string) {
	pt.replaceRange(startRune, endRune, text)
}

// Apply applies e to the piece table.
func (pt *PieceTable) Apply(e Edit) {
	pt.replaceRange(e.Start, e.End, e.Text)
}

// OffsetAtLineCol returns the rune offset for a zero-based (line, col) point,
// clamped to valid bounds (matching SelectionLines / OffsetAtPoint).
func (pt *PieceTable) OffsetAtLineCol(line, col int) int {
	if pt == nil {
		return 0
	}

	pt.ensureLineCache()
	line = ClampPos(line, len(pt.lines)-1)
	le := pt.lines[line]
	col = ClampPos(col, le.runeLen)

	return le.runeStart + col
}

// LineColAtOffset returns the zero-based (line, col) rune position for runeOffset,
// clamped to [0, RuneLen()] (matching PointForOffset).
func (pt *PieceTable) LineColAtOffset(runeOffset int) (line, col int) {
	if pt == nil {
		return 0, 0
	}

	pt.ensureLineCache()
	runeOffset = ClampPos(runeOffset, pt.totalRunes)

	lo, hi := 0, len(pt.lines)-1
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if pt.lines[mid].runeStart <= runeOffset {
			lo = mid
		} else {
			hi = mid - 1
		}
	}

	return lo, runeOffset - pt.lines[lo].runeStart
}

func (pt *PieceTable) replaceRange(startRune, endRune int, text string) {
	if pt == nil {
		return
	}

	text = normalizeCRLFString(text)
	startRune = ClampPos(startRune, pt.totalRunes)
	endRune = ClampPos(endRune, pt.totalRunes)
	if endRune < startRune {
		endRune = startRune
	}

	if startRune == endRune && text == "" {
		return
	}

	// Fast path: coalesce sequential inserts at the tail of the add buffer.
	if startRune == endRune && len(text) > 0 && pt.tryCoalesceInsert(startRune, text) {
		return
	}

	var insPiece piece
	inserted := len(text) == 0
	if !inserted {
		addStart := len(pt.add)
		pt.add = append(pt.add, text...)
		insPiece = piece{
			src:        pieceAdd,
			start:      addStart,
			byteLen:    len(text),
			runeLen:    utf8.RuneCountInString(text),
			lineBreaks: strings.Count(text, "\n"),
		}
	}

	next := make([]piece, 0, len(pt.pieces)+2)
	curRune := 0

	for _, p := range pt.pieces {
		pEnd := curRune + p.runeLen
		switch {
		case pEnd <= startRune:
			next = append(next, p)
		case curRune >= endRune:
			if !inserted {
				next = append(next, insPiece)
				inserted = true
			}
			next = append(next, p)
		default:
			if startRune > curRune {
				next = append(next, pt.prefixPiece(p, startRune-curRune))
			}
			if !inserted {
				next = append(next, insPiece)
				inserted = true
			}
			if endRune < pEnd {
				next = append(next, pt.suffixPiece(p, endRune-curRune))
			}
		}

		curRune = pEnd
	}

	if !inserted {
		next = append(next, insPiece)
	}

	pt.pieces = next
	pt.recomputeTotals()
	pt.linesValid = false
	pt.textValid = false
	pt.cachedText = ""
}

func (pt *PieceTable) tryCoalesceInsert(runePos int, text string) bool {
	curRune := 0
	for i := range pt.pieces {
		p := &pt.pieces[i]
		pEnd := curRune + p.runeLen
		if pEnd == runePos {
			if p.src == pieceAdd && p.start+p.byteLen == len(pt.add) {
				pt.add = append(pt.add, text...)
				insRunes := utf8.RuneCountInString(text)
				insBreaks := strings.Count(text, "\n")
				p.byteLen += len(text)
				p.runeLen += insRunes
				p.lineBreaks += insBreaks
				pt.totalBytes += len(text)
				pt.totalRunes += insRunes
				pt.totalLineBreaks += insBreaks
				pt.linesValid = false
				pt.textValid = false
				pt.cachedText = ""

				return true
			}

			return false
		}
		if pEnd > runePos {
			return false
		}
		curRune = pEnd
	}

	return false
}

func (pt *PieceTable) recomputeTotals() {
	bytesTotal, runesTotal, breaksTotal := 0, 0, 0
	for _, p := range pt.pieces {
		bytesTotal += p.byteLen
		runesTotal += p.runeLen
		breaksTotal += p.lineBreaks
	}

	pt.totalBytes = bytesTotal
	pt.totalRunes = runesTotal
	pt.totalLineBreaks = breaksTotal
}

func (pt *PieceTable) prefixPiece(p piece, localRunes int) piece {
	b := pt.pieceBytes(p)
	byteOff := byteOffsetForRune(b, p.runeLen, localRunes)
	breaks := 0
	if p.lineBreaks > 0 {
		if byteOff <= p.byteLen-byteOff {
			breaks = bytes.Count(b[:byteOff], newlineByte)
		} else {
			breaks = p.lineBreaks - bytes.Count(b[byteOff:], newlineByte)
		}
	}

	return piece{
		src:        p.src,
		start:      p.start,
		byteLen:    byteOff,
		runeLen:    localRunes,
		lineBreaks: breaks,
	}
}

func (pt *PieceTable) suffixPiece(p piece, localRunes int) piece {
	b := pt.pieceBytes(p)
	byteOff := byteOffsetForRune(b, p.runeLen, localRunes)
	breaks := 0
	if p.lineBreaks > 0 {
		if p.byteLen-byteOff <= byteOff {
			breaks = bytes.Count(b[byteOff:], newlineByte)
		} else {
			breaks = p.lineBreaks - bytes.Count(b[:byteOff], newlineByte)
		}
	}

	return piece{
		src:        p.src,
		start:      p.start + byteOff,
		byteLen:    p.byteLen - byteOff,
		runeLen:    p.runeLen - localRunes,
		lineBreaks: breaks,
	}
}

func (pt *PieceTable) endsWithNewline() bool {
	if pt == nil || pt.totalBytes == 0 {
		return false
	}

	for i := len(pt.pieces) - 1; i >= 0; i-- {
		p := pt.pieces[i]
		if p.byteLen == 0 {
			continue
		}

		b := pt.pieceBytes(p)
		return b[len(b)-1] == '\n'
	}

	return false
}

func (pt *PieceTable) setCachedText(s string) {
	if pt == nil {
		return
	}

	if pt.totalBytes == 0 {
		pt.cachedText = ""
		pt.textValid = false
		return
	}

	pt.cachedText = s
	pt.textValid = true
}

func (pt *PieceTable) equalsString(s string) bool {
	if pt == nil || pt.totalBytes == 0 {
		return s == ""
	}
	if pt.totalBytes != len(s) {
		return false
	}
	if pt.textValid {
		return pt.cachedText == s
	}

	off := 0
	for _, p := range pt.pieces {
		b := pt.pieceBytes(p)
		if string(b) != s[off:off+len(b)] {
			return false
		}
		off += len(b)
	}

	return true
}

func (pt *PieceTable) pieceBytes(p piece) []byte {
	if p.src == pieceOrig {
		return pt.orig[p.start : p.start+p.byteLen]
	}

	return pt.add[p.start : p.start+p.byteLen]
}

func (pt *PieceTable) sliceBytesRange(startByte, endByte int) string {
	if endByte <= startByte {
		return ""
	}

	if len(pt.pieces) == 1 {
		return string(pt.pieceBytes(pt.pieces[0])[startByte:endByte])
	}

	var b strings.Builder
	curByte := 0

	for _, p := range pt.pieces {
		pEnd := curByte + p.byteLen
		if pEnd <= startByte {
			curByte = pEnd
			continue
		}
		if curByte >= endByte {
			break
		}

		localStart := startByte - curByte
		if localStart < 0 {
			localStart = 0
		}

		localEnd := endByte - curByte
		if localEnd > p.byteLen {
			localEnd = p.byteLen
		}

		chunk := pt.pieceBytes(p)
		if startByte >= curByte && endByte <= pEnd {
			return string(chunk[localStart:localEnd])
		}

		b.Write(chunk[localStart:localEnd])
		curByte = pEnd
	}

	return b.String()
}

func (pt *PieceTable) ensureLineCache() {
	if pt.linesValid {
		return
	}

	need := pt.totalLineBreaks + 1
	if cap(pt.lines) < need {
		pt.lines = make([]lineEntry, 0, need)
	} else {
		pt.lines = pt.lines[:0]
	}

	curByteStart, curRuneStart := 0, 0
	curBytePos, curRunePos := 0, 0

	for _, p := range pt.pieces {
		if p.lineBreaks == 0 {
			curBytePos += p.byteLen
			curRunePos += p.runeLen
			continue
		}

		b := pt.pieceBytes(p)
		pos := 0
		for {
			nl := bytes.IndexByte(b[pos:], '\n')
			if nl < 0 {
				rem := b[pos:]
				curBytePos += len(rem)
				curRunePos += utf8.RuneCount(rem)
				break
			}

			seg := b[pos : pos+nl]
			segRunes := utf8.RuneCount(seg)
			curBytePos += len(seg)
			curRunePos += segRunes

			pt.lines = append(pt.lines, lineEntry{
				byteStart: curByteStart,
				byteLen:   curBytePos - curByteStart,
				runeStart: curRuneStart,
				runeLen:   curRunePos - curRuneStart,
			})

			curBytePos++
			curRunePos++
			curByteStart = curBytePos
			curRuneStart = curRunePos
			pos += nl + 1
		}
	}

	pt.lines = append(pt.lines, lineEntry{
		byteStart: curByteStart,
		byteLen:   curBytePos - curByteStart,
		runeStart: curRuneStart,
		runeLen:   curRunePos - curRuneStart,
	})
	pt.linesValid = true
}

func byteOffsetForRune(b []byte, pieceRuneLen, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	if runeOff >= pieceRuneLen {
		return len(b)
	}
	if pieceRuneLen == len(b) {
		return runeOff
	}

	pos := 0
	for i := 0; i < runeOff; i++ {
		_, w := utf8.DecodeRune(b[pos:])
		pos += w
	}

	return pos
}

func normalizeCRLFBytes(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}

	if !bytes.Contains(raw, crlfBytes) {
		out := make([]byte, len(raw))
		copy(out, raw)
		return out
	}

	out := make([]byte, 0, len(raw))
	pos := 0
	for {
		idx := bytes.Index(raw[pos:], crlfBytes)
		if idx < 0 {
			out = append(out, raw[pos:]...)
			break
		}
		out = append(out, raw[pos:pos+idx]...)
		out = append(out, '\n')
		pos += idx + len(crlfBytes)
	}

	return out
}

func normalizeCRLFBytesEnsureTrailingNL(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}

	if !bytes.Contains(raw, crlfBytes) {
		extra := 0
		if raw[len(raw)-1] != '\n' {
			extra = 1
		}
		out := make([]byte, len(raw)+extra)
		copy(out, raw)
		if extra == 1 {
			out[len(raw)] = '\n'
		}
		return out
	}

	out := make([]byte, 0, len(raw)+1)
	pos := 0
	for {
		idx := bytes.Index(raw[pos:], crlfBytes)
		if idx < 0 {
			out = append(out, raw[pos:]...)
			break
		}
		out = append(out, raw[pos:pos+idx]...)
		out = append(out, '\n')
		pos += idx + len(crlfBytes)
	}
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}

	return out
}

func normalizeCRLFString(s string) string {
	if !strings.Contains(s, "\r\n") {
		return s
	}

	return strings.ReplaceAll(s, "\r\n", "\n")
}
