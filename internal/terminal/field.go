package terminal

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// EscapeField renders untrusted metadata on a single terminal line.
func EscapeField(value string) string {
	var b strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// EscapeText renders untrusted multi-line text for a terminal without
// redacting or shortening it. Control characters other than newline and tab
// are written as the visible escapes EscapeField uses, so stored text cannot
// drive the terminal: ESC becomes \x1b. A carriage return that ends a line is
// dropped. Invalid UTF-8 becomes U+FFFD. Format characters are kept, because
// emoji sequences and bidirectional text need them.
func EscapeText(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r == utf8.RuneError || isUnsafeControl(r) }) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		switch {
		case r == '\r' && (i+1 == len(s) || s[i+1] == '\n'):
		case isUnsafeControl(r):
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
