package cmdutil

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Card titles, comments, names and the rest of what people and agents type are
// stored as written, and a terminal acts on some of it: an escape sequence can
// move the cursor, erase or recolour text, or retitle the window, and a
// bidirectional override reorders what is shown. Clean is the one place that
// removes them from what the CLI prints for people. Stored text and --json
// output are not changed: JSON escapes control characters itself.

// ownSequences are the colour sequences the CLI writes itself (the status
// colours of a card line, bold, dim and reset). They pass; any other escape
// sequence loses its escape byte, so what is left reads as plain text.
var ownSequences = []string{"\x1b[0m", "\x1b[1m", "\x1b[2m", "\x1b[31m", "\x1b[32m", "\x1b[33m"}

// Clean returns s without control characters other than newline and tab (the
// C0 and C1 ranges, DEL and the carriage return), without Unicode format
// characters (bidirectional controls among them, but not the joiners and the
// visible Arabic number signs), and without bytes that are not UTF-8. The CLI's own colour sequences stay.
func Clean(s string) string {
	if !needsCleaning(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if n := ownSequenceAt(s[i:]); n > 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r != utf8.RuneError || size != 1) && !hidden(r) {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// needsCleaning is false for plain ASCII text, the common case.
func needsCleaning(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 && c != '\n' && c != '\t' || c >= 0x7f {
			return true
		}
	}
	return false
}

func ownSequenceAt(s string) int {
	for _, q := range ownSequences {
		if strings.HasPrefix(s, q) {
			return len(q)
		}
	}
	return 0
}

// hidden reports whether r is dropped: a control character that is not a
// newline or a tab, the line and paragraph separators, or a Unicode format
// character (category Cf: bidirectional controls, zero-width spaces, tag
// characters, the byte order mark). The zero-width joiner and non-joiner stay:
// Persian, Indic scripts and emoji sequences need them. So do the few format
// characters that are visible signs, such as the Arabic number sign.
func hidden(r rune) bool {
	switch {
	case r == '\n' || r == '\t', r == '\u200c', r == '\u200d':
		return false
	case r < 0x20, r >= 0x7f && r <= 0x9f, r == '\u2028', r == '\u2029':
		return true
	}
	return unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r)
}

// cleaningWriter cleans each write; the printers write whole lines.
type cleaningWriter struct{ w io.Writer }

// Write cleans p and reports len(p) written, so a caller does not retry the
// bytes that were dropped.
func (c cleaningWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(c.w, Clean(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
