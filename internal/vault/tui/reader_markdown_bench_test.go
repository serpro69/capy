//go:build glamour

package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/glamour"
	"github.com/serpro69/capy/internal/vault"
)

// BenchmarkReaderMarkdownLayout exercises assistant Markdown rather than
// collapsed tool details. Each workload has about 10,000 source lines, and
// the single fence is measured at half that too: a layout that is linear in
// the fence allocates half as much for it. The row-bytes/source-byte metric
// is what a layout keeps for each byte of its source.
// Use -benchtime=1x to sample the allocation cost of a single large fence.
// A test run has no terminal, so the renderer styles nothing: the list_dark
// workload renders the list with the dark theme instead, whose rows carry a
// sequence around every cell of padding.
func BenchmarkReaderMarkdownLayout(b *testing.B) {
	st := DefaultStyles()
	fence := func(lines int) string {
		return "~~~text\n" + strings.Repeat("a line of plain text within the same fence\n", lines) + "~~~"
	}
	for _, fixture := range []struct {
		name  string
		body  string
		count int
		// code is how many lines of code one message holds, each of which is
		// a row of the layout.
		code int
	}{
		{"list", strings.Repeat("- item **bold** with words and more text\n", 100), 100, 0},
		{"list_dark", strings.Repeat("- item **bold** with words and more text\n", 100), 100, 0},
		{"table", strings.Repeat("|a|b|\n|---|---|\n|c|d|\n\n", 25), 100, 0},
		{"code", strings.Repeat("~~~go\nfunc main() { println(1) }\n~~~\n\n", 25), 100, 25},
		{"single_fence", fence(10000), 1, 10000},
		{"single_fence_5000", fence(5000), 1, 5000},
		// The largest block that is highlighted, ten times.
		{"fence_at_limit", "~~~go\n" + strings.Repeat("func main() { println(1) }\n", maxHighlightLines) + "~~~", 10, maxHighlightLines},
		// A table with one cell of 64 KiB over 1,000 short rows: rows that
		// held the blanks that align them would weigh a thousand times that.
		{"table_wide", "| Wide | Narrow |\n|---|--:|\n| " + strings.Repeat("w", 64<<10) + " | 0 |\n" + strings.Repeat("| short | 1 |\n", 1000), 10, 0},
	} {
		msgs := make([]vault.TranscriptMessage, fixture.count)
		for i := range msgs {
			msgs[i] = vault.TranscriptMessage{Role: vault.RoleAssistant, Body: fixture.body, SourceLine: i}
		}
		for _, width := range []int{99, 79} {
			b.Run(fmt.Sprintf("%s/%d", fixture.name, width), func(b *testing.B) {
				if strings.HasSuffix(fixture.name, "_dark") {
					dark, err := glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(width))
					if err != nil {
						b.Fatal(err)
					}
					renderer := renderMarkdown
					defer func() { renderMarkdown = renderer }()
					renderMarkdown = func(_ context.Context, body string, _ int, _ markdownLook) (string, error) { return dark.Render(body) }
				}
				b.ReportAllocs()
				var rt renderedTranscript
				for b.Loop() {
					rt = renderTranscript(vault.PlatformCodex, msgs, st, width, visibility{})
				}
				// The measured layout is the one a reader gets: final rows,
				// with a row for every line of code.
				if rt.drafts != 0 || rt.failures != 0 {
					b.Fatalf("the layout is not final: %d drafts, %d failures", rt.drafts, rt.failures)
				}
				var size, code int
				for _, row := range rt.rows {
					size += len(row)
					if strings.Contains(row, "plain text within the same fence") || strings.Contains(row, "func main() { println(1) }") {
						code++
					}
				}
				if want := fixture.code * fixture.count; code != want {
					b.Fatalf("%d rows of code in the layout, want %d", code, want)
				}
				b.ReportMetric(float64(size)/float64(len(fixture.body)*fixture.count), "row-bytes/source-byte")
			})
		}
	}
}
