package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
)

// renderCall is one document the Markdown renderer was given, and the width
// it was asked to wrap at.
type renderCall struct {
	body  string
	width int
}

// watchRenders records every call of the Markdown renderer from here on.
func watchRenders(t *testing.T) *[]renderCall {
	t.Helper()
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	calls := []renderCall{}
	renderMarkdown = func(ctx context.Context, body string, width int, look markdownLook) (string, error) {
		calls = append(calls, renderCall{body, width})
		return renderer(ctx, body, width, look)
	}
	return &calls
}

// lexCall is one block of code the highlighter was given.
type lexCall struct{ language, code string }

// watchLexer records every block of code the highlighter is given from here
// on.
func watchLexer(t *testing.T) *[]lexCall {
	t.Helper()
	lexer := lexCode
	t.Cleanup(func() { lexCode = lexer })
	calls := []lexCall{}
	lexCode = func(language, code string) (chroma.Iterator, error) {
		calls = append(calls, lexCall{language, code})
		return lexer(language, code)
	}
	return &calls
}

const (
	// wideCode is a fence of two lines that are wider than 40 columns: one of
	// words between spaces, and one without a space that the renderer would
	// still break at its punctuation.
	wideCodeSpaced = "value := compute(alpha, beta, gamma, delta) + another(term) // END-CODE"
	wideCodePunct  = "items|more;words,here.and-there+again|still;going,on.to-the+END-PUNCT"
	wideCode       = "```go\n" + wideCodeSpaced + "\n" + wideCodePunct + "\n```"

	// wideTable has five columns with labelled headers, an empty cell, an
	// escaped delimiter and a sentinel in its last cell.
	wideTable = "| Name | Kind | Purpose | Owner | Notes |\n" +
		"|---|:-:|---|--:|---|\n" +
		"| alpha | reader | lays rows out | viewer | first-row-END |\n" +
		"| beta |  | `a \\| b` renders | frame | TABLE-END |"

	wideMessage = "Opening prose that is long enough to wrap at forty columns for sure.\n\n" + wideCode +
		"\n\nMiddle prose stays where it is.\n\n" + wideTable + "\n\nClosing prose."
)

// wideTableRows is wideTable as the reader draws it.
var wideTableRows = []string{
	"  Name    Kind   Purpose           Owner  Notes",
	"  ─────  ──────  ───────────────  ──────  ─────────────",
	"  alpha  reader  lays rows out    viewer  first-row-END",
	"  beta           `a | b` renders   frame  TABLE-END",
}

// wideTableStyledRows are their text where the terminal takes styling, which
// then stands for the backticks.
var wideTableStyledRows = []string{
	"  Name    Kind   Purpose         Owner  Notes",
	"  ─────  ──────  ─────────────  ──────  ─────────────",
	"  alpha  reader  lays rows out  viewer  first-row-END",
	"  beta           a | b renders   frame  TABLE-END",
}

// A document is laid out by its block structure, which is read once from the
// whole of it: a fence inside a longer fence is code, a link resolves against
// a definition that follows a table, and a block that cannot be cut out of
// its container leaves the document as escaped source. Code, tables and such
// a document never reach the renderer. Every code block and table is a region,
// whatever its width, and nothing else is.
func TestMarkdownBlocksAreKeptApart(t *testing.T) {
	st := DefaultStyles()
	const width = 40
	for _, tc := range []struct {
		name    string
		body    string
		rows    []string // the rows, when the case pins all of them
		holds   []string
		lacks   []string
		calls   []renderCall
		literal bool
		wide    []wideSpan
	}{
		{
			name:  "a fence inside a longer fence",
			body:  "Before.\n\n````md\n```go\ninner()\n```\n````\n\nAfter.",
			rows:  []string{"  Before.", "", "    ```go", "    inner()", "    ```", "", "  After."},
			calls: []renderCall{{"Before.\n\n", width}, {"\nAfter.", width}},
			wide:  []wideSpan{{first: 2, limit: 5, width: 11}},
		},
		{
			name:  "a reference defined after a table",
			body:  "See [the docs][Ref One] first.\n\n" + wideTable + "\n\n[ref one]: <https://example.com/a b> 'The \"docs\"'\n\nAnd [again][ref one].",
			holds: []string{"  See the docs https://example.com/a b", "TABLE-END", "  And again https://example.com/a b."},
			lacks: []string{"[ref", "[Ref", "'The"},
			calls: []renderCall{
				{"[ref one]: <https://example.com/a b> 'The \"docs\"'\n\nSee [the docs][Ref One] first.\n\n", width},
				{"[ref one]: <https://example.com/a b> 'The \"docs\"'\n\n\n[ref one]: <https://example.com/a b> 'The \"docs\"'\n\nAnd [again][ref one].", width},
			},
			wide: []wideSpan{{first: 3, limit: 7, width: 55, gaps: true}},
		},
		{
			name:  "the first definition of a label wins in every run",
			body:  "[x]: /first\n\nUse [x].\n\n" + wideCode + "\n\n[x]: /second\n\nAnd [x] again.",
			holds: []string{"  Use x /first.", "  And x /first again."},
			lacks: []string{"/second"},
			wide:  []wideSpan{{first: 2, limit: 4, width: 75}},
		},
		{
			name:  "definitions alone are no run of prose",
			body:  "[x]: /first\n\n```\ncode\n```\n\nUse [x].",
			rows:  []string{"    code", "", "  Use x /first."},
			calls: []renderCall{{"[x]: /first\n\n\nUse [x].", width}},
			wide:  []wideSpan{{first: 0, limit: 1, width: 8}},
		},
		{
			name:  "a fence that is never closed",
			body:  "Text.\n\n```\nnever closed\n  indented",
			rows:  []string{"  Text.", "", "    never closed", "      indented"},
			calls: []renderCall{{"Text.\n\n", width}},
			wide:  []wideSpan{{first: 2, limit: 4, width: 16}},
		},
		{
			name:  "an indented block",
			body:  "Text.\n\n    one\n\n      two\n\nMore.",
			rows:  []string{"  Text.", "", "    one", "", "      two", "", "  More."},
			calls: []renderCall{{"Text.\n\n", width}, {"\nMore.", width}},
			wide:  []wideSpan{{first: 2, limit: 5, width: 9}},
		},
		{
			name:  "a fence that opens and closes the document",
			body:  "~~~\nonly\n~~~",
			rows:  []string{"    only"},
			calls: []renderCall{},
			wide:  []wideSpan{{first: 0, limit: 1, width: 8}},
		},
		{
			name:  "a diagram stays source",
			body:  "```mermaid\ngraph TD;\n  A-->B;\n```",
			rows:  []string{"    graph TD;", "      A-->B;"},
			calls: []renderCall{},
			wide:  []wideSpan{{first: 0, limit: 2, width: 13}},
		},
		{
			name:  "an empty fence with an info string",
			body:  "Before.\n\n```go\n```\n\nAfter.",
			rows:  []string{"  Before.", "", "  After."},
			calls: []renderCall{{"Before.\n\n", width}, {"\nAfter.", width}},
		},
		{
			name: "a word that prose cannot wrap is no region",
			body: wideCode + "\n\nA word: " + strings.Repeat("x", 60) + " and the rest.",
			wide: []wideSpan{{first: 0, limit: 2, width: 75}},
		},
		{
			name:  "a table and a fence with nothing between",
			body:  "| a | b |\n|---|---|\n| 1 | 2 |\n\n```\ncode\n```",
			rows:  []string{"  a  b", "  ─  ─", "  1  2", "", "    code"},
			calls: []renderCall{},
			wide:  []wideSpan{{first: 0, limit: 3, width: 6, gaps: true}, {first: 4, limit: 5, width: 8}},
		},
		{
			name:    "a fence inside a list",
			body:    "1. Run this:\n\n   ```sh\n   " + wideCodeSpaced + "\n   ```\n\n2. Then read a sentence of prose that wraps at the width.",
			holds:   []string{"  1. Run this:", "     ```sh", "     " + wideCodeSpaced, "  2. Then read a sentence of prose"},
			literal: true,
			wide:    []wideSpan{{first: 3, limit: 4, width: 5 + len(wideCodeSpaced)}},
		},
		{
			name:    "a table inside a quote",
			body:    "> " + strings.ReplaceAll(wideTable, "\n", "\n> ") + "\n\nAfter the quote.",
			holds:   []string{"  > | alpha | reader | lays rows out | viewer | first-row-END |", "  After the quote."},
			literal: true,
			wide:    []wideSpan{{first: 0, limit: 4, width: 63}},
		},
		{
			name:    "a small table inside a list",
			body:    "- item\n\n  | a | b |\n  |---|---|\n  | 1 | 2 |",
			rows:    []string{"  - item", "", "    | a | b |", "    |---|---|", "    | 1 | 2 |"},
			literal: true,
			wide:    []wideSpan{{first: 2, limit: 5, width: 13}},
		},
		{
			name:    "a table keeps its lines in a document shown as source",
			body:    "|          a          |          b          |\n|---|---|\n| 1 | 2 |\n\n- item\n\n  ```\n  code\n  ```",
			rows:    []string{"  |          a          |          b          |", "  |---|---|", "  | 1 | 2 |", "", "  - item", "", "    ```", "    code", "    ```"},
			literal: true,
			wide:    []wideSpan{{first: 0, limit: 3, width: 47}, {first: 7, limit: 8, width: 8}},
		},
		{
			name:    "a blank line between two tables shown as source",
			body:    "| a |\n|---|\n| 1 |\n\n| b |\n|---|\n| 2 |\n\n- x\n\n  ```\n  code\n  ```",
			rows:    []string{"  | a |", "  |---|", "  | 1 |", "", "  | b |", "  |---|", "  | 2 |", "", "  - x", "", "    ```", "    code", "    ```"},
			literal: true,
			wide:    []wideSpan{{first: 0, limit: 3, width: 7}, {first: 4, limit: 7, width: 7}, {first: 11, limit: 12, width: 8}},
		},
		{
			name:    "an empty fence records no line",
			body:    "Before.\n\n```\n```\n\nAfter.",
			holds:   []string{"  Before.", "  ```", "  After."},
			literal: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := watchRenders(t)
			rows, wide, failed := renderMarkdownBody(t.Context(), tc.body, st, width)
			require.False(t, failed)
			shown := drawnRows(rows)
			text := strings.Join(shown, "\n")
			if tc.rows != nil {
				assert.Equal(t, tc.rows, shown)
			}
			for _, want := range tc.holds {
				assert.Contains(t, text, want)
			}
			for _, syntax := range tc.lacks {
				assert.NotContains(t, text, syntax)
			}
			if tc.calls != nil {
				assert.Equal(t, tc.calls, *calls)
			}
			assert.Equal(t, tc.wide, wide)
			if tc.literal {
				assert.Empty(t, *calls, "the renderer is given none of it")
				assert.Equal(t, strings.Fields(tc.body), strings.Fields(text), "all of the source, in order")
			}
			for i, row := range rows {
				inside := false
				for _, span := range wide {
					inside = inside || i >= span.first && i < span.limit
				}
				if !inside && !strings.Contains(row, "xxxxxxxx") {
					assert.LessOrEqual(t, displayWidth(row), width, "row %d is wrapped: %q", i, row)
				}
			}
		})
	}
}

