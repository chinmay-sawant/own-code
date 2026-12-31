package undolog

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

// The file is magic, a version byte, the body, then the SHA-256 of all of it.
// The body is path, both digests, draft generation, then each stack as a count
// and records. Integers are uvarints; strings are length-prefixed.
const (
	magic      = "OCUNDO"
	version    = 1
	headerSize = len(magic) + 1

	maxRecords = 1000    // per stack
	maxCursors = 1 << 16 // selections in one history
	maxPath    = 4096
	maxName    = 64 // encoding and line-ending names
)

var (
	// ErrVersion reports an entry written by another version. It is left alone.
	ErrVersion = errors.New("undo history was written by another version")
	errDamaged = errors.New("damaged undo history")
)

func appendString(b []byte, s string) []byte {
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

func appendInt(b []byte, n int) []byte { return binary.AppendUvarint(b, uint64(n)) }

func encodeRecord(r Record) ([]byte, error) {
	cs := r.Cursors
	bad := r.Apply.Start < 0 || r.Apply.End < r.Apply.Start || r.Apply.End > math.MaxInt32 ||
		!utf8.ValidString(r.Apply.Text) || r.Caret < 0 || r.Anchor < 0 || cs.Primary < 0 ||
		(cs.Primary > 0 && cs.Primary >= len(cs.Selections)) ||
		(r.Format != nil && (len(r.Format.Encoding) > maxName || len(r.Format.EOL) > maxName))
	for _, s := range cs.Selections {
		bad = bad || s.Anchor < 0 || s.Caret < 0
	}
	if bad {
		return nil, errors.New("invalid undo record")
	}
	b := appendInt(appendInt(nil, r.Apply.Start), r.Apply.End)
	b = appendString(b, r.Apply.Text)
	b = appendInt(appendInt(b, r.Caret), r.Anchor)
	b = appendInt(appendInt(b, len(cs.Selections)), cs.Primary)
	for _, s := range cs.Selections {
		b = appendInt(appendInt(b, s.Anchor), s.Caret)
	}
	if r.Format == nil {
		return append(b, 0), nil
	}
	return appendString(appendString(append(b, 1), r.Format.Encoding), r.Format.EOL), nil
}

// encode serializes h in at most limit bytes. It takes records outward from the
// current state, alternating stacks, and cuts a stack at its first record that
// does not fit, so the oldest go first and what remains is contiguous. It
// returns nil when no record fits.
func encode(h History, limit int64) ([]byte, error) {
	if h.Path == "" || len(h.Path) > maxPath {
		return nil, errors.New("invalid undo history path")
	}
	head := appendString(append([]byte(magic), version), h.Path)
	head = append(append(head, h.TextDigest[:]...), h.SavedDigest[:]...)
	head = binary.AppendUvarint(head, h.DraftGeneration)

	room := limit - int64(len(head)+sha256.Size+2*binary.MaxVarintLen16)
	cursors := maxCursors
	stacks := [2][]Record{h.Undo, h.Redo}
	var kept [2][][]byte // nearest first
	var full [2]bool
	for depth := 0; depth < maxRecords; depth++ {
		for side, stack := range stacks {
			if full[side] || depth >= len(stack) {
				continue
			}
			r := stack[len(stack)-1-depth]
			// Checked before encoding, so a huge record is never copied.
			if int64(len(r.Apply.Text)) > room || len(r.Cursors.Selections) > cursors {
				full[side] = true
				continue
			}
			b, err := encodeRecord(r)
			if err != nil {
				return nil, err
			}
			if int64(len(b)) > room {
				full[side] = true
				continue
			}
			room -= int64(len(b))
			cursors -= len(r.Cursors.Selections)
			kept[side] = append(kept[side], b)
		}
	}
	if len(kept[0])+len(kept[1]) == 0 {
		return nil, nil
	}
	for _, records := range kept {
		head = appendInt(head, len(records))
		for i := len(records) - 1; i >= 0; i-- {
			head = append(head, records[i]...)
		}
	}
	sum := sha256.Sum256(head)
	return append(head, sum[:]...), nil
}

// decode checks the header and checksum, then parses the body.
func decode(data []byte) (History, error) {
	if len(data) < headerSize || string(data[:len(magic)]) != magic {
		return History{}, errDamaged
	}
	if data[len(magic)] != version {
		return History{}, ErrVersion
	}
	end := len(data) - sha256.Size
	if end < headerSize {
		return History{}, errDamaged
	}
	if sum := sha256.Sum256(data[:end]); !bytes.Equal(sum[:], data[end:]) {
		return History{}, errDamaged
	}
	return decodeBody(data[headerSize:end])
}

// reader consumes a body. The first failure sticks, and no allocation exceeds
// the bytes present or the limits above.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) uint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.bad, r.b = true, nil
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) int(limit int) int {
	v := r.uint()
	if v > uint64(limit) {
		r.bad, r.b = true, nil
		return 0
	}
	return int(v)
}

func (r *reader) take(n int) []byte {
	if n > len(r.b) {
		r.bad, r.b = true, nil
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) string(limit int) string {
	s := string(r.take(r.int(limit))) // a copy, detached from the file buffer
	r.bad = r.bad || !utf8.ValidString(s)
	return s
}

func decodeBody(body []byte) (History, error) {
	r := &reader{b: body}
	h := History{Path: r.string(maxPath)}
	copy(h.TextDigest[:], r.take(sha256.Size))
	copy(h.SavedDigest[:], r.take(sha256.Size))
	h.DraftGeneration = r.uint()
	cursors := maxCursors
	for _, stack := range []*[]Record{&h.Undo, &h.Redo} {
		for n := r.int(maxRecords); n > 0 && !r.bad; n-- {
			rec := Record{Apply: edit.Edit{Start: r.int(math.MaxInt32), End: r.int(math.MaxInt32)}}
			rec.Apply.Text = r.string(len(r.b))
			rec.Caret, rec.Anchor = r.int(math.MaxInt32), r.int(math.MaxInt32)
			count := r.int(cursors)
			cursors -= count
			rec.Cursors.Primary = r.int(max(count-1, 0))
			for ; count > 0 && !r.bad; count-- {
				rec.Cursors.Selections = append(rec.Cursors.Selections,
					edit.TextSelection{Anchor: r.int(math.MaxInt32), Caret: r.int(math.MaxInt32)})
			}
			if r.int(1) == 1 {
				rec.Format = &Format{Encoding: r.string(maxName), EOL: r.string(maxName)}
			}
			r.bad = r.bad || rec.Apply.End < rec.Apply.Start
			*stack = append(*stack, rec)
		}
	}
	if r.bad || len(r.b) != 0 || h.Path == "" {
		return History{}, errDamaged
	}
	return h, nil
}
