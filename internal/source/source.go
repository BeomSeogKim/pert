// Package source holds source files and byte spans (S1, D3, D13).
package source

import (
	"fmt"
	"unicode/utf8"
)

// File is one source file under its logical path (G25).
type File struct {
	Path  string // logical path, e.g. "app/src/codec/hot.pert"
	Bytes []byte // original bytes; offsets index into this
}

// Span is a half-open range of original byte offsets in one file (D3).
type Span struct {
	File  *File
	Start int
	End   int
}

// Pos returns the one-based line and the one-based column, counted in
// Unicode scalars with a tab counting as one, of a byte offset (D13).
// A CRLF pair ends a line like LF. An offset past the end is clamped.
func (f *File) Pos(off int) (line, col int) {
	if off > len(f.Bytes) {
		off = len(f.Bytes)
	}
	line, col = 1, 1
	for i := 0; i < off; {
		b := f.Bytes[i]
		if b == '\n' {
			line, col = line+1, 1
			i++
			continue
		}
		_, size := utf8.DecodeRune(f.Bytes[i:])
		if b == '\r' && i+1 < len(f.Bytes) && f.Bytes[i+1] == '\n' {
			i++ // the LF that follows ends the line
			continue
		}
		col++
		i += size
	}
	return line, col
}

// At renders the start of the span as "path:line:col" (D13).
func (s Span) At() string {
	line, col := s.File.Pos(s.Start)
	return fmt.Sprintf("%s:%d:%d", s.File.Path, line, col)
}