// drawnRows are rows as a window that holds them shows them, without their
// styling and the blanks they end in: the gaps of a table drawn.
func drawnRows(rows []string) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = strings.TrimRight(drawn(row), " ")
	}
	return out
}

// styledReader are the reader's styles for a terminal that takes styling,
// whatever terminal the test runs on.
func styledReader(t *testing.T) Styles {
	t.Helper()
	st := DefaultStyles()
	st.Progress = testFaint(t, true)
	forced := lipgloss.NewRenderer(io.Discard)
	st.Body = forced.NewStyle().Foreground(lipgloss.Color("7"))
	st.StatusBar = forced.NewStyle().Foreground(colGray)
	st.Help = forced.NewStyle().Foreground(colGray).Faint(true)
	st.CodeComment = forced.NewStyle().Foreground(colGray)
	st.CodeKeyword = forced.NewStyle().Foreground(colMagenta)
	st.CodeString = forced.NewStyle().Foreground(colGreen)
	st.CodeNumber = forced.NewStyle().Foreground(colCyan)
	st.DiffAdd = forced.NewStyle().Foreground(colGreen).Bold(true)
	st.DiffDel = forced.NewStyle().Foreground(colRed)
	require.Contains(t, st.Body.Render("x"), "\x1b[")
	return st
}

// A code block is one row for each of its lines, whatever the width: words
// between spaces and unbroken punctuation alike. A tab is four cells, and the
// spaces a line ends in stay. The highlighter is given the block's language
// and its lines as they are.
func TestCodeBlocksKeepTheirLines(t *testing.T) {
	const width = 40
	lines := []string{"", wideCodeSpaced, wideCodePunct, "\tindented\twith tabs", "ends in spaces   ", "", "last", ""}
	body := "Intro.\n\n```go title\n" + strings.Join(lines, "\n") + "\n```\n\n    indented block"
	want := []string{"  Intro.", ""}
	for _, line := range lines {
		want = append(want, "    "+strings.ReplaceAll(line, "\t", "    "))
	}
	want = append(want, "", "    indented block")
	lexed := watchLexer(t)
	for _, st := range []Styles{styledReader(t), DefaultStyles()} {
		rows, wide, failed := renderMarkdownBody(t.Context(), body, st, width)
		require.False(t, failed)
		var got []string
		for _, row := range rows {
			got = append(got, ansi.Strip(row))
		}
		assert.Equal(t, want, got)
		assert.Equal(t, []wideSpan{
			{first: 2, limit: 2 + len(lines), width: 4 + len(wideCodeSpaced)},
			{first: 3 + len(lines), limit: 4 + len(lines), width: 4 + len("indented block")},
		}, wide)
	}
	assert.Equal(t, []lexCall{{"go", strings.Join(lines, "\n") + "\n"}, {"", "indented block\n"}}, *lexed,
		"once: styles that tell no token apart ask for none")

	// A block is a region whatever its width, and pans from the first cell it
	// has beyond the window.
	for _, tc := range []struct {
		line string
		pans int
	}{
		{strings.Repeat("x", width-4), 0},
		{strings.Repeat("x", width-3), 2},
	} {
		rows, wide, failed := renderMarkdownBody(t.Context(), "```\n"+tc.line+"\n```", DefaultStyles(), width)
		require.False(t, failed)
		assert.Equal(t, []string{"    " + tc.line}, drawnRows(rows))
		require.Equal(t, []wideSpan{{first: 0, limit: 1, width: 4 + len(tc.line)}}, wide)
		assert.Equal(t, tc.pans, maxPan(wide[0].width, width))
	}

	// A fence that the document ends in, unclosed, keeps its last line in a
	// terminal that takes styling too: the parser ends every line of code in
	// a newline, which the highlighted rows count on.
	rows, _, failed := renderMarkdownBody(t.Context(), "Text.\n\n```go\nfunc a() {}\n  x := 1", styledReader(t), width)
	require.False(t, failed)
	assert.Equal(t, []string{"  Text.", "", "    func a() {}", "      x := 1"}, drawnRows(rows))
	assert.Contains(t, rows[3], "\x1b[", "highlighted")

	// A terminal that takes styling gets highlighted rows, each complete on
	// its own: a token that spans lines carries no style from row to row.
	st := styledReader(t)
	on := func(style lipgloss.Style) string {
		sequence, _, _ := strings.Cut(style.Render("x"), "x")
		return sequence
	}
	block := "```go\n/* a comment\n   over two lines */\nx := `a raw string\nover two lines`\nfunc answer() int { return 42 }\n```"
	rows, _, failed = renderMarkdownBody(t.Context(), block, st, width)
	require.False(t, failed)
	assert.Equal(t, []string{"    /* a comment", "       over two lines */", "    x := `a raw string", "    over two lines`", "    func answer() int { return 42 }"}, drawnRows(rows))
	for i, row := range rows {
		assert.Contains(t, row, "\x1b[", "row %d is styled", i)
		assert.False(t, endsStyledRow(row), "row %d ends its styles: %q", i, row)
	}
	for _, row := range rows[:2] {
		assert.Contains(t, row, on(st.CodeComment)+strings.TrimPrefix(ansi.Strip(row), "    "), "after the margin")
	}
	assert.Contains(t, rows[2], on(st.CodeString)+"`a raw string")
	assert.Contains(t, rows[3], on(st.CodeString)+"over two lines`")
	assert.Contains(t, rows[4], on(st.CodeKeyword)+"func")
	assert.Contains(t, rows[4], on(st.CodeNumber)+"42")
	assert.Contains(t, rows[4], on(st.Body)+" answer() "+sgrReset+on(st.CodeKeyword)+"int", "tokens written alike share their sequences")

	// The lines of a diff are in the styles of the diff view.
	rows, _, failed = renderMarkdownBody(t.Context(), "```diff\n+added\n-removed\n same\n```", st, width)
	require.False(t, failed)
	assert.Equal(t, []string{
		"    " + on(st.DiffAdd) + "+added" + sgrReset,
		"    " + on(st.DiffDel) + "-removed" + sgrReset,
		"    " + on(st.Body) + " same" + sgrReset,
	}, rows)
}

// A block up to 1,024 lines and 64 KiB is highlighted. Above either limit it
// is laid out as its escaped lines and no part of it reaches the highlighter.
// No code block reaches the renderer, whatever its size.
func TestLargeCodeBlocksAreNotHighlighted(t *testing.T) {
	const width = 40
	st := styledReader(t)
	// fence is a block of lines that are lineBytes long with their newline,
	// the last one longer by extra.
	fence := func(lines, lineBytes, extra int) string {
		var b strings.Builder
		b.WriteString("```text\n")
		for i := range lines {
			fill := lineBytes - len("L0000 \n")
			if i == lines-1 {
				fill += extra
			}
			fmt.Fprintf(&b, "L%04d %s\n", i, strings.Repeat("x", fill))
		}
		b.WriteString("```")
		return b.String()
	}
	for _, tc := range []struct {
		name        string
		block       string
		highlighted bool
	}{
		{"at the line limit", fence(1024, 16, 0), true},
		{"one line above it", fence(1025, 16, 0), false},
		{"at the byte limit", fence(64, 1024, 0), true},
		{"one byte above it", fence(64, 1024, 1), false},
		{"one long line at the byte limit", fence(1, 64<<10, 0), true},
		{"one long line above it", fence(1, 64<<10, 1), false},
		{"a line that ends in spaces above the limits", fence(1025, 16, 0) + "  ", false},
		{"an indented block above the line limit", "    " + strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(fence(1025, 16, 0), "```text\n"), "\n```"), "\n", "\n    "), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if spaced, found := strings.CutSuffix(tc.block, "```  "); found {
				// The last line of content ends in two spaces of its own.
				tc.block = strings.TrimSuffix(spaced, "\n") + "  \n```"
			}
			content := strings.TrimSuffix(strings.TrimPrefix(tc.block, "```text\n"), "\n```")
			source := strings.Split(strings.ReplaceAll("\n"+content, "\n    L", "\nL")[1:], "\n")
			calls, lexed := watchRenders(t), watchLexer(t)
			rows, wide, failed := renderMarkdownBody(t.Context(), "Before.\n\n"+tc.block+"\n\nAfter.", st, width)
			require.False(t, failed)
			require.Len(t, rows, len(source)+4)
			text := make([]string, len(rows))
			for i, row := range rows {
				text[i] = ansi.Strip(row)
			}
			assert.Equal(t, []string{"  Before.", ""}, text[:2])
			assert.Equal(t, []string{"", "  After."}, text[len(text)-2:])
			for i, line := range source {
				require.Equal(t, "    "+line, text[2+i], "line %d", i)
				require.Contains(t, rows[2+i], "\x1b[", "line %d is in the reader's styles either way", i)
			}
			assert.Equal(t, []wideSpan{{first: 2, limit: 2 + len(source), width: 4 + len(source[len(source)-1])}}, wide)
			if tc.highlighted {
				assert.Equal(t, []lexCall{{"text", strings.Join(source, "\n") + "\n"}}, *lexed)
			} else {
				assert.Empty(t, *lexed, "no part of the block reaches the highlighter")
			}
			assert.Equal(t, []renderCall{{"Before.\n\n", width}, {"\nAfter.", width}}, *calls, "the prose around it, and no code")
		})
	}

	// Inside a list the block cannot be cut out, and the whole message is
	// shown as source: nothing reaches the renderer or the highlighter.
	calls, lexed := watchRenders(t), watchLexer(t)
	nested := "1. The log:\n\n   " + strings.ReplaceAll(fence(1025, 16, 0), "\n", "\n   ") + "\n\n2. Done."
	rows, _, failed := renderMarkdownBody(t.Context(), nested, st, width)
	require.False(t, failed)
	assert.Empty(t, *calls)
	assert.Empty(t, *lexed)
	assert.Len(t, rows, 1025+6)
}

