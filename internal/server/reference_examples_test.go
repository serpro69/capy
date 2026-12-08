package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serpro69/capy/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// referenceTextBlock returns the one ```text block of docs/reference/tools.md
// that starts with prefix, together with the whole document.
func referenceTextBlock(t *testing.T, prefix string) (block, doc string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "tools.md"))
	require.NoError(t, err)
	doc = string(raw)
	var found []string
	rest := doc
	for {
		_, after, opened := strings.Cut(rest, "```text\n")
		if !opened {
			break
		}
		body, tail, closed := strings.Cut(after, "\n```")
		require.True(t, closed, "unterminated text block in tools.md")
		if strings.HasPrefix(body, prefix) {
			found = append(found, body)
		}
		rest = tail
	}
	require.Len(t, found, 1, "text blocks in tools.md starting with %q", prefix)
	return found[0], doc
}

// TestReferenceMCPExamples produces the MCP replies that
// docs/reference/tools.md shows as text blocks for section browsing: the
// receipt of an inline index, and the reply to a browse request after the
// default search budget is used up. The terminal examples are replayed by
// TestReferenceBrowseExamples in cmd/capy. The fetch receipt in the reference
// is illustrative and is not pinned here.
func TestReferenceMCPExamples(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := newTestServer(t, nil)
	policy := config.DefaultConfig().Search
	advance := fixSearchClock(srv, policy)

	// Seven sections under one label, like the manual in the reference.
	var manual strings.Builder
	manual.WriteString("# Numbat client manual\n\nThis manual describes the numbat client.\n")
	for i := 2; i <= 7; i++ {
		fmt.Fprintf(&manual, "\n## Part %d\n\nBody of part %d.\n", i, i)
	}
	args := map[string]any{"content": manual.String(), "source": "numbat-manual"}

	receipt, doc := referenceTextBlock(t, "Indexed 7 sections")
	first := callIndex(t, srv, args)
	require.False(t, first.IsError, resultText(first))
	assert.Equal(t, receipt, resultText(first), "the inline index receipt under \"File and directory indexing\"")

	again := callIndex(t, srv, args)
	require.False(t, again.IsError, resultText(again))
	unchanged, _, _ := strings.Cut(resultText(again), "\n")
	// The reference quotes this line once, in the sentence about unchanged
	// content in the indexing section.
	_, section, found := strings.Cut(doc, "\n## File and directory indexing\n")
	require.True(t, found, "tools.md has the indexing section")
	section, _, _ = strings.Cut(section, "\n## ")
	const lead = "and the MCP receipt with `"
	require.Equal(t, 1, strings.Count(section, lead), "the indexing section quotes the unchanged MCP receipt once")
	_, quoted, _ := strings.Cut(section, lead)
	quoted, _, _ = strings.Cut(quoted, "`")
	assert.Equal(t, quoted, unchanged, "the first line of an unchanged receipt under \"File and directory indexing\"")

	session := newStdioSession(t, srv)
	for call := 1; call <= policy.BlockAfter; call++ {
		reply := session.search(map[string]any{"sections_of": "1"})
		require.False(t, reply.isError, "call %d: %s", call, reply.text)
	}
	// The example was taken 304 ms into the window.
	advance(304 * time.Millisecond)
	blocked, _ := referenceTextBlock(t, "BLOCKED:")
	reply := session.search(map[string]any{"sections_of": "1"})
	require.True(t, reply.isError)
	assert.Equal(t, blocked, reply.text, "the blocked reply under \"Outcomes and recovery\"")
}
