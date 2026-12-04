package terminal

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/serpro69/capy/internal/sanitize"
)

const (
	ellipsis    = "…"
	replacement = "\uFFFD"
)

// BoundedText prepares untrusted stored text for display within maxBytes,
// including any ellipsis. Known secrets are redacted on the complete value
// before anything is cut, so a cutoff cannot hide the end of a credential from
// the redactor. Invalid UTF-8 and control characters other than newline and
// tab become U+FFFD; nothing is deleted. Long text keeps a prefix ending on a
// rune boundary.
func BoundedText(s string, maxBytes int) string {
	return clip(safeText(s, isUnsafeControl), maxBytes)
}

// PreviewLines returns the lines of a bounded preview of untrusted stored
// text. The lines together, with the newlines between them and any ellipsis,
// stay within maxBytes. Beyond BoundedText's rules, Unicode line and paragraph
// separators and bidirectional controls become U+FFFD: every line break in
// the result is a newline the caller can frame as content, and stored text
// cannot reorder the line around that frame.
func PreviewLines(s string, maxBytes int) []string {
	// Replace before clipping: a replacement can be longer than its rune.
	s = clip(safeText(s, func(r rune) bool {
		return isUnsafeControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control)
	}), maxBytes)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func isUnsafeControl(r rune) bool {
	return unicode.IsControl(r) && r != '\n' && r != '\t'
}

// safeText redacts the complete value, then replaces invalid UTF-8 and every
// rune the predicate rejects with U+FFFD.
func safeText(s string, unsafe func(rune) bool) string {
	s = strings.ToValidUTF8(sanitize.StripSecrets(s), replacement)
	return strings.Map(func(r rune) rune {
		if unsafe(r) {
			return utf8.RuneError
		}
		return r
	}, s)
}

// clip keeps a prefix of valid UTF-8 text ending on a rune boundary, with an
// ellipsis, when the text exceeds maxBytes.
func clip(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes - len(ellipsis)
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + ellipsis
}

// QuotedField renders untrusted metadata as one double-quoted line whose
// finished text, including the quotes, every escape sequence and any ellipsis,
// stays within maxBytes. Known secrets are redacted on the complete value
// first. Quotes, backslashes, controls and other non-printable runes are
// escaped as strconv.Quote does; invalid UTF-8 becomes U+FFFD. A long value
// keeps a prefix of whole runes and whole escape sequences.
//
// maxBytes must leave room for the quotes and the ellipsis (five bytes).
func QuotedField(s string, maxBytes int) string {
	s = strings.ToValidUTF8(sanitize.StripSecrets(s), replacement)
	if quoted := strconv.Quote(s); len(quoted) <= maxBytes {
		return quoted
	}
	budget := maxBytes - len(`""`) - len(ellipsis)
	var b strings.Builder
	b.WriteByte('"')
	used := 0
	for _, r := range s {
		unit := strconv.Quote(string(r))
		unit = unit[1 : len(unit)-1]
		if used+len(unit) > budget {
			break
		}
		b.WriteString(unit)
		used += len(unit)
	}
	b.WriteString(ellipsis)
	b.WriteByte('"')
	return b.String()
}