// A highlighter that fails, or that does not give a block back as it was
// written, is not trusted with it: the block's lines are shown as they are,
// and the message is no failure.
func TestCodeHighlightingFallsBack(t *testing.T) {
	const width = 40
	body := "Before.\n\n```go\nkeep  \n\ttab\n```"
	want := []string{"  Before.", "", "    keep  ", "        tab"}
	lexer := lexCode
	t.Cleanup(func() { lexCode = lexer })
	tokens := func(values ...string) func(string, string) (chroma.Iterator, error) {
		return func(string, string) (chroma.Iterator, error) {
			list := make([]chroma.Token, len(values))
			for i, value := range values {
				list[i] = chroma.Token{Type: chroma.Keyword, Value: value}
			}
			return chroma.Literator(list...), nil
		}
	}
	for name, fake := range map[string]func(string, string) (chroma.Iterator, error){
		"an error":       func(string, string) (chroma.Iterator, error) { return nil, errors.New("no lexer") },
		"other text":     tokens("KEEP  \n", "\tTAB\n"),
		"text left out":  tokens("keep  \n"),
		"text added":     tokens("keep  \n", "\ttab\n", "more\n"),
		"a line dropped": tokens("keep  ", "\ttab\n"),
	} {
		lexCode = fake
		rows, _, failed := renderMarkdownBody(t.Context(), body, styledReader(t), width)
		assert.False(t, failed, name)
		var got []string
		for _, row := range rows {
			got = append(got, ansi.Strip(row))
			if strings.Contains(row, "keep") || strings.Contains(row, "tab") {
				assert.NotContains(t, row, "\x1b[35m", "%s: %q is not highlighted", name, row)
			}
		}
		assert.Equal(t, want, got, name)
	}
	// The same tokens as written are taken.
	lexCode = tokens("keep  \n", "\ttab\n")
	st := styledReader(t)
	rows, _, _ := renderMarkdownBody(t.Context(), body, st, width)
	require.Len(t, rows, 4)
	assert.Contains(t, rows[2], strings.TrimSuffix(st.CodeKeyword.Render("keep  "), sgrReset))
}

// A table is drawn from the escaped source of its cells, whether the width
// holds it or not: aligned as it declares, an empty cell in its place, an
// escaped delimiter as written and no cell cut or wrapped. Its rows are safe
// to show in a terminal that takes styling too: text that looks like a
// control sequence is shown as text.
func TestTablesKeepEveryCell(t *testing.T) {
	const width = 40
	for _, w := range []int{width, 120} {
		calls := watchRenders(t)
		rows, wide, failed := renderMarkdownBody(t.Context(), wideTable, DefaultStyles(), w)
		require.False(t, failed)
		assert.Equal(t, wideTableRows, drawnRows(rows), "width %d", w)
		assert.Equal(t, []wideSpan{{first: 0, limit: 4, width: 55, gaps: true}}, wide, "width %d: the same rows at every width", w)
		assert.Empty(t, *calls, "the renderer draws no table")
	}

	// A tab in a cell is the four cells it is drawn in, a column without any
	// text takes only its gutter and a row ends at its last cell with text.
	long := "a much longer first cell that makes the table wide"
	rows, wide, failed := renderMarkdownBody(t.Context(), "| a\tb | Middle | | Tail |\n|---|---|---|---|\n| x | | | |\n| "+long+" | **m** | | [t](u) |", DefaultStyles(), width)
	require.False(t, failed)
	assert.Equal(t, []string{
		"  a    b" + strings.Repeat(" ", len(long)-6) + "  Middle    Tail",
		"  " + strings.Repeat("─", len(long)) + "  ──────    ────",
		"  x",
		"  " + long + "  **m**     t u",
	}, drawnRows(rows))
	assert.Equal(t, []wideSpan{{first: 0, limit: 4, width: 2 + len(long) + 2 + 6 + 2 + 0 + 2 + 4, gaps: true}}, wide)
	assert.Equal(t, gap(2)+strings.Repeat("─", len(long))+gap(2)+"──────"+gap(4)+"────", rows[1], "no rule and no blanks for the empty column")
	assert.Equal(t, gap(2)+"x", rows[2], "nothing after the last cell with text")

	// Columns are measured in cells, not bytes. A row has one cell for each
	// column the delimiter row declares: a longer one is cut.
	rows, wide, failed = renderMarkdownBody(t.Context(), "| 界界 | b |\n|---|---|\n| e\u0301 | d | cut |\n| only |", DefaultStyles(), width)
	require.False(t, failed)
	assert.Equal(t, []string{"  界界  b", "  ────  ─", "  e\u0301     d", "  only"}, drawnRows(rows))
	assert.Equal(t, []wideSpan{{first: 0, limit: 4, width: 9, gaps: true}}, wide)
	rows, _, failed = renderMarkdownBody(t.Context(), "| a | b |\n|---|---|--:|\n| x | y | z |", DefaultStyles(), width)
	require.False(t, failed)
	assert.Equal(t, []string{"  a  b", "  ─  ─  ─", "  x  y  z"}, drawnRows(rows), "also where the header is the shorter row")

	// A row written without a closing pipe can end in an escaped one, which
	// the parser takes for the closing pipe. The cell keeps it.
	rows, _, failed = renderMarkdownBody(t.Context(), "a | b\n--|--\nx | tail\\|\n`c\\|d` | e\\| \n| y | z\\| |\n|p|q|", DefaultStyles(), width)
	require.False(t, failed)
	assert.Equal(t, []string{"  a      b", "  ─────  ─────", "  x      tail|", "  `c|d`  e|", "  y      z|", "  p      q"}, drawnRows(rows),
		"and a pipe that closes a cell is no part of it")

	// A header written without any text records no place of its own: the
	// table is found by its first cell that has one, at the top level and
	// inside a list.
	rows, wide, failed = renderMarkdownBody(t.Context(), "Before.\n\n||\n|-|\n||\n| "+long+" |\n\nAfter.", DefaultStyles(), width)
	require.False(t, failed)
	assert.Equal(t, []string{"  Before.", "", "", "  " + strings.Repeat("─", len(long)), "", "  " + long, "", "  After."}, drawnRows(rows))
	assert.Equal(t, []wideSpan{{first: 2, limit: 6, width: 2 + len(long), gaps: true}}, wide)
	second := planMarkdown("||\n|-|\n| " + long + " |\n\nAfter.")
	require.Len(t, second.pieces, 2)
	assert.Equal(t, "\nAfter.", second.text[second.pieces[1].start:second.pieces[1].end], "also where the row after the delimiter has it")
	bare := "- item\n\n  ||\n  |-|\n  ||\n  | " + long + " |"
	nested := planMarkdown(bare)
	require.True(t, nested.literal)
	require.Len(t, nested.intact, 1)
	assert.Equal(t, strings.TrimPrefix(bare, "- item\n\n"), bare[nested.intact[0][0]:nested.intact[0][1]])
	// One with no text at all has nothing to keep whole.
	empty := planMarkdown("Before.\n\n||\n|-|\n||\n")
	assert.True(t, empty.literal)
	assert.Empty(t, empty.intact)

	st := styledReader(t)
	hostile := "| Name | Sequence |\n|---|---|\n| raw | \x1b[31mred\x1b[0m and \x1b]52;c;ZXZpbA==\x07 |\n| tab | he\tre |"
	rows, _, failed = renderMarkdownBody(t.Context(), hostile, st, width)
	require.False(t, failed)
	var painted []string
	for i, row := range rows {
		line := cutCells(row, 0, 1<<20, true).text
		painted = append(painted, line)
		assert.Contains(t, row, "\x1b[", "row %d is styled", i)
		assert.False(t, endsStyledRow(line), "row %d: %q", i, line)
		assert.NotContains(t, line, "\t")
	}
	require.True(t, safeMarkdownOutput(strings.Join(painted, "\n")), "%q", painted)
	bold, _, _ := strings.Cut(st.Body.Bold(true).Render("x"), "x")
	require.NotEqual(t, bold, strings.TrimSuffix(st.Body.Render("x"), "x"+sgrReset))
	assert.Contains(t, rows[0], bold+"Name", "the header is bold")
	assert.NotContains(t, strings.Join(rows[1:], "\n"), bold, "and nothing else")
	assert.Contains(t, ansi.Strip(painted[2]), `raw   \x1b[31mred\x1b[0m and \x1b]52;c;ZXZpbA==\a`)
	assert.Equal(t, "  tab   he    re", ansi.Strip(painted[3]))

	// An encoded control is rejected before any table is drawn.
	encoded := "| a |\n|---|\n| &#27;[31m" + strings.Repeat("x", 60) + " |"
	rows, wide, failed = renderMarkdownBody(t.Context(), encoded, st, width)
	assert.False(t, failed)
	assert.Empty(t, wide)
	assert.Equal(t, wrapProse(encoded, st.Body, width), rows)
}

