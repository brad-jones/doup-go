package src

import (
	"bytes"
	"strings"
)

func isBlank(s string) bool { return strings.TrimSpace(s) == "" }

// trimNewline drops the line ending git ends its output with.
func trimNewline(stdout []byte) []byte { return bytes.TrimRight(stdout, "\r\n") }
