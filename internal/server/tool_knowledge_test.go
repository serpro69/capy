package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/serpro69/capy/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ─── Index tests ───────────────────────────────────────────────────────────────

func callIndex(t *testing.T, srv *Server, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Arguments = args
	result, err := srv.handleIndex(context.Background(), req)
	require.NoError(t, err)
	return result
}

func TestIndex_Content(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callIndex(t, srv, map[string]any{
		"content": "# Hello\n\nSome documentation content here.\n\n## Section 2\n\nMore content.",
		"source":  "test-docs",
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "Indexed")
	assert.Contains(t, text, "test-docs")
	assert.Contains(t, text, "search(queries:")
}

func TestIndex_ContentAutoLabel(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callIndex(t, srv, map[string]any{
		"content": "Some plain text content",
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "indexed-content")
}

func TestIndex_Path(t *testing.T) {
	srv := newTestServer(t, nil)

	// Write a temp file
	tmpFile := filepath.Join(t.TempDir(), "docs.md")
	err := os.WriteFile(tmpFile, []byte("# Test File\n\nFile content here.\n\n## Section\n\nMore."), 0644)
	require.NoError(t, err)

	r := callIndex(t, srv, map[string]any{
		"path":   tmpFile,
		"source": "file-docs",
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "Indexed")
	assert.Contains(t, text, "file-docs")
}

func TestIndex_PathAutoLabel(t *testing.T) {
	srv := newTestServer(t, nil)

	tmpFile := filepath.Join(t.TempDir(), "readme.md")
	err := os.WriteFile(tmpFile, []byte("# Readme\n\nContent."), 0644)
	require.NoError(t, err)

	r := callIndex(t, srv, map[string]any{
		"path": tmpFile,
	})
	assert.False(t, r.IsError)
	// The auto-generated label is the resolved absolute path, not the basename.
	// Asserting the full path (not just "readme.md") avoids passing on an
	// incidental substring match that would survive a regression to filepath.Base.
	assert.Contains(t, resultText(r), tmpFile)
}

func TestIndex_PathAutoLabelCanonical(t *testing.T) {
	// The auto-generated label is the resolved absolute path, so two relative
	// spellings of the same file canonicalize to one label and dedup into a
	// single source rather than producing duplicates.
	tmp := t.TempDir()
	srv := newTestServerWithProjectDir(t, nil, tmp)

	abs := filepath.Join(tmp, "foo.md")
	require.NoError(t, os.WriteFile(abs, []byte("# Foo\n\nShared file content."), 0o644))

	require.False(t, callIndex(t, srv, map[string]any{"path": "foo.md"}).IsError)
	require.False(t, callIndex(t, srv, map[string]any{"path": "./foo.md"}).IsError)

	sources, err := srv.getStore().ListSources()
	require.NoError(t, err)
	require.Len(t, sources, 1, "two relative spellings of the same file must dedup to one source")
	assert.Equal(t, abs, sources[0].Label, "label must be the resolved absolute path")
}

func TestIndex_PathAbsoluteCanonical(t *testing.T) {
	// Absolute inputs are also lexically cleaned, so two absolute spellings of
	// the same file (one with a ".." traversal segment) canonicalize to one
	// label and dedup into a single source.
	tmp := t.TempDir()
	srv := newTestServerWithProjectDir(t, nil, tmp)

	abs := filepath.Join(tmp, "x.md")
	require.NoError(t, os.WriteFile(abs, []byte("# X\n\nAbsolute file content."), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, "sub"), 0o755))

	// Both absolute; the second resolves to the same file via "sub/..".
	require.False(t, callIndex(t, srv, map[string]any{"path": abs}).IsError)
	require.False(t, callIndex(t, srv, map[string]any{"path": filepath.Join(tmp, "sub", "..", "x.md")}).IsError)

	sources, err := srv.getStore().ListSources()
	require.NoError(t, err)
	require.Len(t, sources, 1, "two absolute spellings of the same file must dedup to one source")
	assert.Equal(t, abs, sources[0].Label, "label must be the cleaned absolute path")
}

func TestIndex_PathSameBasenameDistinctSources(t *testing.T) {
	// Two different files that happen to share a basename must NOT collide.
	// Under the old filepath.Base label both would be "api.md", and since dedup
	// is keyed by label the second index would destroy the first. The absolute
	// path keeps them distinct.
	tmp := t.TempDir()
	srv := newTestServerWithProjectDir(t, nil, tmp)

	require.NoError(t, os.MkdirAll(filepath.Join(tmp, "docs"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "docs", "api.md"), []byte("# Docs API\n\nThe documented API surface."), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "notes", "api.md"), []byte("# Notes API\n\nScratch notes about the API."), 0o644))

	require.False(t, callIndex(t, srv, map[string]any{"path": filepath.Join("docs", "api.md")}).IsError)
	require.False(t, callIndex(t, srv, map[string]any{"path": filepath.Join("notes", "api.md")}).IsError)

	sources, err := srv.getStore().ListSources()
	require.NoError(t, err)
	require.Len(t, sources, 2, "same-basename files in different dirs must produce two sources")

	labels := map[string]bool{sources[0].Label: true, sources[1].Label: true}
	assert.True(t, labels[filepath.Join(tmp, "docs", "api.md")], "docs/api.md source missing")
	assert.True(t, labels[filepath.Join(tmp, "notes", "api.md")], "notes/api.md source missing")
}

func TestIndex_NoInput(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callIndex(t, srv, map[string]any{})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "Either content or path must be provided")
}