// A cell reads as the same markup does in prose: marks, code spans and both
// kinds of link in the reader's styles, at every width, and as their Markdown
// marks where the terminal takes no styling. What the renderer would drop or
// repeat is kept once: inline HTML, a bare URL and the source of code.
func TestTableCellsShowTheirMarkup(t *testing.T) {
	for _, tc := range []struct {
		name, cell, styled, plain string
	}{
		{"text", "124 passed", "124 passed", "124 passed"},
		{"strong", "**Regression** tests", "\x1b[1mRegression\x1b[0m tests", "**Regression** tests"},
		{"emphasis", "an *early* _one_", "an \x1b[3mearly\x1b[0m \x1b[3mone\x1b[0m", "an *early* *one*"},
		{"struck", "~~gone~~", "\x1b[9mgone\x1b[0m", "~~gone~~"},
		{"code", "run `go test` now", "run \x1b[33mgo test\x1b[0m now", "run `go test` now"},
		{"code is as written", "`**a** &amp; <b>`", "\x1b[33m**a** &amp; <b>\x1b[0m", "`**a** &amp; <b>`"},
		{"a delimiter in code", "`a \\| b \\| c`", "\x1b[33ma | b | c\x1b[0m", "`a | b | c`"},
		{"code inside strong", "**see `x`**", "\x1b[1msee \x1b[0m\x1b[1;33mx\x1b[0m", "**see `x`**"},
		{"a link", "[docs](https://example.com/d)", "\x1b[1mdocs\x1b[0m \x1b[4;34;4mhttps://example.com/d\x1b[0m", "docs https://example.com/d"},
		{"a link without text", "[](https://example.com/d)", "\x1b[4;34;4mhttps://example.com/d\x1b[0m", "https://example.com/d"},
		{"links without text", "[](/a)[](/b)", "\x1b[4;34;4m/a\x1b[0m \x1b[4;34;4m/b\x1b[0m", "/a /b"},
		{"a reference link", "see [the docs][ref]", "see \x1b[1mthe docs\x1b[0m \x1b[4;34;4mhttps://example.com/r\x1b[0m", "see the docs https://example.com/r"},
		{"a bare URL", "https://example.com/u", "\x1b[4;34;4mhttps://example.com/u\x1b[0m", "https://example.com/u"},
		{"an image", "![a map](m.png)", "\x1b[90mImage: a map →\x1b[0m \x1b[4;34;4mm.png\x1b[0m", "Image: a map → m.png"},
		{"inline HTML", "one<br>two", "one<br>two", "one<br>two"},
		{"references and escapes", "a &amp; b \\* c \\| d", "a & b * c | d", "a & b * c | d"},
		{"an encoded reference", "&amp;lt;", "&lt;", "&lt;"},
		{"references to blanks", "a&Tab;b&NewLine;c", "a    b c", "a    b c"},
		{"marks that are none", "a * b_c_d `", "a * b_c_d `", "a * b_c_d `"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "| Key | Value |\n|---|---|\n| k | " + tc.cell + " |\n| l | " + tc.cell + "\n\n[ref]: https://example.com/r"
			for _, color := range []bool{true, false} {
				st, want := terminalStyles(t, color), tc.plain
				if color {
					want = tc.styled
				}
				cells := displayWidth(want)
				for _, width := range []int{40, 120} {
					calls := watchRenders(t)
					rows, wide, failed := renderMarkdownBody(t.Context(), body, st, width)
					require.False(t, failed)
					require.Len(t, rows, 4)
					assert.Equal(t, gap(2)+"k"+gap(4)+want, rows[2])
					assert.Equal(t, gap(2)+"l"+gap(4)+want, rows[3], "also without a closing pipe")
					assert.Equal(t, []wideSpan{{limit: 4, width: 7 + max(cells, len("Value")), gaps: true}}, wide, "measured as it is drawn")
					assert.Empty(t, *calls)
					requirePalette(t, strings.Join(rows, "\n"))
				}
			}
		})
	}

	// Where no style stands between two runs they can join into one grapheme,
	// and the column is measured on what is drawn.
	joined, span, failed := renderMarkdownBody(t.Context(), "| a | b |\n|---|---|\n| \U0001f468\u200d[\U0001f469\u200d\U0001f467](u) | END |", terminalStyles(t, false), 40)
	require.False(t, failed)
	assert.Equal(t, gap(2)+"\U0001f468\u200d\U0001f469\u200d\U0001f467 u"+gap(2)+"END", joined[2])
	assert.Equal(t, 2+4+2+3, span[0].width)
	assert.Equal(t, span[0].width, displayWidth(drawnRows(joined)[2]))

	// The header is bold, and so is every run in it. The rows after it start
	// from the body's style again.
	rows, _, failed := renderMarkdownBody(t.Context(), "| `id` of *it* | B |\n|---|---|\n| `id` of *it* | b |", terminalStyles(t, true), 40)
	require.False(t, failed)
	assert.Equal(t, gap(2)+"\x1b[1;33mid\x1b[0m\x1b[1m of \x1b[0m\x1b[1;3mit\x1b[0m"+gap(2)+"\x1b[1mB\x1b[0m", rows[0])
	assert.Equal(t, gap(2)+"\x1b[33mid\x1b[0m of \x1b[3mit\x1b[0m"+gap(2)+"b", rows[2])

	// A style holds over the whole of its text in every slice of a row a
	// window shows, and none is left open.
	rows, wide, failed := renderMarkdownBody(t.Context(), wideTable, terminalStyles(t, true), 40)
	require.False(t, failed)
	assert.Equal(t, wideTableStyledRows, drawnRows(rows))
	require.Len(t, wide, 1)
	for from := range wide[0].width {
		slice := cutCells(rows[3], from, 9, true).text
		require.False(t, endsStyledRow(slice), "from %d: %q", from, slice)
		text := cutCells(wideTableStyledRows[3], from, 9, false).text
		require.Equal(t, strings.TrimRight(text, " "), strings.TrimRight(ansi.Strip(slice), " "), "from %d", from)
		if strings.Contains(text, "|") {
			require.Contains(t, slice, "\x1b[33m", "from %d", from)
		}
	}
}

// A cell costs its text once, however many nodes the parser splits it into:
// joining them one by one would copy the cell again for each.
func TestTableCellCopiesNoTextAgain(t *testing.T) {
	plan := planMarkdown("| a | b |\n|---|---|\n| " + strings.Repeat("_ ", 64<<10) + "| x |")
	require.Len(t, plan.pieces, 1)
	cell := plan.pieces[0].node.LastChild().FirstChild()
	require.Greater(t, cell.ChildCount(), 10_000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	runs := plan.cellRuns(cell, true)
	runtime.ReadMemStats(&after)
	require.Len(t, runs, 1)
	assert.Equal(t, strings.TrimSpace(strings.Repeat("_ ", 64<<10)), runs[0].text)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(4<<20))
}

// sparseTable is a table of short rows under a delimiter row that declares
// far more columns than they have.
func sparseTable(columns, rows int) string {
	return strings.Repeat("|h", columns) + "|\n" + strings.Repeat("|-", columns) + "|\n" + strings.Repeat("x\n", rows)
}

// The parser makes a cell for every declared column of every row, so a table
// of a few kilobytes could take gigabytes. A document whose tables could pass
// the limit is never parsed or rendered: it is its escaped source. One at the
// limit is drawn.
func TestSparseTablesAreNotParsed(t *testing.T) {
	const width = 40
	st := DefaultStyles()
	atLimit := sparseTable(256, maxTableCells/256)
	require.Equal(t, maxTableCells, tableCells(atLimit))
	calls := watchRenders(t)
	rows, wide, failed := renderMarkdownBody(t.Context(), atLimit, st, width)
	require.False(t, failed)
	assert.Len(t, wide, 1)
	assert.Len(t, rows, 2+maxTableCells/256)

	over := sparseTable(256, maxTableCells/256+1)
	for name, body := range map[string]string{
		"one row over the limit":    over,
		"far over it":               sparseTable(4096, 4096),
		"in a quote":                "> " + strings.ReplaceAll(strings.TrimSuffix(over, "\n"), "\n", "\n> "),
		"in a list":                 "- " + strings.ReplaceAll(over, "\n", "\n  "),
		"after prose and by halves": "Text.\n\n" + sparseTable(256, maxTableCells/512) + "\nText.\n\n" + sparseTable(256, maxTableCells/512+1),
		"under a narrower table":    "|a|b|\n|-|-|\n|c|d|\n# h\n" + over,
		"with control characters":   over + "\x1b[31m\n",
		"one column":                "|h|\n|-|\n" + strings.Repeat("x\n", maxTableCells+1),
		"one column and more":       atLimit + "\n|h|\n|:-|\nx\n",
	} {
		t.Run(name, func(t *testing.T) {
			escaped := terminal.EscapeText(body)
			plan := planMarkdown(escaped)
			assert.True(t, plan.literal)
			assert.Nil(t, plan.src, "the parser was not given the document")
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			rows, wide, failed := renderMarkdownBody(t.Context(), body, st, width)
			runtime.ReadMemStats(&after)
			assert.False(t, failed, "a limit is no failure of the renderer")
			assert.Empty(t, wide)
			assert.Equal(t, wrapProse(strings.TrimSuffix(escaped, "\n"), st.Body, width), rows)
			assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(32<<20))
		})
	}
	assert.Empty(t, *calls)
}

// Cells are counted without the parser, and never fewer than it makes.
func TestTableCellsCoversEveryTable(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"prose":                            {"a | b - c\n\nd", 0},
		"one table":                        {"|a|b|\n|-|-|\n|c|d|\n|e|\n", 4},
		"without outer pipes":              {"a|b|c\n:-|-:|---\n1|2|3", 3},
		"one column":                       {"|a|\n|-|\n" + strings.Repeat("|b|\n", 9), 9},
		"one column without a pipe":        {"a\n:-\nb\nc", 2},
		"a heading":                        {"a\n---\nb\nc", 0},
		"a blank line ends it":             {"|a|b|\n|-|-|\n|c|d|\n \t\nx\ny", 2},
		"a no-break space does not":        {"|a|b|\n|-|-|\n|c|d|\n\u00a0\nx", 6},
		"the widest row above counts":      {"|a|b|\n|-|-|\nc\n# h\n|a|b|c|\n|-|-|-|\nd", 2 + 2 + 2 + 2 + 3},
		"a data row of dashes":             {"|a|b|\n|-|-|\n|-|-|-|-|\nc", 2 + 4},
		"after the markers of a list":      {"1. |a|b|\n   |-|-|\n   |c|d|", 2},
		"after the markers of a quote":     {"> |a|b|\n> |-|-|\n> |c|d|", 2},
		"on the line of a marker":          {"* a|b\n* -|-\n  c", 2},
		"under a header of another length": {"|a|\n|-|-|\nc", 2},
	} {
		t.Run(name, func(t *testing.T) {
			got := tableCells(tc.body)
			assert.Equal(t, tc.want, got)
			root, _ := parseMarkdown([]byte(tc.body))
			made := 0
			require.NoError(t, ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
				if row, ok := n.(*east.TableRow); ok && entering {
					made += row.ChildCount()
				}
				return ast.WalkContinue, nil
			}))
			assert.LessOrEqual(t, made, got, "the parser made more")
		})
	}
}

// The rows the reader makes for code and tables pass the check that the
// renderer's output passes, before any is kept: a style that writes more than
// SGR sequences fails its message, which is shown as escaped source.
func TestBlockRowsAreCheckedLikeRendererOutput(t *testing.T) {
	hostile := lipgloss.NewStyle().SetString("\x1b]0;title\a")
	require.False(t, safeMarkdownOutput(hostile.Render("x")))
	for name, body := range map[string]string{
		"a table":            "Before.\n\n| a | b |\n|---|---|\n| 1 | 2 |",
		"a highlighted line": "Before.\n\n```go\nfunc main() {}\n```",
	} {
		st := styledReader(t)
		rows, wide, failed := renderMarkdownBody(t.Context(), body, st, 40)
		require.False(t, failed, name)
		require.True(t, safeRows(rows), name)
		st.CodeKeyword, st.StatusBar = hostile, hostile
		rows, wide, failed = renderMarkdownBody(t.Context(), body, st, 40)
		assert.True(t, failed, name)
		assert.Empty(t, wide, name)
		assert.Equal(t, wrapProse(body, st.Body, 40), rows, name)
	}
}

