package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sampleMarkdown = "# Heading\n\nSome **bold** text and a list:\n\n- one\n- two\n"

// currentGlamourRenderer reads the cached renderer under glamourMu, matching the
// production access discipline so the race detector stays clean even if these
// tests are ever parallelized.
func currentGlamourRenderer() *glamour.TermRenderer {
	glamourMu.Lock()
	defer glamourMu.Unlock()
	return glamourRenderer
}

// resetGlamourCache clears the cached renderer under the lock.
func resetGlamourCache() {
	glamourMu.Lock()
	defer glamourMu.Unlock()
	glamourRenderer = nil
	glamourWidth = 0
}

// User/assistant markdown is rendered through glamour:
// the result differs from the raw lipgloss wrap (proving glamour transformed
// it) while the textual content survives.
func TestRenderBody_GlamourStylesMarkdown(t *testing.T) {
	st := DefaultStyles()

	for _, role := range []string{vault.RoleUser, vault.RoleAssistant} {
		t.Run(role, func(t *testing.T) {
			got := renderBody(role, sampleMarkdown, st, 80)
			raw := wrapProse(sampleMarkdown, st.Body, 80)

			assert.NotEqual(t, strings.Join(raw, "\n"), strings.Join(got, "\n"),
				"glamour output should differ from the plain lipgloss wrap")

			joined := strings.Join(got, "\n")
			for _, word := range []string{"Heading", "bold", "one", "two"} {
				assert.Contains(t, joined, word, "glamour output should preserve content %q", word)
			}
		})
	}
}

// Non-markdown roles (tool output, system text) are left raw-wrapped, so
// code/log payloads aren't mangled by markdown rendering.
func TestRenderBody_GlamourFallsBackForNonMarkdownRoles(t *testing.T) {
	st := DefaultStyles()
	for _, role := range []string{vault.RoleTool, vault.RoleSystem} {
		t.Run(role, func(t *testing.T) {
			got := renderBody(role, sampleMarkdown, st, 80)
			want := wrapBody(sampleMarkdown, st.Body, 80)
			assert.Equal(t, want, got, "should fall back to wrapBody")
		})
	}
}

// A zero/negative width (the unwrapped contract, exercised before the first
// WindowSizeMsg) falls back to the escaped source, after its gutter, rather
// than driving glamour with an invalid wrap width.
func TestRenderBody_GlamourFallsBackOnZeroWidth(t *testing.T) {
	st := DefaultStyles()
	got := renderBody(vault.RoleAssistant, sampleMarkdown, st, 0)
	want := wrapProse(sampleMarkdown, st.Body, 0)
	assert.Equal(t, want, got)
}

// Observable behavior: the wrap width is honored, so a long paragraph wraps to
// more rows at a narrow width than at a wide one. This also exercises the
// width-keyed renderer rebuild (a stale cache would reuse the wrong width).
func TestRenderBody_GlamourHonorsWidth(t *testing.T) {
	st := DefaultStyles()
	long := "This is a single long paragraph of plain prose that should wrap across " +
		"several lines once the available rendering width gets small enough to force it."

	wide := renderBody(vault.RoleAssistant, long, st, 100)
	narrow := renderBody(vault.RoleAssistant, long, st, 20)

	assert.Greater(t, len(narrow), len(wide),
		"a narrower width should wrap the paragraph into more rows")
}

// The renderer is cached per width: a same-width call reuses the renderer; a
// new width rebuilds it. Building a TermRenderer per message would be far too
// costly during a re-wrap pass over a full transcript. This is a guard for that
// optimization (white-box, hence same-package).
func TestGlamourRender_CachesByWidth(t *testing.T) {
	resetGlamourCache()

	_, err := glamourRender(t.Context(), "hello", 80, markdownLook{})
	require.NoError(t, err)
	first := currentGlamourRenderer()
	require.NotNil(t, first)

	_, err = glamourRender(t.Context(), "world", 80, markdownLook{})
	require.NoError(t, err)
	assert.Same(t, first, currentGlamourRenderer(), "same width should reuse the cached renderer")

	_, err = glamourRender(t.Context(), "again", 40, markdownLook{})
	require.NoError(t, err)
	assert.NotSame(t, first, currentGlamourRenderer(), "a new width should rebuild the renderer")
}

