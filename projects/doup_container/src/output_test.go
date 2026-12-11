package src

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

type line struct {
	stream Stream
	text   string
}

func TestLineWriterSplitsLinesAcrossWrites(t *testing.T) {
	var lines []line
	w := &lineWriter{stream: Stderr, fn: func(s Stream, text string) { lines = append(lines, line{s, text}) }}
	for _, chunk := range []string{"one\ntw", "o\r\n", "", "\nthr", "ee"} {
		n, err := w.Write([]byte(chunk))
		assert.NoError(t, err)
		assert.Equal(t, len(chunk), n)
	}
	assert.Equal(t, []line{{Stderr, "one"}, {Stderr, "two"}, {Stderr, ""}}, lines)
	w.Flush()
	assert.Equal(t, line{Stderr, "three"}, lines[len(lines)-1])
	w.Flush()
	assert.Len(t, lines, 4)
}

func TestOutputWriterCollectsAndCallsBack(t *testing.T) {
	var buffer bytes.Buffer
	var lines []line
	w, flush := outputWriter(&buffer, Stdout, func(s Stream, text string) { lines = append(lines, line{s, text}) })
	_, _ = w.Write([]byte("a\nb"))
	flush()
	assert.Equal(t, "a\nb", buffer.String())
	assert.Equal(t, []line{{Stdout, "a"}, {Stdout, "b"}}, lines)

	buffer.Reset()
	w, flush = outputWriter(&buffer, Stdout, nil)
	_, _ = w.Write([]byte("c\n"))
	flush()
	assert.Equal(t, "c\n", buffer.String())
}