// Code is untrusted text like any other, on each of its paths: highlighted,
// above the highlighting limits, and in a document shown as its source. Text
// that looks like a control sequence is shown as text, in the rows and in
// every slice of them a window paints, and an encoded control leaves the
// whole document unrendered.
func TestCodeRowsEscapeControlSequences(t *testing.T) {
	const width = 40
	st := styledReader(t)
	hostile := "x := \"\x1b[31mred\x1b[0m\" // \x1b]52;c;ZXZpbA==\x07 \x1b]0;title\x07 \x1b[2J and a tail that runs on past the window END"
	want := terminal.EscapeText(hostile)
	require.NotContains(t, want, "\x1b")
	require.NotContains(t, want, "\x07")
	large := strings.Repeat("filler\n", maxHighlightLines)
	for _, tc := range []struct {
		name   string
		body   string
		margin string
		row    int
		lexed  int
	}{
		{"highlighted", "```go\n" + hostile + "\n```", "    ", 0, 1},
		{"above the limits", "```go\n" + large + hostile + "\n```", "    ", maxHighlightLines, 0},
		{"shown as source", "1. item\n\n   ```go\n   " + hostile + "\n   ```", "     ", 3, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, lexed := watchRenders(t), watchLexer(t)
			rows, wide, failed := renderMarkdownBody(t.Context(), tc.body, st, width)
			require.False(t, failed)
			assert.Empty(t, *calls)
			assert.Len(t, *lexed, tc.lexed)
			require.True(t, safeRows(rows))
			require.Greater(t, len(rows), tc.row)
			row := rows[tc.row]
			require.Equal(t, tc.margin+want, ansi.Strip(row))
			region := -1
			for k, span := range wide {
				if tc.row >= span.first && tc.row < span.limit {
					region = k
				}
			}
			require.GreaterOrEqual(t, region, 0, "the line is in a region")
			last := maxPan(wide[region].width, width)
			require.Positive(t, last)
			for offset := 0; offset <= last; offset++ {
				painted := st.panRow(row, 0, offset, width, false)
				require.True(t, safeMarkdownOutput(painted), "offset %d: %q", offset, painted)
				require.False(t, endsStyledRow(painted), "offset %d: %q", offset, painted)
				require.LessOrEqual(t, displayWidth(painted), width, "offset %d", offset)
			}
			assert.True(t, strings.HasSuffix(ansi.Strip(st.panRow(row, 0, last, width, false)), "window END"))
		})
	}

	// A numeric reference to a control is refused for the whole document,
	// before any of it is read for its blocks: in a definition after a table,
	// and in code, where the renderer would not have decoded it.
	for name, body := range map[string]string{
		"a reference in a definition after a table": wideTable + "\n\n[ref]: /a&#27;[31m\n\nSee [it][ref].",
		"a reference in code":                       "Before.\n\n```\n&#x1b;]52;c;ZXZpbA==&#7;\n```",
	} {
		t.Run(name, func(t *testing.T) {
			calls, lexed := watchRenders(t), watchLexer(t)
			rows, wide, failed := renderMarkdownBody(t.Context(), body, st, width)
			assert.False(t, failed)
			assert.Empty(t, wide)
			assert.Equal(t, wrapProse(body, st.Body, width), rows)
			assert.Empty(t, *calls)
			assert.Empty(t, *lexed)
		})
	}
}

// A table costs no more than its text, however wide one of its cells is: the
// blanks that align its columns are drawn only where a window shows them.
func TestTableRowsHoldNoPadding(t *testing.T) {
	var table strings.Builder
	table.WriteString("| Wide | Narrow |\n|---|--:|\n| " + strings.Repeat("w", 256<<10) + " | END-0 |\n")
	for i := 1; i <= 2000; i++ {
		fmt.Fprintf(&table, "| short | END-%d |\n", i)
	}
	rows, wide, failed := renderMarkdownBody(t.Context(), table.String(), DefaultStyles(), 40)
	require.False(t, failed)
	require.Len(t, rows, 2003)
	size := 0
	for _, row := range rows {
		size += len(row)
	}
	assert.Less(t, size, 2*table.Len()+4*(256<<10), "the rows are no larger than the source and one rule")
	require.Equal(t, []wideSpan{{first: 0, limit: 2003, width: 2 + 256<<10 + 2 + 8, gaps: true}}, wide)
	// Nor does a table of many columns and few cells cost more than the rows
	// it is drawn as. The parser has a cell for every column of every row,
	// and no second set of them is made to measure the columns.
	plan := planMarkdown("h\n" + strings.Repeat("|-", 256) + "|\n" + strings.Repeat("x\n", 250))
	require.Len(t, plan.pieces, 1)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	sparse, span := plan.tableRows(t.Context(), plan.pieces[0].node, DefaultStyles())
	runtime.ReadMemStats(&after)
	require.Len(t, sparse, 252)
	assert.Equal(t, wideSpan{limit: 252, width: 3, gaps: true}, span)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(256<<10), "64,000 cells, one of each row with text")

	// The far end of every row is one step away.
	st := DefaultStyles()
	last := maxPan(wide[0].width, 40)
	assert.Equal(t, cueLeft+strings.Repeat(" ", 31)+"END-2000", ansi.Strip(st.panRow(rows[2002], 0, last, 40, true)))
	assert.Equal(t, cueLeft+strings.Repeat("w", 29)+"     END-0", ansi.Strip(st.panRow(rows[2], 0, last, 40, true)))
	assert.Equal(t, "  short"+strings.Repeat(" ", 32)+cueRight, ansi.Strip(st.panRow(rows[2002], 0, 0, 40, true)))
}

// A change of style inside a grapheme does not part it. The Go lexer reads a
// digit as a number and a mark that follows it as something else, so the two
// are written in different styles: a window that starts after the digit shows
// neither, at every offset as if the row were plain text.
func TestPannedCodeKeepsGraphemesWhole(t *testing.T) {
	const width = 40
	st := styledReader(t)
	line := "1\u0301 + " + strings.Repeat("value + ", 10) + "end"
	rows, wide, failed := renderMarkdownBody(t.Context(), "```go\n"+line+"\n```", st, width)
	require.False(t, failed)
	require.Len(t, rows, 1)
	require.Len(t, wide, 1)
	require.Contains(t, rows[0], "1"+sgrReset, "the digit ends its style before the mark")
	plain := "    " + line
	require.Equal(t, plain, ansi.Strip(rows[0]))
	for offset := 0; offset <= maxPan(wide[0].width, width); offset++ {
		painted := st.panRow(rows[0], 0, offset, width, false)
		require.False(t, endsStyledRow(painted), "offset %d", offset)
		text := strings.TrimSuffix(ansi.Strip(painted), cueRight)
		cells := width
		if offset > 0 {
			text, cells = strings.TrimPrefix(text, cueLeft), cells-1
		}
		want := cutCells(plain, offset, cells, false)
		if want.more {
			want = cutCells(plain, offset, cells-1, false)
		}
		require.Equal(t, want.text, text, "offset %d", offset)
	}
}

// Highlighting reads its tokens once. A line of nothing but marks that are
// each a token of their own is not copied again for every one of them, as it
// is when neighbours of one type are joined before they are read.
func TestHighlightingCopiesNoTokenAgain(t *testing.T) {
	code := strings.Repeat("!", maxHighlightBytes-1) + "\n"
	st := styledReader(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rows, ok := highlightedRows(t.Context(), "go", code, st)
	runtime.ReadMemStats(&after)
	require.True(t, ok)
	require.Len(t, rows, 1)
	assert.Equal(t, "    "+strings.TrimSuffix(code, "\n"), ansi.Strip(rows[0]))
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(128<<20), "64 KiB of code")
}

// A layout that was overtaken while it waited for the highlighter starts no
// block of its own: it looks at its context once the highlighter is free.
func TestHighlightingStartsNoBlockWhenCancelled(t *testing.T) {
	const body = "```go\nx := 1\n```"
	for _, tc := range []struct {
		name  string
		limit int // the looks that find the layout current
		lexed int
	}{
		{"overtaken before the highlighter is free", 1, 0},
		{"overtaken after it started", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lexed := watchLexer(t)
			looks := 0
			rows, wide, failed := renderMarkdownBody(countedContext{Context: t.Context(), looks: &looks, limit: tc.limit}, body, styledReader(t), 40)
			assert.Nil(t, rows)
			assert.Nil(t, wide)
			assert.False(t, failed)
			assert.Len(t, *lexed, tc.lexed)
		})
	}
}

// wideSession is a prompt and an answer with a wide code block and a wide
// table between prose, after as many short exchanges as asked for.
func wideSession(t *testing.T, before int) vault.Session {
	t.Helper()
	var lines []map[string]any
	for i := range before {
		lines = append(lines, userLine(fmt.Sprintf("question %d", i)), assistantLine(fmt.Sprintf("f%d", i), []map[string]any{textBlock(fmt.Sprintf("answer %d", i))}))
	}
	lines = append(lines, userLine("show me"), assistantLine("wide", []map[string]any{textBlock(wideMessage)}))
	return vault.Session{UUID: "3a4cd0e0-0000-0000-0000-00000000000d", Title: "Wide", RawJSONL: jsonlLines(t, lines...)}
}