func TestIndex_BadPath(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callIndex(t, srv, map[string]any{
		"path": "/nonexistent/file.md",
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "Failed to read file")
}

func TestIndex_StatsTracking(t *testing.T) {
	srv := newTestServer(t, nil)
	content := "# Test\n\nSome content."
	callIndex(t, srv, map[string]any{
		"content": content,
	})
	snap := srv.stats.Snapshot()
	assert.Equal(t, int64(len(content)), snap.BytesIndexed)
	assert.Equal(t, 1, snap.Calls["capy_index"])
}

// newDenyIndexServer builds a server whose project dir carries a Read deny
// policy for the given patterns, so handleIndex's deny check is exercised.
func newDenyIndexServer(t *testing.T, projectDir string, denyPatterns ...string) *Server {
	t.Helper()
	claudeDir := filepath.Join(projectDir, ".claude")
	require.NoError(t, os.MkdirAll(claudeDir, 0o755))
	denyJSON, err := json.Marshal(denyPatterns)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(
		filepath.Join(claudeDir, "settings.json"),
		[]byte(fmt.Sprintf(`{"permissions":{"deny":%s}}`, denyJSON)),
		0o644,
	))
	return newTestServerWithProjectDir(t, nil, projectDir)
}

func TestIndex_PathDenyAbsolute(t *testing.T) {
	tmp := t.TempDir()
	srv := newDenyIndexServer(t, tmp, "Read(.env)", "Read(**/.env*)")

	// Secret-bearing file the deny policy must keep out of the index.
	const token = "DENIEDSECRET_absolute_index_token"
	require.NoError(t, os.WriteFile(
		filepath.Join(tmp, ".env"),
		[]byte("API_KEY="+token),
		0o644,
	))

	r := callIndex(t, srv, map[string]any{
		"path": filepath.Join(tmp, ".env"),
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "blocked by security policy")
	assert.Contains(t, resultText(r), "Read deny pattern")

	// The denied content must never reach FTS5 — searching for its token finds nothing.
	sr := callSearch(t, srv, map[string]any{
		"queries":       []any{token},
		"include_kinds": []any{"durable", "ephemeral", "session"},
	})
	assert.NotContains(t, resultText(sr), token)
}

func TestIndex_PathDenyRelativeTraversal(t *testing.T) {
	tmp := t.TempDir()

	// A sensitive dir outside the project, guarded by an absolute deny glob that
	// the raw relative input cannot match — only path resolution against the
	// project root reaches it.
	secretsDir := filepath.Join(tmp, "secrets")
	require.NoError(t, os.MkdirAll(secretsDir, 0o755))
	const token = "DENIEDSECRET_traversal_index_token"
	require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "id_rsa"), []byte(token), 0o600))

	projectDir := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	srv := newDenyIndexServer(t, projectDir, fmt.Sprintf("Read(%s/**)", secretsDir))

	// Relative "../secrets/id_rsa" escapes the project root and resolves into
	// the guarded dir; the deny check must catch it after resolution.
	r := callIndex(t, srv, map[string]any{
		"path": filepath.Join("..", "secrets", "id_rsa"),
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "blocked by security policy")

	sr := callSearch(t, srv, map[string]any{
		"queries":       []any{token},
		"include_kinds": []any{"durable", "ephemeral", "session"},
	})
	assert.NotContains(t, resultText(sr), token)
}