func TestGlamourEncodedControlsStayInert(t *testing.T) {
	st := DefaultStyles()
	for name, body := range map[string]string{
		"prose":   "x &#x1b;]52;c;aGVsbG8=&#7; y",
		"heading": "# before &#27;[2J after",
		"table":   "| title |\n| --- |\n| &#x1B;[H |",
		"code":    "before `&#27;[31mtext&#27;[0m` after",
		"image":   "![alt&#27;[2J](image.png)",
		"link":    "[text&#27;[2J](https://example.org/&#27;[2J)",
		"style":   "before &#27;[31mRED&#27;[0m after",
	} {
		t.Run(name, func(t *testing.T) {
			for _, role := range []string{vault.RoleUser, vault.RoleAssistant} {
				got := renderBody(role, body, st, 80)
				if strings.Join(got, "\n") != strings.Join(wrapProse(body, st.Body, 80), "\n") {
					t.Errorf("%s: expected escaped source fallback", role)
				}
			}
		})
	}
}

// The renderer drops HTML tags and comments with no trace, and a transcript
// has them in ordinary text. Such a message is its escaped source, whose code
// and table lines stay whole. Code, cells and autolinks hold no dropped tag.
func TestHTMLIsNotDropped(t *testing.T) {
	st := DefaultStyles()
	for name, body := range map[string]string{
		"a type parameter": "Use Vec<String> and **this**.",
		"tags of a prompt": "<command-name>/model</command-name>\n<command-args>opus</command-args>",
		"a comment":        "Before <!-- why --> after.",
		"a block":          "<details>\nkept **text**\n</details>\n\nAfter.",
		"in a list":        "- one <b>two</b>",
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, wrapProse(body, st.Body, 80), renderBody(vault.RoleUser, body, st, 80))
		})
	}
	mixed := "A <T> and\n\n```go\n" + strings.Repeat("x", 90) + "\n```\n"
	rows, wide, failed := renderMarkdownBody(t.Context(), mixed, st, 40)
	require.False(t, failed)
	assert.Contains(t, drawnRows(rows), "  "+strings.Repeat("x", 90))
	assert.Len(t, wide, 1)
	for _, body := range []string{"- a `Vec<String>`", "- a < b and <https://example.com/u>", "- x\n\n```\n<b>\n```", "- x\n\n| a |\n|---|\n| <b> |"} {
		assert.Contains(t, strings.Join(renderBody(vault.RoleUser, body, st, 80), "\n"), "• ", "%q is rendered", body)
	}
}

// The renderer reads the text inside a strikethrough as one string and then
// decodes it, so markup between the pieces of a reference hides it from a
// check of the source. None of these may style text as the renderer does, and
// what is no such reference is rendered.
func TestJoinedReferencesStayInert(t *testing.T) {
	st := terminalStyles(t, true)
	for name, body := range map[string]string{
		"digits in emphasis":    "~~&#**27;**[8mhidden~~",
		"reference in emphasis": "~~&**#27;**[8mhidden~~",
		"behind a link":         "~~[&#](u)27;[8mhidden~~",
		"leading zero":          "~~&#0**27;**[8mhidden~~",
		"hexadecimal":           "~~&#x**1b;**[8mhidden~~",
		"one tilde":             "~&#**27;**[8mhidden~",
		"in a list":             "- ~~&#**27;**[8mhidden~~",
		"beside a table":        "| a | b |\n|---|---|\n| c | d |\n\n~~&#**27;**[8mhidden~~",
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, wrapProse(body, st.Body, 80), renderBody(vault.RoleAssistant, body, st, 80), "its escaped source")
		})
	}
	for body, want := range map[string]string{
		"~~R&#**68;**~~ & #1":   "RD & #1",
		"~~a & b~~ #2":          "a & b #2",
		"~~&amp;**#27;**~~ [8m": "&#27; [8m",
	} {
		rows := renderBody(vault.RoleAssistant, body, st, 80)
		assert.Equal(t, []string{want}, stripRows(rows))
		assert.Contains(t, rows[0], "\x1b[9m", "%q is struck through", body)
	}
}

func TestSafeMarkdownOutput(t *testing.T) {
	require.True(t, safeMarkdownOutput("界\n\t\x1b[1;38;5;123mstyled\x1b[0m"))
	for _, s := range []string{"\x1b", "\x1b[", "\x1b[1;", "\x1b[2J", "\x1b[?25l", "\x1b]52;c;payload\a", "\a", "\r", "\u009b", "\xff"} {
		if safeMarkdownOutput(s) {
			t.Error("unsafe renderer output accepted")
		}
	}
}