// At 40 columns a code block and a table keep their lines and cells, and the
// reader brings the rest into view with h and l: every region on screen
// moves, each to its own end, and 0 puts them back, while the prose around
// them stays. That holds on a page that does not scroll and on a last page
// the window is clamped to, where neither region can be brought to the top.
func TestViewerPansCodeAndTables(t *testing.T) {
	const width = 40
	for _, tc := range []struct {
		name          string
		before, lines int
	}{{"a page that does not scroll", 0, 40}, {"a clamped last page", 30, 22}} {
		t.Run(tc.name, func(t *testing.T) {
			draft := newViewerModel(DefaultStyles(), width, tc.lines).loadSession(wideSession(t, tc.before), nil)
			require.Positive(t, draft.active.drafts)
			assert.Empty(t, draft.active.wide, "a draft is wrapped source")
			assert.Nil(t, findKeyHeld(t, draft, "l").pan, "which has nothing to pan")

			v := findKey(t, reflowed(t, draft), "G")
			require.Equal(t, v.vp.maxOffset(), v.vp.YOffset)
			require.Equal(t, tc.before > 0, v.vp.YOffset > 0)
			require.Len(t, v.active.wide, 2)
			code, table := v.active.wide[0], v.active.wide[1]
			assert.Equal(t, 4+len(wideCodeSpaced), code.width)
			assert.Equal(t, 55, table.width)
			require.GreaterOrEqual(t, code.first, v.vp.YOffset, "both regions are on the page")
			require.Less(t, table.limit, v.vp.YOffset+v.vp.Height)
			assert.Equal(t, wideTableRows, drawnRows(v.active.rows[table.first:table.limit]))

			screen := func(v viewerModel) []string { return strings.Split(ansi.Strip(v.normalViewport()), "\n") }
			region := func(v viewerModel, span wideSpan) []string {
				return screen(v)[span.first-v.vp.YOffset : span.limit-v.vp.YOffset]
			}
			prose := func(v viewerModel) (out []string) {
				for i, row := range screen(v) {
					if at := v.vp.YOffset + i; v.active.wideAt(at) < 0 {
						out = append(out, row)
					}
				}
				return out
			}
			start, fixed := screen(v), prose(v)
			for _, row := range append(region(v, code), region(v, table)[:3]...) {
				assert.Equal(t, width, displayWidth(row), "%q", row)
				assert.True(t, strings.HasSuffix(row, cueRight), "%q", row)
			}
			assert.Equal(t, "    "+wideCodeSpaced[:width-5]+cueRight, region(v, code)[0])
			assert.Equal(t, wideTableRows[2][:width-1]+cueRight, region(v, table)[2])
			assert.Contains(t, ansi.Strip(v.helpLine()), "h/l pan · 0 reset")

			// One cell at a time, to the end of each.
			v = findKey(t, v, "l")
			assert.Equal(t, []int{1, 1}, v.pan)
			assert.Equal(t, cueLeft+"   "+wideCodeSpaced[:width-5]+cueRight, region(v, code)[0], "the first cell gives way to the cue")
			for range 12 {
				v = findKey(t, v, "l")
			}
			assert.Equal(t, cueLeft+wideCodeSpaced[9:9+width-2]+cueRight, region(v, code)[0])
			for range 100 {
				v = findKey(t, v, "l")
			}
			assert.Equal(t, []int{maxPan(code.width, width), maxPan(table.width, width)}, v.pan, "each stops at its own end")
			assert.Equal(t, cueLeft+wideCodeSpaced[len(wideCodeSpaced)-width+1:], region(v, code)[0], "the last cell is in view")
			assert.True(t, strings.HasSuffix(region(v, code)[1], "END-PUNCT"), "%q", region(v, code)[1])
			ends := region(v, table)
			assert.True(t, strings.HasSuffix(ends[0], "Notes"), "%q", ends[0])
			assert.True(t, strings.HasSuffix(ends[2], "viewer  first-row-END"), "%q", ends[2])
			assert.True(t, strings.HasSuffix(ends[3], "`a | b` renders   frame  TABLE-END"), "%q", ends[3])
			assert.Equal(t, fixed, prose(v), "prose stays where it is")
			assert.Equal(t, v.vp.maxOffset(), v.vp.YOffset)

			for range 3 {
				v = findKey(t, v, "h")
			}
			assert.Equal(t, []int{maxPan(code.width, width) - 3, maxPan(table.width, width) - 3}, v.pan)
			v = findKey(t, v, "0")
			assert.Equal(t, []int{0, 0}, v.pan)
			assert.Equal(t, start, screen(v))
		})
	}
}

// An offset belongs to the rows it was chosen on. A filter, a rendering mode
// and a new width install other rows, which start at their first cell. Until
// a reflow delivers, the rows on screen are the earlier ones and still pan.
// Rows a filter leaves alone keep their regions, and the plain views have
// none: a search and the plain mode wrap everything.
func TestViewerPanFollowsItsRows(t *testing.T) {
	const width = 40
	v := reflowed(t, newViewerModel(DefaultStyles(), width, 40).loadSession(wideSession(t, 0), nil))
	regions := v.active.wide
	require.Len(t, regions, 2)
	pan := func(v viewerModel) viewerModel { return findKey(t, findKey(t, v, "l"), "l") }

	v = pan(v)
	require.Equal(t, []int{2, 2}, v.pan)
	filtered := v.setPrefs(readerPrefs{hideTimes: true})
	assert.Nil(t, filtered.pan, "a filter installs other rows")
	assert.Equal(t, regions, filtered.active.wide, "the rows it reuses keep their regions")
	assert.Equal(t, []int{2, 2}, pan(filtered).pan)

	// A width change keeps the rows until the worker delivers.
	resized, job := held(t, v.setSize(60, 40))
	assert.Equal(t, []int{2, 2}, resized.pan)
	assert.Equal(t, regions, resized.active.wide)
	assert.Equal(t, wideTableRows, strings.Split(ansi.Strip(resized.normalViewport()), "\n")[regions[1].first:regions[1].limit],
		"a table the window holds now is drawn whole, whatever offset it had")
	resized = findKeyHeld(t, resized, "l")
	assert.Equal(t, []int{3, 0}, resized.pan, "the rows on screen still pan, within the window as it is now, which holds the table")
	assert.Contains(t, ansi.Strip(resized.View()), "laying out…")
	for range 100 {
		resized = findKeyHeld(t, resized, "l")
	}
	assert.Equal(t, []int{maxPan(regions[0].width, 60), 0}, resized.pan)
	resized, _, _ = resized.Update(findResult(t, job))
	require.Equal(t, 59, resized.wrapWidth)
	assert.Nil(t, resized.pan, "the reflowed rows start at their first cell")
	assert.Equal(t, regions, resized.active.wide, "a block keeps its lines and a table its cells at every width")

	// The plain mode shows the source, wrapped.
	plain := reflowed(t, v.setPrefs(plainMode))
	assert.Empty(t, plain.active.wide)
	assert.Nil(t, pan(plain).pan)
	assert.NotContains(t, ansi.Strip(plain.View()), "h/l pan")
	for _, row := range plain.active.rows {
		assert.LessOrEqual(t, displayWidth(row), width)
	}

	// So does a search: its rows wrap, and the keys do nothing there.
	found := searchViewer(t, v, "END-CODE")
	require.True(t, found.find.view.plain)
	assert.Empty(t, found.active.wide)
	shown := found.View()
	found = pan(found)
	assert.Nil(t, found.pan)
	assert.Equal(t, shown, found.View())
	back := findKey(t, found, "esc")
	require.False(t, back.find.view.plain)
	assert.Equal(t, regions, back.active.wide)
	assert.Nil(t, back.pan)
}

// A block that fitted the width it was laid out for is in reach as soon as the
// window is narrower. The rows of the earlier width stay until the worker
// delivers, and the block pans in them like any region.
func TestViewerPansBlockTheWindowOutgrows(t *testing.T) {
	line := "fits := " + strings.Repeat("wide ", 10) + "END-FIT"
	raw := jsonlLines(t, userLine("show me"), assistantLine("fit", []map[string]any{textBlock("Before.\n\n```\n" + line + "\n```\n\nAfter.")}))
	v := reflowed(t, newViewerModel(DefaultStyles(), 100, 20).loadSession(vault.Session{RawJSONL: raw}, nil))
	require.Len(t, v.active.wide, 1)
	block := v.active.wide[0]
	require.Equal(t, wideSpan{first: block.first, limit: block.first + 1, width: 4 + len(line)}, block)
	shown := func(v viewerModel) string {
		return strings.Split(ansi.Strip(v.normalViewport()), "\n")[v.active.wide[0].first-v.vp.YOffset]
	}
	assert.Equal(t, "    "+line, shown(v))
	assert.NotContains(t, ansi.Strip(v.helpLine()), "h/l pan", "the window holds it")
	assert.Nil(t, findKey(t, v, "l").pan)

	narrow, job := held(t, v.setSize(40, 20))
	require.Equal(t, 99, narrow.wrapWidth, "the rows of the earlier width")
	assert.Equal(t, "    "+line[:35]+cueRight, shown(narrow))
	assert.Contains(t, ansi.Strip(narrow.helpLine()), "h/l pan")
	for range 100 {
		narrow = findKeyHeld(t, narrow, "l")
	}
	assert.Equal(t, []int{maxPan(block.width, 40)}, narrow.pan)
	assert.Equal(t, cueLeft+line[len(line)-39:], shown(narrow))

	narrow, _, _ = narrow.Update(findResult(t, job))
	require.Equal(t, 39, narrow.wrapWidth)
	assert.Nil(t, narrow.pan)
	require.Len(t, narrow.active.wide, 1)
	assert.Equal(t, block.width, narrow.active.wide[0].width)
	assert.Equal(t, "    "+line[:35]+cueRight, shown(narrow))
}

// Offsets belong to a frame, with the rows they were chosen on. A view that is
// left for another and returned to shows its regions where the reader had
// them: a search draft that is cancelled, and a tool's detail that is closed.
// The detail starts at its own first cell.
func TestViewerFramesKeepTheirOffsets(t *testing.T) {
	raw := jsonlLines(t, userLine("show me"),
		assistantLine("wide", []map[string]any{textBlock(wideMessage), bashUse("c1", "echo hi")}),
		toolResultFor("c1", bigBody()))
	v := newViewerModel(DefaultStyles(), 40, 60).loadSession(vault.Session{RawJSONL: raw}, nil)
	v = reflowed(t, v.setPrefs(fullTools))
	require.Len(t, v.active.wide, 2)
	v = findKey(t, findKey(t, findKey(t, v, "l"), "l"), "]")
	require.Equal(t, []int{2, 2}, v.pan)
	rows, shown := v.active.rows, v.View()
	require.Contains(t, ansi.Strip(shown), cueLeft)

	draft := findKey(t, findKey(t, v, "/"), "l")
	require.True(t, draft.find.editing)
	require.Equal(t, "l", draft.find.input.Value(), "a draft takes the key as text")
	cancelled := findKey(t, draft, "esc")
	assert.True(t, sameRows(rows, cancelled.active.rows))
	assert.Equal(t, []int{2, 2}, cancelled.pan)
	assert.Equal(t, shown, cancelled.View())

	detail := findKey(t, v, "enter")
	require.Equal(t, viewerTargetTool, detail.target.kind)
	assert.Nil(t, detail.pan)
	back := findKey(t, findKey(t, detail, "l"), "esc")
	require.False(t, back.inDetail())
	assert.True(t, sameRows(rows, back.active.rows))
	assert.Equal(t, []int{2, 2}, back.pan)
	assert.Equal(t, shown, back.View())
}

