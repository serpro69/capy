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
// collapsed tool details. Each workload has about 10,000 source lines.
// Use -benchtime=1x to sample the allocation cost of a single large fence.
// A test run has no terminal, so the renderer styles nothing: the list_dark
// workload renders the list with the dark theme instead, whose rows carry a
// sequence around every cell of padding.
func BenchmarkReaderMarkdownLayout(b *testing.B) {
	st := DefaultStyles()
	for _, fixture := range []struct {
		name  string
		body  string
		count int
	}{
		{"list", strings.Repeat("- item **bold** with words and more text\n", 100), 100},
		{"list_dark", strings.Repeat("- item **bold** with words and more text\n", 100), 100},
		{"table", strings.Repeat("|a|b|\n|---|---|\n|c|d|\n\n", 25), 100},
		{"code", strings.Repeat("~~~go\nfunc main() { println(1) }\n~~~\n\n", 25), 100},
		{"single_fence", "~~~text\n" + strings.Repeat("a line of plain text within the same fence\n", 10000) + "~~~", 1},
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
					renderMarkdown = func(_ context.Context, body string, _ int) (string, error) { return dark.Render(body) }
				}
				b.ReportAllocs()
				var rt renderedTranscript
				for b.Loop() {
					rt = renderTranscript(vault.PlatformCodex, msgs, st, width, visibility{})
				}
				var size int
				for _, row := range rt.rows {
					size += len(row)
				}
				b.ReportMetric(float64(size)/float64(len(fixture.body)*fixture.count), "row-bytes/source-byte")
			})
		}
	}
}
