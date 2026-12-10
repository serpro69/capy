package terminal

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

const displayTestSecret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"

func TestQuotedField(t *testing.T) {
	for _, value := range []string{"", "plain label", `say "hi" \ there`, "tab\there", "界界"} {
		if got := QuotedField(value, 512); got != strconv.Quote(value) {
			t.Errorf("short value %q rendered as %s", value, got)
		}
	}
	// A value whose finished form exactly fills the budget is not clipped.
	if got := QuotedField(strings.Repeat("a", 510), 512); len(got) != 512 || strings.Contains(got, "…") {
		t.Errorf("exact fit was clipped: %d bytes", len(got))
	}
	for name, value := range map[string]string{
		"ascii":             strings.Repeat("a", 2000),
		"multibyte":         strings.Repeat("界", 700),
		"expanding escapes": strings.Repeat(`"\`, 700),
		"controls":          strings.Repeat("\x1b[31m\n", 300),
		"format runes":      strings.Repeat("\u202e\u2028x", 300),
		"invalid UTF-8":     strings.Repeat("a\xff", 700),
		"one byte over":     strings.Repeat("a", 511),
	} {
		t.Run(name, func(t *testing.T) {
			for _, limit := range []int{160, 512} {
				got := QuotedField(value, limit)
				if len(got) > limit || len(got) < limit-12 {
					t.Fatalf("finished field is %d bytes for a %d-byte budget", len(got), limit)
				}
				if !utf8.ValidString(got) || strings.ContainsAny(got, "\x1b\n\r\u202e\u2028") {
					t.Fatalf("field is not one safe line: %q", got)
				}
				body, ok := strings.CutSuffix(got, `…"`)
				if !ok {
					t.Fatalf("clipped field lacks its ellipsis and quote: %s", got)
				}
				// Every kept escape sequence is whole: the text still unquotes.
				if _, err := strconv.Unquote(body + `"`); err != nil {
					t.Fatalf("clipped field split an escape sequence: %v in %s", err, got)
				}
			}
		})
	}
	// The complete value is redacted before the cut.
	for _, value := range []string{displayTestSecret + strings.Repeat("x", 600), strings.Repeat("x", 495) + displayTestSecret + "tail"} {
		got := QuotedField(value, 512)
		if len(got) > 512 || strings.Contains(got, "ghp_") {
			t.Errorf("secret survived at the cutoff: %s", got)
		}
	}
	if got := QuotedField(displayTestSecret, 512); !strings.Contains(got, "[REDACTED_SECRET]") {
		t.Errorf("secret not redacted: %s", got)
	}
}

func TestPreviewLines(t *testing.T) {
	if lines := PreviewLines("", 500); lines != nil {
		t.Errorf("empty body produced lines: %q", lines)
	}
	body := "first\r\nsecond\u2028third\u2029fourth\x1b[31m\ttab\n" + strings.Repeat("界", 400) + "TAIL"
	lines := PreviewLines(body, 500)
	joined := strings.Join(lines, "\n")
	if len(joined) > 500 || !utf8.ValidString(joined) || !strings.HasSuffix(joined, "…") || strings.Contains(joined, "TAIL") {
		t.Fatalf("preview is unbounded or invalid: %d bytes", len(joined))
	}
	if len(lines) != 3 || lines[0] != "first\uFFFD" || lines[1] != "second\uFFFDthird\uFFFDfourth\uFFFD[31m\ttab" {
		t.Fatalf("line breaks or controls survived: %q", lines[:min(len(lines), 2)])
	}
	// Bidirectional controls cannot reorder a framed line. Their replacements
	// can be longer than the originals, so the bound is checked on the result.
	bidi := strings.Repeat("\u202eevil\u2066x\u2069\u200f\u061c", 80)
	joined = strings.Join(PreviewLines(bidi, 500), "\n")
	if len(joined) > 500 || len(joined) < 490 || !utf8.ValidString(joined) || strings.ContainsAny(joined, "\u202e\u2066\u2069\u200f\u061c") {
		t.Fatalf("bidirectional controls survived or broke the bound: %d bytes", len(joined))
	}
	// A secret that straddles the cutoff is redacted on the whole body first.
	for _, line := range PreviewLines(strings.Repeat("x", 490)+displayTestSecret, 500) {
		if strings.Contains(line, "ghp_") {
			t.Fatal("secret prefix survived the cutoff")
		}
	}
}

func TestBoundedText(t *testing.T) {
	for name, input := range map[string]string{
		"boundary":  strings.Repeat("a", 1500),
		"multibyte": strings.Repeat("界", 1500),
		"secret":    strings.Repeat("x", 1490) + displayTestSecret,
		"controls":  strings.Repeat("\x1b\x00", 1000),
	} {
		got := BoundedText(input, 1500)
		if len(got) > 1500 || !utf8.ValidString(got) || strings.Contains(got, "ghp_") || strings.ContainsAny(got, "\x1b\x00") {
			t.Errorf("%s: unsafe or unbounded text (%d bytes)", name, len(got))
		}
	}
	if got := BoundedText("kept\n\tlines", 100); got != "kept\n\tlines" {
		t.Errorf("newline or tab changed: %q", got)
	}
}

func TestEscapeText(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"plain text is returned unchanged", "line one\n\tindented — ünïcode 界\n", "line one\n\tindented — ünïcode 界\n"},
		{"OSC 52 clipboard write", "a\x1b]52;c;ZXZpbA==\x07b", `a\x1b]52;c;ZXZpbA==\ab`},
		{"clear screen and cursor home", "\x1b[2J\x1b[H", `\x1b[2J\x1b[H`},
		{"colour", "\x1b[31mFAIL\x1b[0m", `\x1b[31mFAIL\x1b[0m`},
		{"8-bit CSI", "a\u009b2Jb", `a\u009b2Jb`},
		{"backspace, delete and NUL", "a\bb\x7fc\x00d", `a\bb\x7fc\x00d`},
		{"carriage return overwrites a line", "safe text\rEVIL", `safe text\rEVIL`},
		{"CRLF line endings become LF", "one\r\ntwo\r\n", "one\ntwo\n"},
		{"a trailing carriage return is dropped", "one\r", "one"},
		{"invalid UTF-8", "a\xffb\x9bc", "a�b�c"},
		{"format characters are kept", "👨‍💻 ‏שלום", "👨‍💻 ‏שלום"},
		{"empty", "", ""},
	} {
		if got := EscapeText(tc.in); got != tc.want {
			t.Errorf("%s: EscapeText(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
	// Whatever the input, nothing but newline and tab is left to act on a terminal.
	for _, in := range []string{"\x1b]0;title\x07", "\x1bP+q\x1b\\", strings.Repeat("\x1b[5n", 64), "\x00\x01\x02\x03\x04\x05\x06\x0b\x0c\x0e\x0f\x7f\u0085"} {
		for _, r := range EscapeText(in) {
			if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0)) {
				t.Errorf("EscapeText(%q) left control %U", in, r)
			}
		}
	}
	if got := EscapeText(EscapeText("a\x1bb")); got != `a\x1bb` {
		t.Errorf("EscapeText is not idempotent: %q", got)
	}
}