// wideNoteSession is a Codex session whose progress note holds a wide table.
func wideNoteSession(t *testing.T) vault.Session {
	t.Helper()
	return codexSession(t, codexParentID, "", "Wide note",
		codexHumanLine("compare them"),
		codexPhaseLine("Comparing:\n\n"+wideTable, "commentary"),
		codexPhaseLine("They differ.", "final_answer"))
}

// A progress note is dim in every cell, also where the window shows a slice
// of a table inside it: the slice starts in the style its first cell has and
// ends what it opened.
func TestViewerPansDimmedTable(t *testing.T) {
	const width = 40
	v := newViewerModel(styledReader(t), width, 30)
	v = reflowed(t, v.loadSession(wideNoteSession(t), nil))
	require.Len(t, v.active.wide, 1)
	table := v.active.wide[0]
	assert.Equal(t, wideTableRows, drawnRows(v.active.rows[table.first:table.limit]))
	for _, row := range v.active.rows[table.first:table.limit] {
		require.Empty(t, undimmed(row), "%q", row)
	}
	lead, tail := v.styles.Help.Render(cueLeft), v.styles.Help.Render(cueRight)
	for offset := 0; offset <= maxPan(table.width, width); offset++ {
		rows := strings.Split(v.normalViewport(), "\n")[table.first:table.limit]
		for i, row := range rows {
			require.LessOrEqual(t, displayWidth(row), width, "offset %d row %d", offset, i)
			require.False(t, endsStyledRow(row), "offset %d row %d leaves a style open: %q", offset, i, row)
			text := strings.TrimSuffix(strings.TrimPrefix(row, lead), tail)
			require.Empty(t, undimmed(text), "offset %d row %d: %q", offset, i, row)
			cells := width
			if offset > 0 {
				cells--
			}
			want := cutCells(wideTableRows[i], offset, cells, false)
			if want.more {
				want = cutCells(wideTableRows[i], offset, cells-1, false)
			}
			require.Equal(t, strings.TrimRight(want.text, " "), strings.TrimRight(ansi.Strip(text), " "), "offset %d row %d", offset, i)
		}
		v = findKey(t, v, "l")
	}
}

// Hiding a note keeps its rows and their region with them: showing it again
// renders nothing, and its table pans as before.
func TestViewerKeptRowsKeepTheirRegions(t *testing.T) {
	const width = 40
	v := reflowed(t, newViewerModel(DefaultStyles(), width, 30).loadSession(wideNoteSession(t), nil))
	require.Len(t, v.active.wide, 1)
	region, rows := v.active.wide[0], v.active.rows
	v = findKey(t, v, "l")
	require.Equal(t, []int{1}, v.pan)

	calls := watchRenders(t)
	hidden := v.setPrefs(hiddenProgress)
	assert.Empty(t, hidden.active.wide, "a hidden note paints no row")
	assert.Nil(t, hidden.pan)
	assert.Nil(t, findKey(t, hidden, "l").pan)
	shown := hidden.setPrefs(readerPrefs{})
	shown, cmd := shown.nextFindCommand()
	assert.Nil(t, cmd, "its rows are final")
	assert.Empty(t, *calls)
	assert.Equal(t, []wideSpan{region}, shown.active.wide)
	assert.Equal(t, rows, shown.active.rows)
	assert.True(t, sameRows(rows[region.first:region.limit], shown.active.rows[region.first:region.limit]), "the table's own rows, not laid out again")
	shown = findKey(t, findKey(t, shown, "l"), "l")
	assert.Equal(t, []int{2}, shown.pan)
	assert.True(t, strings.HasPrefix(strings.Split(ansi.Strip(shown.normalViewport()), "\n")[region.first], cueLeft))
}

// largeFenceSession is an answer whose fence has 5,000 lines, one of them far
// wider than any window.
func largeFenceSession(t *testing.T) (vault.Session, []string) {
	t.Helper()
	lines := make([]string, 5000)
	for i := range lines {
		lines[i] = fmt.Sprintf("L%04d a line of plain text within the same fence", i)
	}
	lines[2500] += strings.Repeat(" and on", 40) + " LINE-END"
	body := "Here is the log:\n\n```text\n" + strings.Join(lines, "\n") + "\n```\n\nThat is all of it."
	return vault.Session{UUID: "3a4cd0e0-0000-0000-0000-00000000000f", Title: "Large fence", RawJSONL: jsonlLines(t,
		userLine("show the log"), assistantLine("log", []map[string]any{textBlock(body)}))}, lines
}

// A large fence is opened and resized through the root model without ever
// reaching the renderer or the highlighter: its first frame is the wrapped
// source, the worker lays it out as one row for each line, a narrower window
// lays it out again, and a job that a second resize overtakes is cancelled
// before it lays out anything.
func TestAppLargeFenceBypassesRenderer(t *testing.T) {
	sess, lines := largeFenceSession(t)
	calls, lexed := watchRenders(t), watchLexer(t)
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{}}
	m, err := newModel(t.Context(), st, Options{Mode: "view", SessionID: sess.UUID})
	require.NoError(t, err)
	// A terminal that takes styling, where a smaller block is highlighted.
	m.styles = styledReader(t)
	m.viewer.styles = m.styles
	next, layout := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)
	require.NotNil(t, layout)
	require.Positive(t, m.viewer.active.drafts, "the first frame is a draft")
	assert.Contains(t, ansi.Strip(m.View()), "show the log")
	assert.Empty(t, *calls, "nothing is rendered on Update")

	check := func(m Model, width int) wideSpan {
		t.Helper()
		v := m.viewer
		require.Zero(t, v.active.drafts)
		require.False(t, v.layoutStale())
		require.Equal(t, width-1, v.wrapWidth)
		require.Len(t, v.active.wide, 1)
		fence := v.active.wide[0]
		require.Equal(t, len(lines), fence.limit-fence.first)
		assert.Equal(t, 4+len(lines[2500]), fence.width)
		text := func(row int) string { return ansi.Strip(v.active.rows[row]) }
		assert.Equal(t, "    "+lines[0], text(fence.first))
		assert.Equal(t, "    "+lines[2500], text(fence.first+2500))
		assert.Equal(t, "    "+lines[len(lines)-1], text(fence.limit-1))
		assert.Equal(t, "  Here is the log:", text(fence.first-2))
		assert.Equal(t, "  That is all of it.", text(fence.limit+1))
		for _, call := range *calls {
			assert.NotContains(t, call.body, "L0000", "the fence never reaches the renderer")
			assert.Equal(t, width-1, call.width)
		}
		assert.Empty(t, *lexed, "nor the highlighter")
		return fence
	}
	m = settleAppFind(t, m, layout)
	fence := check(m, 100)
	require.Len(t, *calls, 3, "the prompt and the prose on both sides of the fence")

	// The long line is brought into view, and its end with it.
	m.viewer.vp.SetYOffset(fence.first + 2495)
	for range 3 {
		m = appFindKey(t, m, "l")
	}
	assert.Equal(t, []int{3}, m.viewer.pan)
	m.viewer.pan = []int{maxPan(fence.width, 100)}
	assert.True(t, strings.HasSuffix(strings.Split(ansi.Strip(m.viewer.normalViewport()), "\n")[5], "LINE-END"))

	// The same viewer at 80 columns: the rows stay until the worker delivers.
	*calls = (*calls)[:0]
	next, layout = m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = next.(Model)
	require.NotNil(t, layout)
	assert.Equal(t, 99, m.viewer.wrapWidth)
	assert.Contains(t, ansi.Strip(m.View()), "laying out…")
	assert.Empty(t, *calls)
	m = settleAppFind(t, m, layout)
	fence = check(m, 80)
	assert.Nil(t, m.viewer.pan)
	assert.Equal(t, fence.first+2495, m.viewer.vp.YOffset, "on the line the reader was on")

	// A second resize overtakes the first job, which lays out nothing.
	*calls = (*calls)[:0]
	next, first := m.Update(tea.WindowSizeMsg{Width: 70, Height: 30})
	m = next.(Model)
	require.NotNil(t, first)
	next, second := m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	m = next.(Model)
	assert.Nil(t, second, "one job at a time")
	overtaken := findResult(t, first)
	assert.True(t, errors.Is(overtaken.err, context.Canceled))
	assert.Empty(t, *calls)
	next, layout = m.Update(overtaken)
	m = settleAppFind(t, next.(Model), layout)
	check(m, 60)
}

// The reference definitions of a document are written out for every run of
// its prose, from what the parser kept of them: in a stable order, each in a
// form that reads back as the same destination and title.
func TestReferenceDefinitionsReadBack(t *testing.T) {
	source := "[plain]: https://example.com/a\n" +
		"[Spaced  Label]: <https://example.com/a b> \"double 'single' (paren)\"\n" +
		"[parens]: https://example.com/a(b)c 'single \"double\"'\n" +
		"[unbalanced]: <https://example.com/a(b> (both \"double\" and 'single')\n" +
		"[empty]: <>\n" +
		"[escaped]: https://example.com/a\\)b \"with \\\" inside\"\n" +
		"[closing]: <https://example.com/a)b(c>\n" +
		"[plain]: https://example.com/ignored\n"
	_, pc := parseMarkdown([]byte(source))
	require.Len(t, pc.References(), 7, "the first definition of a label wins")
	defs, ok := referenceDefinitions(pc.References())
	require.True(t, ok)
	assert.Equal(t, "[Spaced  Label]: <https://example.com/a b> \"double 'single' (paren)\"\n"+
		"[closing]: <https://example.com/a)b(c>\n"+
		"[empty]: <>\n"+
		"[escaped]: https://example.com/a\\)b \"with \\\" inside\"\n"+
		"[parens]: https://example.com/a(b)c 'single \"double\"'\n"+
		"[plain]: https://example.com/a\n"+
		"[unbalanced]: <https://example.com/a(b> (both \"double\" and 'single')\n\n", defs)
	again, ok := referenceDefinitions(pc.References())
	require.True(t, ok)
	assert.Equal(t, defs, again, "whatever order the parser lists them in")

	none, ok := referenceDefinitions(nil)
	assert.True(t, ok)
	assert.Empty(t, none)

	// The parser never keeps such values. If it did, the text written for
	// them would not define what they say, and the document is not cut.
	for name, ref := range map[string]parser.Reference{
		"a destination over two lines": parser.NewReference([]byte("x"), []byte("a\nb"), nil),
		"a label that closes early":    parser.NewReference([]byte("x]y"), []byte("/a"), nil),
		"a title that ends early":      parser.NewReference([]byte("x"), []byte("/a"), []byte("it's \"quoted\" (twice)) and more")),
	} {
		_, ok := referenceDefinitions([]parser.Reference{ref})
		assert.False(t, ok, name)
	}
}