func TestIndex_ContentDenyLabelStillIndexes(t *testing.T) {
	// The deny policy applies to the `path` parameter, not to the `source`
	// label. Inline content whose label happens to match a deny pattern must
	// still index successfully — no file is read.
	tmp := t.TempDir()
	srv := newDenyIndexServer(t, tmp, "Read(.env)", "Read(**/.env*)")

	r := callIndex(t, srv, map[string]any{
		"content": "# Notes\n\nSome inline documentation content to index.",
		"source":  ".env",
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "Indexed")
	assert.Contains(t, text, ".env")
}

func TestIndex_PathAutoRefreshOnSearch(t *testing.T) {
	tmp := t.TempDir()
	srv := newTestServerWithProjectDir(t, nil, tmp)

	p := filepath.Join(tmp, "doc.md")
	require.NoError(t, os.WriteFile(p, []byte("alpha original content"), 0o644))
	r := callIndex(t, srv, map[string]any{"path": p, "source": "auto-src"})
	require.False(t, r.IsError)

	// Modify the file on disk after indexing; bump mtime past the second-granular
	// indexed_at so the stale sweep's mtime gate fires.
	require.NoError(t, os.WriteFile(p, []byte("bravo replaced content"), 0o644))
	future := time.Now().Add(10 * time.Second)
	require.NoError(t, os.Chtimes(p, future, future))

	// The next search auto-refreshes the source before returning results.
	sr := callSearch(t, srv, map[string]any{
		"queries": []any{"bravo replaced content"},
		"source":  "auto-src",
	})
	assert.False(t, sr.IsError)
	got := resultText(sr)
	assert.Contains(t, got, "bravo")
	assert.NotContains(t, got, "alpha")
}

func TestIndex_PathNonRegularRejected(t *testing.T) {
	tmp := t.TempDir()
	srv := newTestServerWithProjectDir(t, nil, tmp)

	fifo := filepath.Join(tmp, "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o644))

	r := callIndex(t, srv, map[string]any{"path": fifo})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "not a regular file")
}

// ─── Search tests ──────────────────────────────────────────────────────────────

func callSearch(t *testing.T, srv *Server, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Arguments = args
	result, err := srv.handleSearch(context.Background(), req)
	require.NoError(t, err)
	return result
}

func TestSearch_EmptyIndex(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callSearch(t, srv, map[string]any{
		"queries": []any{"anything"},
	})
	assert.True(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "knowledge base is empty")
	assert.Contains(t, text, "capy_index")
	assert.Contains(t, text, "capy_runs")
	assert.Contains(t, text, "capy_fetch_and_index")
	assert.Contains(t, text, "capy_index")
}

func indexTestContent(t *testing.T, srv *Server) {
	t.Helper()
	content := "# React Hooks\n\nuseEffect runs side effects in functional components.\n\n## useState\n\nuseState manages local state in components.\n\n## useCallback\n\nuseCallback memoizes callback functions to prevent unnecessary re-renders."
	r := callIndex(t, srv, map[string]any{
		"content": content,
		"source":  "react-docs",
	})
	require.False(t, r.IsError)
}

func TestSearch_BasicQuery(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv)

	r := callSearch(t, srv, map[string]any{
		"queries": []any{"useState local state"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "useState")
}

func TestSearch_MultipleQueries(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv)

	r := callSearch(t, srv, map[string]any{
		"queries": []any{"useEffect side effects", "useCallback memoize"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "useEffect")
	assert.Contains(t, text, "useCallback")
}

func TestSearch_SingleQueryString(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv)

	// Accept "query" (string) as alternative to "queries" (array)
	r := callSearch(t, srv, map[string]any{
		"query": "useState",
	})
	assert.False(t, r.IsError)
	assert.Contains(t, resultText(r), "useState")
}

func TestSearch_CoerceStringArray(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv)

	// Double-serialized JSON array
	r := callSearch(t, srv, map[string]any{
		"queries": `["useEffect side effects"]`,
	})
	assert.False(t, r.IsError)
	assert.Contains(t, resultText(r), "useEffect")
}

func TestSearch_SourceFilter(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv)

	// Index a second source
	callIndex(t, srv, map[string]any{
		"content": "# Vue Composition API\n\nref and reactive manage state in Vue.",
		"source":  "vue-docs",
	})

	// Search scoped to react-docs
	r := callSearch(t, srv, map[string]any{
		"queries": []any{"state management"},
		"source":  "react-docs",
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "react-docs")
}

func TestSearch_NoQueries(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callSearch(t, srv, map[string]any{})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "provide query or queries")
}

