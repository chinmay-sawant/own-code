package app

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Names of the text encodings a document can carry. The BOM variants write
// their byte order mark again on save; the plain UTF-16 names are files that
// were detected without one.
const (
	encUTF8       = "UTF-8"
	encUTF8BOM    = "UTF-8 BOM"
	encUTF16LEBOM = "UTF-16 LE BOM"
	encUTF16BEBOM = "UTF-16 BE BOM"
	encUTF16LE    = "UTF-16 LE"
	encUTF16BE    = "UTF-16 BE"
	encLatin1     = "Latin-1"

	eolLF   = "LF"
	eolCRLF = "CRLF"
	eolCR   = "CR"
)

// detectEOL picks the dominant line ending of raw text. A file with no line
// break reports LF.
func detectEOL(text string) string {
	crlf := strings.Count(text, "\r\n")
	lf := strings.Count(text, "\n") - crlf
	cr := strings.Count(text, "\r") - crlf

	switch {
	case crlf > lf && crlf >= cr:
		return eolCRLF
	case cr > lf && cr > crlf:
		return eolCR
	default:
		return eolLF
	}
}

// guessUTF16 recognizes UTF-16 without a byte order mark: mostly-ASCII text
// leaves a zero in every other byte and none in the rest.
func guessUTF16(raw []byte) (string, bool) {
	if len(raw) < 4 || len(raw)%2 != 0 {
		return "", false
	}

	probe := raw
	if len(probe) > 8192 {
		probe = probe[:8192]
	}

	var even, odd int

	for i, b := range probe {
		if b != 0 {
			continue
		}

		if i%2 == 0 {
			even++
		} else {
			odd++
		}
	}

	pairs := len(probe) / 2

	switch {
	case odd*4 >= pairs && even == 0:
		return encUTF16LE, true
	case even*4 >= pairs && odd == 0:
		return encUTF16BE, true
	}

	return "", false
}

func decodeUTF16(raw []byte, bigEndian bool) string {
	units := make([]uint16, 0, len(raw)/2)

	for i := 0; i+1 < len(raw); i += 2 {
		if bigEndian {
			units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
		} else {
			units = append(units, uint16(raw[i+1])<<8|uint16(raw[i]))
		}
	}

	return string(utf16.Decode(units))
}

// decodeText turns file bytes into LF-separated UTF-8 text and reports the
// encoding and line ending it came from. ok is false for binary content.
func decodeText(raw []byte) (text, enc, eol string, ok bool) {
	var body string

	switch {
	case bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}):
		enc, body = encUTF8BOM, string(raw[3:])
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		enc, body = encUTF16LEBOM, decodeUTF16(raw[2:], false)
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		enc, body = encUTF16BEBOM, decodeUTF16(raw[2:], true)
	default:
		if guess, found := guessUTF16(raw); found {
			enc, body = guess, decodeUTF16(raw, guess == encUTF16BE)

			break
		}

		if isBinary(raw) {
			return "", "", "", false
		}

		if utf8.Valid(raw) {
			enc, body = encUTF8, string(raw)

			break
		}

		runes := make([]rune, len(raw))
		for i, b := range raw {
			runes[i] = rune(b)
		}

		enc, body = encLatin1, string(runes)
	}

	eol = detectEOL(body)
	body = strings.ReplaceAll(body, "\r\n", "\n")

	if eol == eolCR {
		body = strings.ReplaceAll(body, "\r", "\n")
	}

	return body, enc, eol, true
}