// Every run of prose is given all the definitions of its document. A
// document with so many of both that the copies would add up to more than a
// megabyte is not cut: it is shown as its source.
func TestReferenceDefinitionsAreBounded(t *testing.T) {
	var defs strings.Builder
	for i := range 200 {
		fmt.Fprintf(&defs, "[ref-%03d]: https://example.com/%s\n", i, strings.Repeat("p", 600))
	}
	document := func(fences int) string {
		var b strings.Builder
		for i := range fences {
			fmt.Fprintf(&b, "Prose %d with [a link][ref-%03d].\n\n```\ncode %d\n```\n\n", i, i, i)
		}
		return b.String() + "The end.\n\n" + defs.String()
	}
	few := planMarkdown(document(4))
	require.False(t, few.literal)
	assert.Len(t, few.pieces, 9, "five runs of prose around four fences")
	assert.Less(t, 5*len(few.defs), maxDefinitionCopies)
	many := planMarkdown(document(12))
	assert.True(t, many.literal, "thirteen runs would each be given 120 KiB of definitions")
	assert.Empty(t, many.pieces)

	calls := watchRenders(t)
	rows, _, failed := renderMarkdownBody(t.Context(), document(12), DefaultStyles(), 100)
	require.False(t, failed)
	assert.Empty(t, *calls)
	assert.Contains(t, strings.Join(drawnRows(rows), "\n"), "Prose 11 with [a link][ref-011].")

	// A run with no bracket refers to nothing and is given no definition, so
	// as many runs of such prose cost nothing.
	plain := strings.Replace(document(12), "Prose 0 with [a link]", "Prose 0 with @", 1)
	plain = strings.Replace(strings.ReplaceAll(plain, "[a link][", "a link, "), "@", "[a link]", 1)
	require.False(t, planMarkdown(plain).literal)
	*calls = nil
	_, _, failed = renderMarkdownBody(t.Context(), plain, DefaultStyles(), 100)
	require.False(t, failed)
	require.Len(t, *calls, 13)
	for i, call := range *calls {
		switch i {
		case 0, 12:
			// The first run has the link, the last the definitions themselves.
			assert.True(t, strings.HasPrefix(call.body, few.defs), "run %d", i)
		default:
			assert.NotContains(t, call.body, "example.com", "run %d", i)
		}
	}
}

// A reference in a table shows its definition's destination in full, so a few
// kilobytes of references to one long definition could fill gigabytes. They
// share the limit of definitions in prose. A destination written where it is
// shown costs what it takes in the source and has no limit.
func TestTableDestinationsAreBounded(t *testing.T) {
	dest := "/" + strings.Repeat("d", 32<<10)
	document := func(links int) string {
		return "| a | b |\n|---|---|\n" + strings.Repeat("| [x][r] | ![y][r] |\n", links/2) + "\n[r]: " + dest
	}
	few := document(32)
	require.False(t, planMarkdown(few).literal)
	rows, _, failed := renderMarkdownBody(t.Context(), few, DefaultStyles(), 100)
	require.False(t, failed)
	assert.Contains(t, rows[2], "x "+dest+"\t")

	many := document(1024)
	assert.True(t, planMarkdown(many).literal)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rows, wide, failed := renderMarkdownBody(t.Context(), many, DefaultStyles(), 100)
	runtime.ReadMemStats(&after)
	require.False(t, failed)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(32<<20))
	assert.Equal(t, "  | [x][r] | ![y][r] |", ansi.Strip(rows[2]), "its source")
	assert.Equal(t, []wideSpan{{limit: 2 + 512, width: 22}}, wide, "whose lines stay whole")

	written := "| a | b |\n|---|---|\n" + strings.Repeat("| [x]("+dest+") | y |\n", 64)
	require.Greater(t, len(written), maxDefinitionCopies)
	assert.False(t, planMarkdown(written).literal)
}

// A layout that is cancelled while a piece of a document is rendered renders
// no further piece and keeps none of the rows it has.
func TestMarkdownPiecesStopWhenCancelled(t *testing.T) {
	body := "Before.\n\n```\ncode\n```\n\nBetween.\n\n" + wideTable + "\n\nAfter."
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	for during := 1; during <= 3; during++ {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		renderMarkdown = func(_ context.Context, body string, width int, look markdownLook) (string, error) {
			if calls++; calls == during {
				cancel()
			}
			return renderer(t.Context(), body, width, look)
		}
		rows, wide, failed := renderMarkdownBody(ctx, body, DefaultStyles(), 40)
		assert.Nil(t, rows, "cancelled during piece %d", during)
		assert.Nil(t, wide)
		assert.False(t, failed)
		assert.Equal(t, during, calls, "no piece is rendered after the one that was cancelled")
	}
}

// A long block is laid out with a look at the context every few hundred rows,
// so a layout that was overtaken stops inside it: a code block above the
// highlighting limits, one within them, a table and a document shown as
// source.
func TestLongBlocksCheckTheirContext(t *testing.T) {
	const rows = 20 * layoutCheckRows
	code := "```\n" + strings.Repeat("a line of code\n", rows) + "```"
	short := "```go\n" + strings.Repeat("x := 1\n", 1024) + "```"
	table := "| a | b |\n|---|---|\n" + strings.Repeat("| 1 | 2 |\n", rows)
	nested := "- item\n\n  ```\n" + strings.Repeat("  a line of code\n", rows) + "  ```"
	st := styledReader(t)
	for name, tc := range map[string]struct {
		body  string
		looks int
	}{
		"a large code block":       {code, 20},
		"a highlighted code block": {short, 4},
		"a table":                  {table, 2 * 20},
		"a document as source":     {nested, 20},
	} {
		whole := 0
		laid, _, failed := renderMarkdownBody(countedContext{Context: t.Context(), looks: &whole, limit: math.MaxInt}, tc.body, st, 40)
		require.False(t, failed, name)
		require.NotEmpty(t, laid, name)
		assert.GreaterOrEqual(t, whole, tc.looks, "%s: one look for every %d rows", name, layoutCheckRows)

		// Ended on a look in the middle of the block, the layout has no rows.
		cut := 0
		laid, wide, failed := renderMarkdownBody(countedContext{Context: t.Context(), looks: &cut, limit: whole / 2}, tc.body, st, 40)
		assert.Nil(t, laid, name)
		assert.Nil(t, wide, name)
		assert.False(t, failed, name)
		assert.LessOrEqual(t, cut, whole/2+3, "%s: it stops where it was cancelled", name)
	}
}

// The pieces of a document are a blank row apart, whatever blank rows the
// renderer frames a run of prose with.
func TestMarkdownPiecesAreOneBlankRowApart(t *testing.T) {
	const width = 40
	body := "# Plan\n\n```\ncode\n```\n\n- one\n- two\n\n| a |\n|---|\n| 1 |\n\n> quoted"
	want := map[string][]string{
		"dark":  {"   Plan", "", "    code", "", "  • one", "  • two", "", "  a", "  ─", "  1", "", "  │ quoted"},
		"notty": {"  # Plan", "", "    code", "", "  • one", "  • two", "", "  a", "  ─", "  1", "", "  | quoted"},
	}
	for _, style := range []string{"dark", "notty"} {
		styled, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(width))
		require.NoError(t, err)
		renderer := renderMarkdown
		renderMarkdown = func(_ context.Context, body string, _ int, _ markdownLook) (string, error) {
			return styled.Render(body)
		}
		rows, _, failed := renderMarkdownBody(t.Context(), body, DefaultStyles(), width)
		renderMarkdown = renderer
		require.False(t, failed)
		assert.Equal(t, want[style], drawnRows(rows), style)
	}

	// A renderer that framed its output with more blank rows would change
	// nothing.
	renderer := renderMarkdown
	t.Cleanup(func() { renderMarkdown = renderer })
	renderMarkdown = func(context.Context, string, int, markdownLook) (string, error) {
		return "\n   \n\n  Prose.   \n      \n  \n\n", nil
	}
	rows, _, failed := renderMarkdownBody(t.Context(), "Prose.\n\n```\ncode\n```\n\nProse.", DefaultStyles(), width)
	require.False(t, failed)
	assert.Equal(t, []string{"  Prose.", "", "    code", "", "  Prose."}, drawnRows(rows))

	// A renderer that fails on one run fails the message, which is shown as
	// escaped source like any other.
	failing := 0
	renderMarkdown = func(ctx context.Context, body string, width int, look markdownLook) (string, error) {
		if failing++; failing == 2 {
			return "", errors.New("renderer failed")
		}
		return renderer(ctx, body, width, look)
	}
	source := "Prose.\n\n```\ncode\n```\n\nMore prose."
	rows, wide, failed := renderMarkdownBody(t.Context(), source, DefaultStyles(), width)
	assert.True(t, failed)
	assert.Nil(t, wide)
	assert.Equal(t, wrapProse(source, DefaultStyles().Body, width), rows)
}

// A document is read for its blocks only when it can hold one. The cheap
// test before the parser must say yes for every code block and table the
// parser finds, in whatever form it is written.
func TestMayHoldBlocksCoversEveryBlock(t *testing.T) {
	holds := func(doc string) bool {
		root, _ := parseMarkdown([]byte(doc))
		found := false
		_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			switch n.Kind() {
			case ast.KindFencedCodeBlock, ast.KindCodeBlock, east.KindTable:
				found = true
			}
			return ast.WalkContinue, nil
		})
		return found
	}
	for _, doc := range []string{
		"```\ncode\n```", "~~~\ncode", "````\ncode", "    code", "\tcode", "  \tcode", "text\n\n     code",
		"- item\n\n      code", "> ```\n> code", "1. item\n   ~~~\n   code",
		"a | b\n--|--", "| a |\n|---|", "a\n:-", "a\n-:", "a\n:-:\nrow",
	} {
		require.True(t, holds(doc), "the parser finds a block in %q", doc)
		assert.True(t, mayHoldBlocks(doc), "%q", doc)
	}
	for _, doc := range []string{
		"", "plain prose", "# heading\n\n- a list\n  - nested\n\n> a quote", "a\n---\nsetext, and a rule:\n\n---", "inline `code` and ``more``",
		"a - b : c", "1. one\n2. two\n   continued",
	} {
		require.False(t, holds(doc), "the parser finds no block in %q", doc)
		assert.False(t, mayHoldBlocks(doc), "%q", doc)
		assert.Nil(t, planMarkdown(doc).src, "%q is not parsed for its blocks", doc)
	}
}