func TestSearch_NoResults_ShowsSources(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv) // seeds a durable "react-docs" source

	r := callSearch(t, srv, map[string]any{
		"queries": []any{"xyznonexistentterm123"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "No results found")
	assert.Contains(t, text, "1 durable", "must show durable count in fallback summary")
	assert.Contains(t, text, "source(s) indexed", "must show the count summary when all queries return empty")
	assert.Contains(t, text, "capy_stats", "must point to capy_stats for details")
	assert.NotContains(t, text, "react-docs", "must NOT leak individual source labels")
}

func TestSearch_NoResults_HidesEphemeralFromCountSummary(t *testing.T) {
	srv := newTestServer(t, nil)
	seedMixedKindCorpus(t, srv) // seeds one durable (k8s-docs) and one ephemeral (execute:shell)

	// Default call: ephemeral is excluded — count summary should show durable only.
	r := callSearch(t, srv, map[string]any{
		"queries": []any{"xyznonexistentterm123"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "1 durable", "count summary must include durable sources")
	assert.NotContains(t, text, "1 ephemeral source(s) indexed", "ephemeral must NOT appear in count summary by default")
	// No session source was seeded, so the count summary must not enumerate one.
	// Check the count-summary token specifically ("N session") rather than the bare
	// word "session": when the vault is disabled (no ambient CAPY_VAULT_KEY, as in
	// CI) an empty session-scoped search legitimately appends a "Past sessions
	// aren't searchable — set CAPY_VAULT_KEY..." hint that also contains "session".
	assert.NotContains(t, text, "1 session", "no session sources seeded — must not appear in count summary")
	assert.NotContains(t, text, "k8s-docs", "individual source labels must not appear")
	assert.NotContains(t, text, "execute:shell", "individual source labels must not appear")

	// Opting into ephemeral includes it in the count summary.
	r = callSearch(t, srv, map[string]any{
		"queries":       []any{"xyznonexistentterm123"},
		"include_kinds": []any{"durable", "ephemeral"},
	})
	assert.False(t, r.IsError)
	text = resultText(r)
	assert.Contains(t, text, "1 durable", "durable count must appear")
	assert.Contains(t, text, "1 ephemeral", "opting into ephemeral surfaces it in count summary")
}

// seedMixedKindCorpus seeds the store with one durable and one ephemeral source,
// both matching the query "kubernetes pods".
func seedMixedKindCorpus(t *testing.T, srv *Server) {
	t.Helper()
	st := srv.getStore()
	_, err := st.Index(
		"# Kubernetes Reference\n\nkubernetes orchestrates containers across nodes.\n\n"+
			"## Pods\n\nA pod is the smallest deployable unit in kubernetes.",
		"k8s-docs",
		"markdown",
		store.KindDurable,
	)
	require.NoError(t, err)

	_, err = st.Index(
		"# kubectl get pods output\n\nkubernetes cluster shows running pods here.",
		"execute:shell",
		"markdown",
		store.KindEphemeral,
	)
	require.NoError(t, err)
}

func TestSearch_DefaultExcludesEphemeral(t *testing.T) {
	srv := newTestServer(t, nil)
	seedMixedKindCorpus(t, srv)

	r := callSearch(t, srv, map[string]any{
		"queries": []any{"kubernetes pods"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "k8s-docs", "default search must surface durable sources")
	assert.NotContains(t, text, "execute:shell", "default search must hide ephemeral sources")
}

func TestSearch_IncludeKindsEphemeralOnly(t *testing.T) {
	srv := newTestServer(t, nil)
	seedMixedKindCorpus(t, srv)

	r := callSearch(t, srv, map[string]any{
		"queries":       []any{"kubernetes pods"},
		"include_kinds": []any{"ephemeral"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "execute:shell", "ephemeral-only filter must surface execute:shell")
	assert.NotContains(t, text, "k8s-docs", "ephemeral-only filter must hide durable sources")
}

func TestSearch_IncludeKindsBoth(t *testing.T) {
	srv := newTestServer(t, nil)
	seedMixedKindCorpus(t, srv)

	r := callSearch(t, srv, map[string]any{
		"queries":       []any{"kubernetes pods"},
		"include_kinds": []any{"durable", "ephemeral"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "k8s-docs")
	assert.Contains(t, text, "execute:shell")
}

func TestSearch_IncludeKindsRejectsUnknown(t *testing.T) {
	srv := newTestServer(t, nil)
	seedMixedKindCorpus(t, srv)

	r := callSearch(t, srv, map[string]any{
		"queries":       []any{"kubernetes"},
		"include_kinds": []any{"durable", "scratch"},
	})
	assert.True(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "scratch", "error must name the offending value")
	assert.Contains(t, text, "durable", "error must name the accepted set")
	assert.Contains(t, text, "ephemeral", "error must name the accepted set")
}

func TestSearch_ZeroResultsNamesRecoveryPaths(t *testing.T) {
	srv := newTestServer(t, nil)
	seedMixedKindCorpus(t, srv)

	// Query matches ONLY the ephemeral row (kubectl is unique to it).
	r := callSearch(t, srv, map[string]any{
		"queries": []any{"kubectl"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "No results found")
	// Both recovery paths must be named.
	assert.Contains(t, text, `include_kinds: ["durable","ephemeral"]`)
	assert.Contains(t, text, `source: "<label>"`)
	assert.Contains(t, text, "1 ephemeral knowledge source(s)")
	assert.Contains(t, text, "excluded by default")
	assert.Contains(t, text, "capy_runs", "new command output lives in run storage")
}

// Previously captured execute:* rows retain their old knowledge selectors even
// though new ordinary executions now write only to the separate run store.
func TestSearch_LegacyExecutionRecoveryJourney(t *testing.T) {
	srv := newTestServer(t, nil)

	_, err := srv.getStore().Index(strings.Repeat("kryptonite-marker payload data here\n", 200), "execute:shell", "", store.KindEphemeral)
	require.NoError(t, err)

	// Assert on observable store state rather than intent-path output text —
	// avoids coupling to the intent-search threshold or its output format.
	ephemeralCount, err := srv.getStore().CountSourcesByKind(store.KindEphemeral)
	require.NoError(t, err)
	require.Greater(t, ephemeralCount, 0, "legacy fixture must retain ephemeral content")

	// Default search excludes ephemeral — must return zero results AND name both recovery paths.
	r := callSearch(t, srv, map[string]any{
		"queries": []any{"kryptonite-marker payload"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "No results found")
	assert.Contains(t, text, `include_kinds: ["durable","ephemeral"]`)
	assert.Contains(t, text, `source: "<label>"`)

	// Same query with include_kinds: ["ephemeral"] must surface the ephemeral hit.
	r = callSearch(t, srv, map[string]any{
		"queries":       []any{"kryptonite-marker payload"},
		"include_kinds": []any{"ephemeral"},
	})
	assert.False(t, r.IsError)
	text = resultText(r)
	assert.Contains(t, text, "kryptonite-marker", "ephemeral content must appear when include_kinds=ephemeral")
}

func TestSearch_ProgressiveThrottling(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv)

	// Make 4 calls — should get throttle warning on 3rd+
	for i := range 3 {
		callSearch(t, srv, map[string]any{
			"queries": []any{fmt.Sprintf("query %d", i)},
		})
	}

	r := callSearch(t, srv, map[string]any{
		"queries": []any{"useEffect"},
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "search call #4")
	assert.Contains(t, text, "Results limited to 1/query")
}

func TestSearch_ThrottleBlock(t *testing.T) {
	srv := newTestServer(t, nil)
	indexTestContent(t, srv)

	// Make 9 calls — should be blocked
	for i := range 8 {
		callSearch(t, srv, map[string]any{
			"queries": []any{fmt.Sprintf("query %d", i)},
		})
	}

	r := callSearch(t, srv, map[string]any{
		"queries": []any{"useEffect"},
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "BLOCKED")
}

func TestSearch_OutputCap(t *testing.T) {
	srv := newTestServer(t, nil)

	// Index a large document with big sections that exceed snippet limits
	var b strings.Builder
	for i := range 50 {
		fmt.Fprintf(&b, "# Section %d\n\n", i)
		// Each section ~4KB so snippets are 1500 bytes each
		for j := range 40 {
			fmt.Fprintf(&b, "Line %d of section %d with unique keyword_%d data content.\n", j, i, i)
		}
		b.WriteString("\n")
	}
	callIndex(t, srv, map[string]any{
		"content": b.String(),
		"source":  "big-docs",
	})

	// Many queries to trigger the 40KB cap
	queries := make([]any, 30)
	for i := range queries {
		queries[i] = fmt.Sprintf("keyword_%d data content", i)
	}
	r := callSearch(t, srv, map[string]any{
		"queries": queries,
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.LessOrEqual(t, len(text), searchReplyMaxBytes)
	assert.Contains(t, text, "Reply budget reached")
	assert.Contains(t, text, "(inclusive)")
}

func indexAs(t *testing.T, srv *Server, content, label string, kind store.SourceKind) {
	t.Helper()
	st := srv.getStore()
	_, err := st.IndexPlainText(content, label, kind)
	require.NoError(t, err)
}

func TestSearch_NoResults_ShowsCountSummary(t *testing.T) {
	srv := newTestServer(t, nil)

	indexAs(t, srv, "Golang testing patterns and best practices for unit tests", "go-testing", store.KindDurable)
	indexAs(t, srv, "Python data science libraries overview and tutorials", "python-ds", store.KindDurable)

	r := callSearch(t, srv, map[string]any{
		"queries": []string{"xyznonexistent12345"},
	})

	text := resultText(r)
	assert.Contains(t, text, "2 durable")
	assert.Contains(t, text, "source(s) indexed")
	assert.Contains(t, text, "capy_stats")
	assert.NotContains(t, text, "go-testing")
	assert.NotContains(t, text, "python-ds")
}

func TestSearch_NoResults_CountSummaryRespectsKindScope(t *testing.T) {
	srv := newTestServer(t, nil)

	indexAs(t, srv, "Durable reference documentation content here", "ref-docs", store.KindDurable)
	indexAs(t, srv, "Ephemeral command output from shell execution", "execute:shell", store.KindEphemeral)
	indexAs(t, srv, "Session transcript from past conversation", "session:abc", store.KindSession)

	r := callSearch(t, srv, map[string]any{
		"queries": []string{"xyznonexistent12345"},
	})
	text := resultText(r)
	assert.Contains(t, text, "1 durable")
	assert.Contains(t, text, "1 session")
	assert.NotContains(t, text, "1 ephemeral source(s) indexed")

	r = callSearch(t, srv, map[string]any{
		"queries":       []string{"xyznonexistent12345"},
		"include_kinds": []string{"durable", "ephemeral"},
	})
	text = resultText(r)
	assert.Contains(t, text, "1 durable")
	assert.Contains(t, text, "1 ephemeral")
	assert.NotContains(t, text, "1 session source(s) indexed")
}

func TestSearch_NoResults_EphemeralHintMentionsFetchedContent(t *testing.T) {
	srv := newTestServer(t, nil)

	indexAs(t, srv, "Some ephemeral content from a fetched web page", "fetch:example.com", store.KindEphemeral)

	r := callSearch(t, srv, map[string]any{
		"queries": []string{"xyznonexistent12345"},
	})

	text := resultText(r)
	assert.Contains(t, text, "ephemeral knowledge source(s)")
	assert.Contains(t, text, "excluded by default")
	assert.Contains(t, text, "fetched web pages")
	assert.Contains(t, text, "capy_fetch_and_index")
	// New executions no longer produce ephemeral knowledge; their output is in
	// run storage.
	assert.NotContains(t, text, "capy_execute_file")
	assert.Contains(t, text, "capy_runs")
	assert.Contains(t, text, "source: \"<label>\"")
}

func TestSearch_NoResults_NoSourceLabelsLeaked(t *testing.T) {
	srv := newTestServer(t, nil)

	indexAs(t, srv, "Alpha documentation about widget configuration", "alpha-docs", store.KindDurable)
	indexAs(t, srv, "Beta release notes and migration guide", "beta-notes", store.KindDurable)
	indexAs(t, srv, "Command output from shell grep command", "execute:shell", store.KindEphemeral)

	r := callSearch(t, srv, map[string]any{
		"queries":       []string{"xyznonexistent12345"},
		"include_kinds": []string{"durable", "ephemeral"},
	})

	text := resultText(r)
	assert.NotContains(t, text, "alpha-docs")
	assert.NotContains(t, text, "beta-notes")
	assert.NotContains(t, text, "execute:shell")
	assert.NotContains(t, text, "sections)")
}

// ─── Fetch and Index tests ─────────────────────────────────────────────────────

// disableSSRFValidation swaps in a plain HTTP transport so tests using
// httptest.NewServer (which binds to a loopback address blocked by the
// SSRF-safe dialer) can fetch successfully. Scheme validation still runs —
// httptest URLs are http://, which passes.
func disableSSRFValidation(t *testing.T) {
	t.Helper()
	orig := newFetchTransport
	newFetchTransport = func() http.RoundTripper { return &http.Transport{} }
	t.Cleanup(func() { newFetchTransport = orig })
}

func callFetchAndIndex(t *testing.T, srv *Server, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Arguments = args
	result, err := srv.handleFetchAndIndex(context.Background(), req)
	require.NoError(t, err)
	return result
}

func TestFetchAndIndex_HTML(t *testing.T) {
	disableSSRFValidation(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!DOCTYPE html>
<html>
<head><title>Test</title></head>
<body>
<nav><a href="/">Home</a></nav>
<h1>Documentation</h1>
<p>This is test documentation content.</p>
<h2>API Reference</h2>
<p>The API supports GET and POST requests.</p>
<script>console.log('should be removed')</script>
<footer>Copyright 2024</footer>
</body>
</html>`)
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url":    ts.URL,
		"source": "test-html",
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "sections")
	assert.Contains(t, text, "test-html")
	assert.Contains(t, text, "Documentation")
	// Script/nav/footer content should be stripped
	assert.NotContains(t, text, "console.log")
	assert.NotContains(t, text, "Copyright 2024")
}

func TestFetchAndIndex_JSON(t *testing.T) {
	disableSSRFValidation(t)
	data := map[string]any{
		"name":    "capy",
		"version": "1.0.0",
		"config": map[string]any{
			"timeout": 30,
			"retries": 3,
		},
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(data)
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url":    ts.URL,
		"source": "test-json",
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "sections")
	assert.Contains(t, text, "test-json")
}

func TestFetchAndIndex_PlainText(t *testing.T) {
	disableSSRFValidation(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "Line 1: plain text content\nLine 2: more content\nLine 3: even more")
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url": ts.URL,
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "sections")
	assert.Contains(t, text, "plain text content")
}

func TestFetchAndIndex_Preview(t *testing.T) {
	disableSSRFValidation(t)
	// Large content — verify preview is truncated
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, strings.Repeat("A long line of text. ", 200))
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url": ts.URL,
	})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "truncated")
	assert.Contains(t, text, "search()")
}

func TestFetchAndIndex_MissingURL(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "Missing required parameter: url")
}

func TestFetchAndIndex_HTTPError(t *testing.T) {
	disableSSRFValidation(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url": ts.URL,
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "HTTP 404")
}

func TestFetchAndIndex_EmptyBody(t *testing.T) {
	disableSSRFValidation(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		// Write nothing
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url": ts.URL,
	})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "empty content")
}

func TestFetchAndIndex_AutoSource(t *testing.T) {
	disableSSRFValidation(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "content")
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{
		"url": ts.URL,
	})
	assert.False(t, r.IsError)
	// Should use URL as source label
	assert.Contains(t, resultText(r), ts.URL)
}

func TestFetchAndIndex_StatsTracking(t *testing.T) {
	disableSSRFValidation(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "some content for stats")
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	callFetchAndIndex(t, srv, map[string]any{
		"url": ts.URL,
	})
	snap := srv.stats.Snapshot()
	assert.Greater(t, snap.BytesIndexed, int64(0))
	assert.Equal(t, 1, snap.Calls["capy_fetch_and_index"])
}

// ─── HTML to Markdown conversion tests ─────────────────────────────────────────

func TestConvertHTMLToMarkdown_Basic(t *testing.T) {
	html := `<h1>Title</h1><p>Paragraph text.</p>`
	md, err := convertHTMLToMarkdown(html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
	require.NoError(t, err)
	assert.Contains(t, md, "Title")
	assert.Contains(t, md, "Paragraph text")
}

func TestConvertHTMLToMarkdown_StripsElements(t *testing.T) {
	html := `
<html>
<body>
<nav><a href="/">Nav Link</a></nav>
<header><h1>Site Header</h1></header>
<main><p>Main content</p></main>
<footer><p>Footer text</p></footer>
<script>alert('xss')</script>
<style>body { color: red }</style>
</body>
</html>`

	md, err := convertHTMLToMarkdown(html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
	require.NoError(t, err)
	assert.Contains(t, md, "Main content")
	assert.NotContains(t, md, "Nav Link")
	assert.NotContains(t, md, "Site Header")
	assert.NotContains(t, md, "Footer text")
	assert.NotContains(t, md, "alert")
	assert.NotContains(t, md, "color: red")
}

func TestConvertHTMLToMarkdown_PreservesCodeBlocks(t *testing.T) {
	html := `<pre><code>func main() {
    fmt.Println("hello")
}</code></pre>`

	md, err := convertHTMLToMarkdown(html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
	require.NoError(t, err)
	assert.Contains(t, md, "func main()")
	assert.Contains(t, md, "fmt.Println")
}

func TestConvertHTMLToMarkdown_GFMTables(t *testing.T) {
	html := `<table>
<thead><tr><th>Name</th><th>Age</th></tr></thead>
<tbody>
<tr><td>Alice</td><td>30</td></tr>
<tr><td>Bob</td><td>25</td></tr>
</tbody>
</table>`

	md, err := convertHTMLToMarkdown(html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
	require.NoError(t, err)
	assert.Contains(t, md, "Name")
	assert.Contains(t, md, "Alice")
	assert.Contains(t, md, "Bob")
	assert.Contains(t, md, "|")   // GFM pipe table syntax
	assert.Contains(t, md, "---") // GFM separator row
}

func TestConvertHTMLToMarkdown_StripsNoscript(t *testing.T) {
	html := `<p>Visible content</p><noscript><p>JavaScript required</p></noscript>`

	md, err := convertHTMLToMarkdown(html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
	require.NoError(t, err)
	assert.Contains(t, md, "Visible content")
	assert.NotContains(t, md, "JavaScript required")
}

func TestConvertHTMLToMarkdown_MalformedHTML(t *testing.T) {
	// Unclosed tags, missing elements — should not error
	html := `<h1>Title<p>No closing h1<div><span>Deeply nested</p></div>`

	md, err := convertHTMLToMarkdown(html, "text/html", testPageURL, store.DefaultMaxSourceBytes)
	require.NoError(t, err)
	assert.Contains(t, md, "Title")
	assert.Contains(t, md, "Deeply nested")
}

func TestConvertHTMLToMarkdown_EmptyInput(t *testing.T) {
	md, err := convertHTMLToMarkdown("", "text/html", testPageURL, store.DefaultMaxSourceBytes)
	require.ErrorIs(t, err, errNoReadableContent)
	assert.Empty(t, md)
}

func TestIsBinaryContent(t *testing.T) {
	t.Run("image content type", func(t *testing.T) {
		assert.True(t, isBinaryContent("image/png", []byte("PNG data")))
	})

	t.Run("pdf content type", func(t *testing.T) {
		assert.True(t, isBinaryContent("application/pdf", []byte("%PDF-1.4")))
	})

	t.Run("octet-stream", func(t *testing.T) {
		assert.True(t, isBinaryContent("application/octet-stream", []byte{0x00, 0x01}))
	})

	t.Run("html is not binary", func(t *testing.T) {
		assert.False(t, isBinaryContent("text/html", []byte("<html><body>Hello</body></html>")))
	})

	t.Run("json is not binary", func(t *testing.T) {
		assert.False(t, isBinaryContent("application/json", []byte(`{"key": "value"}`)))
	})

	t.Run("null bytes in body with non-text type", func(t *testing.T) {
		body := []byte("data\x00with\x00nulls")
		assert.True(t, isBinaryContent("application/json", body))
	})

	t.Run("clean text body", func(t *testing.T) {
		assert.False(t, isBinaryContent("text/plain", []byte("clean text content")))
	})

	t.Run("content type with charset parameter", func(t *testing.T) {
		assert.True(t, isBinaryContent("image/png; name=photo.png", []byte("PNG")))
		assert.False(t, isBinaryContent("text/html; charset=utf-8", []byte("<html>")))
	})

	t.Run("uppercase content type", func(t *testing.T) {
		assert.True(t, isBinaryContent("APPLICATION/PDF", []byte("%PDF")))
	})

	t.Run("text type skips null-byte check to avoid UTF-16 false positive", func(t *testing.T) {
		// UTF-16LE "Hi" = 0x48 0x00 0x69 0x00 — contains null bytes
		utf16Body := []byte{0x48, 0x00, 0x69, 0x00}
		assert.False(t, isBinaryContent("text/html; charset=utf-16", utf16Body))
		assert.False(t, isBinaryContent("text/plain", utf16Body))
		assert.False(t, isBinaryContent("application/xhtml+xml; charset=utf-16", utf16Body))
		assert.False(t, isBinaryContent("application/xhtml+xml", append([]byte{0xFF, 0xFE}, utf16Body...)))
		assert.True(t, isBinaryContent("application/xhtml+xml; charset=utf-8", utf16Body), "NULs in UTF-8 XHTML stay binary")
		assert.True(t, isBinaryContent("application/xhtml+xml; charset=utf-16", append([]byte{0xEF, 0xBB, 0xBF}, utf16Body...)), "a UTF-8 BOM overrides a UTF-16 header")
		assert.False(t, isBinaryContent("application/xhtml+xml; charset=ucs-2", utf16Body), "UTF-16 aliases are recognized")
	})

	t.Run("null byte beyond 512-byte window", func(t *testing.T) {
		body := make([]byte, 1024)
		for i := range body[:600] {
			body[i] = 'A'
		}
		body[600] = 0x00
		assert.False(t, isBinaryContent("application/json", body))
	})

	t.Run("empty body", func(t *testing.T) {
		assert.False(t, isBinaryContent("application/json", []byte{}))
	})
}

func TestFetchAndIndex_BinaryContent(t *testing.T) {
	// Only a bounded, valid media type is echoed, never remote parameters.
	tests := []struct {
		name, contentType, want string
	}{
		{"parameters dropped", "Image/PNG; name=\"" + strings.Repeat("x", 64) + "\"", "image/png"},
		{"overlong media type", "image/" + strings.Repeat("x", 4096), "unrecognized"},
		{"malformed media type", "image/png/" + strings.Repeat("x", 64), "unrecognized"},
		{"bare token", "attachment", "unrecognized"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			disableSSRFValidation(t)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				w.Write([]byte{0x89, 0x50, 0x4E, 0x47, 0x00}) // PNG magic bytes and a NUL
			}))
			defer ts.Close()

			srv := newTestServer(t, nil)
			r := callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "test-binary"})
			assert.True(t, r.IsError)
			assert.Contains(t, resultText(r), "binary content from "+ts.URL+" (Content-Type: "+tt.want+")")
			assert.NotContains(t, resultText(r), "xxxx")
		})
	}
}

// ─── TTL cache tests ─────────────────────────────────────────────────────────

func TestFetchAndIndex_CacheHit(t *testing.T) {
	disableSSRFValidation(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "cacheable content for testing")
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)

	// First call — should fetch and index
	r := callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "cache-test"})
	assert.False(t, r.IsError)
	assert.Contains(t, resultText(r), "sections")

	// Second call within TTL — should return cache hit
	r = callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "cache-test"})
	assert.False(t, r.IsError)
	text := resultText(r)
	assert.Contains(t, text, "Cache hit")
	assert.Contains(t, text, "cache-test")

	// Stats should track the cache hit and estimated bytes saved
	snap := srv.stats.Snapshot()
	assert.Equal(t, int64(1), snap.CacheHits)
	assert.Greater(t, snap.CacheBytesSaved, int64(0), "cache bytes saved should be estimated from chunk count")
}

func TestFetchAndIndex_ForceBypassesCache(t *testing.T) {
	disableSSRFValidation(t)
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "content version %d", calls)
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)

	// First call
	callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "force-test"})
	assert.Equal(t, 1, calls)

	// Second call with force — should re-fetch
	r := callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "force-test", "force": true})
	assert.False(t, r.IsError)
	assert.Equal(t, 2, calls)
	assert.NotContains(t, resultText(r), "Cache hit")
}

func TestFetchAndIndex_ExpiredCacheRefetches(t *testing.T) {
	disableSSRFValidation(t)
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "content version %d", calls)
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	// Set TTL to 0 so everything is immediately expired
	srv.config.Store.Cache.FetchTTLHours = 0

	callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "expire-test"})
	assert.Equal(t, 1, calls)

	// Second call — TTL is 0h so cache is expired, should re-fetch
	r := callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "expire-test"})
	assert.False(t, r.IsError)
	assert.Equal(t, 2, calls)
	assert.NotContains(t, resultText(r), "Cache hit")
}

// SSRF validation tests moved to ssrf_test.go (scheme + IP classification +
// transport-level DNS-rebinding defense).

func TestFetchAndIndex_BinaryBodyWithTextContentType(t *testing.T) {
	disableSSRFValidation(t)
	// Misconfigured server sends binary data with text Content-Type
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-custom")
		w.Write([]byte{0x00, 0x01, 0x02, 0x03}) // null bytes
	}))
	defer ts.Close()

	srv := newTestServer(t, nil)
	r := callFetchAndIndex(t, srv, map[string]any{"url": ts.URL, "source": "test-null-bytes"})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "binary content")
}
