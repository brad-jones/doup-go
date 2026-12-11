package src

import (
	"bytes"
	"io"
	"strings"
)

// lineWriter calls fn with every complete line written to it, without its line ending. Flush passes on what's left.
type lineWriter struct {
	stream  Stream
	fn      func(Stream, string)
	partial []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	written := len(p)
	for {
		end := bytes.IndexByte(p, '\n')
		if end < 0 {
			w.partial = append(w.partial, p...)
			return written, nil
		}
		line := p[:end]
		if len(w.partial) > 0 {
			line = append(w.partial, line...)
			w.partial = w.partial[:0]
		}
		w.fn(w.stream, strings.TrimSuffix(string(line), "\r"))
		p = p[end+1:]
	}
}

// Flush passes on the last line, when it had no line ending.
func (w *lineWriter) Flush() {
	if len(w.partial) > 0 {
		w.fn(w.stream, strings.TrimSuffix(string(w.partial), "\r"))
		w.partial = nil
	}
}

// outputWriter is where a stream goes: dst, plus a lineWriter when fn is set. flush must be called once it's done.
func outputWriter(dst io.Writer, stream Stream, fn func(Stream, string)) (w io.Writer, flush func()) {
	if fn == nil {
		return dst, func() {}
	}
	lines := &lineWriter{stream: stream, fn: fn}
	if dst == nil {
		return lines, lines.Flush
	}
	return io.MultiWriter(dst, lines), lines.Flush
}