// With calls hidden, the prose of a message that calls split renders as one
// document: the fence is one code block, and a reference used before a call
// resolves against its definition after it. The same message with its calls
// shown keeps every fragment literal, and a call never passes through Markdown
// in either mode.
func TestReaderJoinedProse_GlamourRendersOneDocument(t *testing.T) {
	raw := jsonlLines(t, assistantLine("m", []map[string]any{
		textBlock("Intro.\n\n```go\nfirst()"), bashUse("c1", "echo **raw**"),
		textBlock("second()\n```\n\nSee [the docs][ref]."), bashUse("c2", "ls"),
		textBlock("Closing.\n\n[ref]: https://example.com/docs"),
	}))
	hidden := reflowed(t, newViewerModel(DefaultStyles(), 80, 30).loadSession(vault.Session{RawJSONL: raw}, nil))
	joined := ansi.Strip(hidden.active.content())
	for _, text := range []string{"Intro.", "first()", "second()", "the docs", "https://example.com/docs", "Closing."} {
		assert.Contains(t, joined, text)
	}
	for _, syntax := range []string{"```", "[ref]", "→"} {
		assert.NotContains(t, joined, syntax, "Markdown syntax is rendered and no call is shown")
	}

	full := ansi.Strip(hidden.setPrefs(fullTools).active.content())
	for _, literal := range []string{"```go", "→ Bash echo **raw**", "See [the docs][ref].", "[ref]: https://example.com/docs"} {
		assert.Contains(t, full, literal)
	}
}

// undimmed returns the first visible cell of a row that no faint attribute
// covers, or "" when the whole row is dim. It reads SGR parameters as a
// terminal does: 0 and an empty list reset, 2 dims and 22 ends it. The
// parameters of an extended color are skipped.
func undimmed(row string) string {
	faint := false
	for len(row) > 0 {
		rest, ok := strings.CutPrefix(row, "\x1b[")
		if !ok {
			r, n := utf8.DecodeRuneInString(row)
			if r != ' ' && !faint {
				return row[:n]
			}
			row = row[n:]
			continue
		}
		end := strings.IndexByte(rest, 'm')
		params := strings.Split(rest[:end], ";")
		for i := 0; i < len(params); i++ {
			switch params[i] {
			case "", "0", "22":
				faint = false
			case "2":
				faint = true
			case "38", "48", "58":
				if i+1 < len(params) && params[i+1] == "2" {
					i += 4
				} else {
					i += 2
				}
			}
		}
		row = rest[end+1:]
	}
	return ""
}

// Commentary keeps its Markdown and is dim throughout. The renderer ends its
// spans with the reset that subdued looks for, so no cell of its styled
// output is left at full intensity: prose, inline code, a list, a link, a
// highlighted fence and a table.
func TestSubduedCoversStyledMarkdown(t *testing.T) {
	assert.Equal(t, "b", undimmed("\x1b[2ma\x1b[0mb"), "the check itself sees a cell after a reset")
	assert.Equal(t, "b", undimmed("\x1b[2ma\x1b[38;2;0;22;0;22mb"))
	assert.Empty(t, undimmed("\x1b[2ma\x1b[38;2;0;22;0m b\x1b[38;5;0mc"))

	st := DefaultStyles()
	st.Progress = testFaint(t, true)
	renderer, err := glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(60))
	require.NoError(t, err)
	out, err := renderer.Render("# Plan\n\nChecking `main.go` and the **handlers**, then:\n\n- run the tests\n- read [the log](https://example.com/log)\n\n" +
		"```go\nfunc main() { println(\"hi\") }\n```\n\n| Check | Result |\n| --- | --- |\n| tests | passed |\n")
	require.NoError(t, err)
	require.True(t, safeMarkdownOutput(out))
	require.Contains(t, out, sgrReset, "the renderer styles its output")
	rows := strings.Split(strings.Trim(out, "\n"), "\n")
	dimmed := st.subdued(rows)
	require.Len(t, dimmed, len(rows))
	for i, row := range dimmed {
		assert.Empty(t, undimmed(row), "row %d: %q", i, row)
		assert.Equal(t, ansi.Strip(rows[i]), ansi.Strip(row), "dimming changes no text")
	}
	assert.NotEmpty(t, undimmed(strings.Join(rows, "")), "without it the same rows are at full intensity")
}
