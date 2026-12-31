package testexplorer

import (
	"bytes"
	"fmt"
	"strings"
)

const (
	maxEventLine    = 1 << 20  // longest event line that is parsed
	maxResultOutput = 64 << 10 // retained output of one result
	maxRunOutput    = 8 << 20  // retained output of one run before shedding
	maxFailures     = 20
)

// retained keeps the head and the tail of a stream, at most limit bytes: a
// third for the head and up to two thirds for the tail, which is trimmed in
// batches to avoid copying on every line.
type retained struct {
	head    strings.Builder
	tail    []byte
	dropped int
}

func (r *retained) add(s string, limit int) {
	third := limit / 3
	if len(r.tail) == 0 && r.dropped == 0 && r.head.Len() < third {
		n := min(third-r.head.Len(), len(s))
		r.head.WriteString(s[:n])
		s = s[n:]
	}
	r.tail = append(r.tail, s...)
	if len(r.tail) > 2*third {
		r.dropped += len(r.tail) - third
		r.tail = append(r.tail[:0], r.tail[len(r.tail)-third:]...)
	}
}

func (r *retained) size() int { return r.head.Len() + len(r.tail) }

func (r *retained) text() (string, bool) {
	if r.dropped == 0 {
		return r.head.String() + string(r.tail), false
	}
	return r.head.String() + fmt.Sprintf("\n... [output truncated: %d bytes omitted] ...\n", r.dropped) + string(r.tail), true
}

// lineWriter splits a stream into lines without ever holding more than
// maxEventLine bytes. A longer line is delivered cut, marked as overlong.
type lineWriter struct {
	buf      []byte
	overlong bool
	line     func(line []byte, overlong bool)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if room := maxEventLine - len(w.buf); len(chunk) > room {
			chunk, w.overlong = chunk[:room], true
		}
		w.buf = append(w.buf, chunk...)
		if i < 0 {
			break
		}
		p = p[i+1:]
		w.flush()
	}
	return n, nil
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 || w.overlong {
		w.line(w.buf, w.overlong)
	}
	w.buf, w.overlong = w.buf[:0], false
}