// encodeText is the inverse of decodeText: LF text back to the file's line
// ending and encoding.
func encodeText(text, enc, eol string) ([]byte, error) {
	switch eol {
	case eolCRLF:
		text = strings.ReplaceAll(text, "\n", "\r\n")
	case eolCR:
		text = strings.ReplaceAll(text, "\n", "\r")
	}

	switch enc {
	case encUTF8BOM:
		return append([]byte{0xEF, 0xBB, 0xBF}, text...), nil
	case encUTF16LEBOM, encUTF16BEBOM, encUTF16LE, encUTF16BE:
		big := enc == encUTF16BEBOM || enc == encUTF16BE
		withBOM := enc == encUTF16LEBOM || enc == encUTF16BEBOM
		units := utf16.Encode([]rune(text))
		out := make([]byte, 0, len(units)*2+2)

		if withBOM {
			if big {
				out = append(out, 0xFE, 0xFF)
			} else {
				out = append(out, 0xFF, 0xFE)
			}
		}

		for _, u := range units {
			if big {
				out = append(out, byte(u>>8), byte(u))
			} else {
				out = append(out, byte(u), byte(u>>8))
			}
		}

		return out, nil
	case encLatin1:
		out := make([]byte, 0, len(text))

		for _, r := range text {
			if r > 0xFF {
				return nil, fmt.Errorf("%q does not fit Latin-1; convert to UTF-8 first", r)
			}

			out = append(out, byte(r))
		}

		return out, nil
	}

	return []byte(text), nil
}

// encodeForDisk applies the stored encoding and line ending of path to text.
// A file with no stored format (new or unread) is written as UTF-8 with LF.
func (w *workspace) encodeForDisk(path string, text []byte) ([]byte, error) {
	meta := w.ByPath[path]
	if meta == nil || (meta.Encoding == "" && meta.EOL == "") {
		return text, nil
	}

	enc, eol := meta.Encoding, meta.EOL
	if enc == "" {
		enc = encUTF8
	}

	if enc == encUTF8 && (eol == "" || eol == eolLF) {
		return text, nil
	}

	return encodeText(string(text), enc, eol)
}

// convertibleEncodings are the targets the palette offers.
var convertibleEncodings = []string{encUTF8, encUTF8BOM, encUTF16LEBOM, encUTF16BEBOM, encLatin1}

const (
	paletteCmdEncodingPfx = "encoding-set:"
	paletteCmdEOLPfx      = "eol-set:"
)

// encodingCatalog lists the conversion commands.
func encodingCatalog() []paletteRow {
	var rows []paletteRow

	for _, enc := range convertibleEncodings {
		rows = append(rows, paletteRow{
			Cmd:  paletteCmdEncodingPfx + enc,
			Name: "Encoding: Convert to " + enc,
			Dir:  "Save the active file as " + enc + " (takes effect on save)",
		})
	}

	for _, eol := range []string{eolLF, eolCRLF} {
		rows = append(rows, paletteRow{
			Cmd:  paletteCmdEOLPfx + eol,
			Name: "End of Line: Convert to " + eol,
			Dir:  "Save the active file with " + eol + " line endings (takes effect on save)",
		})
	}

	return rows
}

// setFileFormat changes the saved encoding or line ending of the active file
// and marks it unsaved. The text itself is already Unicode, so only the next
// save differs.
func (a *App) setFileFormat(ctx context.Context, enc, eol string) {
	path := a.activeDocPath()
	if path == "" || a.ws == nil {
		a.showToast("info", "No file", "Open a text file first.")

		return
	}

	meta := a.ws.ByPath[path]
	if meta == nil || a.ws.Sample {
		a.showToast("info", "Read-only", "This file cannot be converted.")

		return
	}

	if enc == encLatin1 {
		if text := a.docText(path); strings.ContainsFunc(text, func(r rune) bool { return r > 0xFF }) {
			a.showToast("error", "Cannot convert to Latin-1", "The file holds characters Latin-1 cannot store.")

			return
		}
	}

	if enc != "" {
		meta.Encoding = enc
	}

	if eol != "" {
		meta.EOL = eol
	}

	if doc := a.docs[path]; doc != nil {
		doc.Encoding, doc.EOL = meta.Encoding, meta.EOL
	}

	if a.edit != nil && a.edit.Path == path {
		a.edit.Dirty = true
	}
	a.setDirty(path, true)
	a.showToast("success", "Format changed", meta.Encoding+" · "+meta.EOL+" (save to apply)")
	a.refresh()
}

// docText is the current text of an open file, including unsaved edits.
func (a *App) docText(path string) string {
	if a.edit != nil && a.edit.Path == path {
		return a.edit.Text()
	}

	if doc := a.docs[path]; doc != nil {
		return strings.Join(doc.Lines, "\n")
	}

	return ""
}
