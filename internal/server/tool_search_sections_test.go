package server

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"github.com/serpro69/capy/internal/config"
	"github.com/serpro69/capy/internal/store"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task 3 (knowledge-source-browsing): capy_search lists one stored source's
// sections when sections_of is present, and knowledge hits and receipts carry
// the ID and position that lead there.

const browseBudgetNotice = "Shared MCP server search budget:"

var (
	sourceIDRe     = regexp.MustCompile(`Source ID: (\d+)`)
	sectionsCallRe = regexp.MustCompile(`capy_search\((\{"sections_of":"\d+"[^)]*\})\)`)
	previewBodyRe  = regexp.MustCompile(`(?m)^  \| body of section (\d+)\.`)
)

// receiptSourceID returns the single source ID a reply names.
func receiptSourceID(t *testing.T, text string) string {
	t.Helper()
	matches := sourceIDRe.FindAllStringSubmatch(text, -1)
	require.Len(t, matches, 1, text)
	return matches[0][1]
}

// sectionsCallArgs decodes the arguments of the one generated capy_search call
// on a generated line that contains marker. Generated lines start with
// "Source ID: " or "Next page: "; stored text never starts a line with either,
// though an escaped label or title can hold the same words inside its own
// line. Passing the arguments back unchanged is how a reader follows a hit or
// a page.
func sectionsCallArgs(t *testing.T, text, marker string) map[string]any {
	t.Helper()
	var found []string
	for _, line := range strings.Split(text, "\n") {
		generated := strings.HasPrefix(line, "Source ID: ") || strings.HasPrefix(line, "Next page: ")
		if generated && strings.Contains(line, marker) {
			found = append(found, line)
		}
	}
	require.Len(t, found, 1, "one line with %q in:\n%s", marker, text)
	match := sectionsCallRe.FindStringSubmatch(found[0])
	require.NotNil(t, match, found[0])
	var args map[string]any
	require.NoError(t, json.Unmarshal([]byte(match[1]), &args))
	return args
}

// previewSections lists the fixture section numbers whose bodies a page shows.
func previewSections(text string) []int {
	var sections []int
	for _, match := range previewBodyRe.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(match[1])
		sections = append(sections, n)
	}
	return sections
}

const browseManualSections = 90

// browseManual is a 90-section source whose bodies name their own section.
// Sections 79 to 81 share a heading, so a title cannot tell them apart.
// Section 80 holds one term only the porter table matches ("annotated", from
// "annotating") and one only the trigram table matches ("illfeath", inside
// "quillfeather"). The last section carries "lastmarker".
func browseManual() string {
	var b strings.Builder
	for i := range browseManualSections {
		title, extra := fmt.Sprintf("manual %d", i), ""
		switch i {
		case 79, 81:
			title = "Recurring"
		case 80:
			title, extra = "Recurring", " A quillfeather pen for annotating margins."
		case browseManualSections - 1:
			extra = " lastmarker"
		}
		fmt.Fprintf(&b, "# %s\n\nbody of section %d.%s\n\n", title, i, extra)
	}
	return b.String()
}

// seedBrowseManual indexes the manual after shifting the trigram table, so a
// section's rowid differs between the two knowledge tables. It returns the
// manual's source ID and that of a smaller unrelated source.
func seedBrowseManual(t *testing.T, srv *Server) (manual, unrelated string) {
	t.Helper()
	r := callIndex(t, srv, map[string]any{"content": "# Other one\n\nfirst unrelated body\n\n# Other two\n\nsecond unrelated body", "source": "unrelated"})
	require.False(t, r.IsError, resultText(r))
	unrelated = receiptSourceID(t, resultText(r))
	execKnowledgeSQL(t, srv, strings.Repeat(`INSERT INTO chunks_trigram (title, content, source_id, content_type) VALUES ('pad', 'pad', 0, 'prose');`, 7))
	r = callIndex(t, srv, map[string]any{"content": browseManual(), "source": "manual"})
	require.False(t, r.IsError, resultText(r))
	require.Contains(t, resultText(r), fmt.Sprintf("Indexed %d sections", browseManualSections))
	return receiptSourceID(t, resultText(r)), unrelated
}

// execKnowledgeSQL changes the server's knowledge database through a second
// connection, for states the public interfaces cannot produce.
func execKnowledgeSQL(t *testing.T, srv *Server, statement string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite3", store.EncryptedDSN(srv.config.Store.Path, store.EncryptionKeyFromEnv()))
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(statement, args...)
	require.NoError(t, err)
}

// fixSearchClock pins the search budget's clock and returns a function that
// advances it.
func fixSearchClock(srv *Server, policy config.SearchConfig) (advance func(time.Duration)) {
	var clock atomic.Int64
	clock.Store(time.Unix(100, 0).UnixNano())
	srv.throttle.policy = policy
	srv.throttle.now = func() time.Time { return time.Unix(0, clock.Load()) }
	return func(d time.Duration) { clock.Add(int64(d)) }
}

// stdioSession drives the server's registered tools through the MCP stdio
// transport, so arguments arrive as a client's JSON decodes and replies are
// read as a client reads them. One request is outstanding at a time.
type stdioSession struct {
	t       *testing.T
	input   *io.PipeWriter
	replies chan json.RawMessage
	nextID  int
}

type stdioReply struct {
	text    string
	isError bool
}

func newStdioSession(t *testing.T, srv *Server) *stdioSession {
	t.Helper()
	srv.registerToolsForTest()
	ctx, cancel := context.WithCancel(context.Background())
	inRead, inWrite := io.Pipe()
	outRead, outWrite := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = mcpserver.NewStdioServer(srv.mcpServer).Listen(ctx, inRead, outWrite)
		outWrite.Close()
	}()
	s := &stdioSession{t: t, input: inWrite, replies: make(chan json.RawMessage)}
	go func() {
		defer close(s.replies)
		scanner := bufio.NewScanner(outRead)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			s.replies <- json.RawMessage(append([]byte(nil), scanner.Bytes()...))
		}
	}()
	t.Cleanup(func() {
		cancel()
		inWrite.Close()
		outRead.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("stdio server did not stop")
		}
	})
	var initialized map[string]any
	s.request("initialize", json.RawMessage(`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"fixture","version":"1"}}`), &initialized)
	_, err := io.WriteString(s.input, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	require.NoError(t, err)
	return s
}

// request sends one JSON-RPC request and decodes its result.
func (s *stdioSession) request(method string, params json.RawMessage, result any) {
	s.t.Helper()
	s.nextID++
	message, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": s.nextID, "method": method, "params": params})
	require.NoError(s.t, err)
	_, err = s.input.Write(append(message, '\n'))
	require.NoError(s.t, err)
	for {
		select {
		case raw, open := <-s.replies:
			require.True(s.t, open, "stdio server closed its output")
			var response struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			require.NoError(s.t, json.Unmarshal(raw, &response))
			if response.ID == nil {
				continue // a notification
			}
			require.Equal(s.t, s.nextID, *response.ID)
			require.Empty(s.t, response.Error, "JSON-RPC error")
			require.NoError(s.t, json.Unmarshal(response.Result, result))
			return
		case <-time.After(30 * time.Second):
			s.t.Fatalf("no reply to %s", method)
		}
	}
}

// call invokes a tool with arguments encoded exactly as given, so a test can
// send a JSON number that a Go map would not carry exactly.
func (s *stdioSession) call(tool, arguments string) stdioReply {
	s.t.Helper()
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	params := fmt.Sprintf(`{"name":%q,"arguments":%s}`, tool, arguments)
	s.request("tools/call", json.RawMessage(params), &result)
	require.Len(s.t, result.Content, 1)
	return stdioReply{text: result.Content[0].Text, isError: result.IsError}
}

// search calls capy_search with args.
func (s *stdioSession) search(args map[string]any) stdioReply {
	s.t.Helper()
	encoded, err := json.Marshal(args)
	require.NoError(s.t, err)
	return s.call("capy_search", string(encoded))
}

func TestSearchSections_Validation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAPY_VAULT_KEY", testVaultSweepKey)
	srv := newTestServer(t, nil)
	const echo = "ECHOMARKER"
	for _, tt := range []struct {
		name  string
		args  map[string]any
		names string
	}{
		{"position without a source", map[string]any{"after_section": "p.5"}, `"after_section"`},
		{"position with a query", map[string]any{"query": "marker", "after_section": "p.5"}, `"after_section"`},
		{"null position with queries", map[string]any{"queries": []any{"marker"}, "after_section": nil}, `"after_section"`},

		{"queries", map[string]any{"sections_of": "42", "queries": []any{"marker"}}, `"queries"`},
		{"empty queries", map[string]any{"sections_of": "42", "queries": []any{}}, `"queries"`},
		{"null queries", map[string]any{"sections_of": "42", "queries": nil}, `"queries"`},
		{"query alias", map[string]any{"sections_of": "42", "query": "marker"}, `"query"`},
		{"empty query alias", map[string]any{"sections_of": "42", "query": ""}, `"query"`},
		{"source filter", map[string]any{"sections_of": "42", "source": "manual"}, `"source"`},
		{"empty kinds", map[string]any{"sections_of": "42", "include_kinds": []any{}}, `"include_kinds"`},
		{"project", map[string]any{"sections_of": "42", "project": ""}, `"project"`},
		{"default all projects", map[string]any{"sections_of": "42", "all_projects": false}, `"all_projects"`},
		{"unknown argument", map[string]any{"sections_of": "42", "after_sections": echo}, `unsupported parameter "after_sections" with sections_of`},
		{"first of several", map[string]any{"sections_of": "42", "source": "", "include_kinds": []any{}}, `unsupported parameter "include_kinds"`},

		{"numeric JSON ID", map[string]any{"sections_of": float64(42)}, `"sections_of"`},
		{"integer ID", map[string]any{"sections_of": 42}, `"sections_of"`},
		{"null ID", map[string]any{"sections_of": nil}, `"sections_of"`},
		{"array ID", map[string]any{"sections_of": []any{"42"}}, `"sections_of"`},
		{"empty ID", map[string]any{"sections_of": ""}, `"sections_of"`},
		{"zero ID", map[string]any{"sections_of": "0"}, `"sections_of"`},
		{"leading zero", map[string]any{"sections_of": "042"}, `"sections_of"`},
		{"signed ID", map[string]any{"sections_of": "+42"}, `"sections_of"`},
		{"spaced ID", map[string]any{"sections_of": " 42"}, `"sections_of"`},
		{"overflowing ID", map[string]any{"sections_of": "9223372036854775808"}, `"sections_of"`},
		{"label instead of ID", map[string]any{"sections_of": echo}, `"sections_of"`},

		{"unknown tag", map[string]any{"sections_of": "42", "after_section": "x.5"}, `"after_section"`},
		{"uppercase tag", map[string]any{"sections_of": "42", "after_section": "P.5"}, `"after_section"`},
		{"missing separator", map[string]any{"sections_of": "42", "after_section": "p5"}, `"after_section"`},
		{"missing rowid", map[string]any{"sections_of": "42", "after_section": "t."}, `"after_section"`},
		{"rowid leading zero", map[string]any{"sections_of": "42", "after_section": "t.05"}, `"after_section"`},
		{"rowid zero", map[string]any{"sections_of": "42", "after_section": "p.0"}, `"after_section"`},
		{"rowid overflow", map[string]any{"sections_of": "42", "after_section": "p.9223372036854775808"}, `"after_section"`},
		{"trailing text", map[string]any{"sections_of": "42", "after_section": "p.5 " + echo}, `"after_section"`},
		{"empty position", map[string]any{"sections_of": "42", "after_section": ""}, `"after_section"`},
		{"numeric position", map[string]any{"sections_of": "42", "after_section": 5}, `"after_section"`},
		{"null position", map[string]any{"sections_of": "42", "after_section": nil}, `"after_section"`},

		{"limit nine", map[string]any{"sections_of": "42", "limit": 9}, `"limit"`},
		{"limit zero", map[string]any{"sections_of": "42", "limit": 0}, `"limit"`},
		{"negative limit", map[string]any{"sections_of": "42", "limit": -1}, `"limit"`},
		{"fractional limit", map[string]any{"sections_of": "42", "limit": 2.5}, `"limit"`},
		{"NaN limit", map[string]any{"sections_of": "42", "limit": math.NaN()}, `"limit"`},
		{"infinite limit", map[string]any{"sections_of": "42", "limit": math.Inf(1)}, `"limit"`},
		{"string nine", map[string]any{"sections_of": "42", "limit": "9"}, `"limit"`},
		{"string zero", map[string]any{"sections_of": "42", "limit": "0"}, `"limit"`},
		{"padded string", map[string]any{"sections_of": "42", "limit": "03"}, `"limit"`},
		{"spaced string", map[string]any{"sections_of": "42", "limit": " 3"}, `"limit"`},
		{"decimal string", map[string]any{"sections_of": "42", "limit": "3.0"}, `"limit"`},
		{"signed string", map[string]any{"sections_of": "42", "limit": "+3"}, `"limit"`},
		{"string ten", map[string]any{"sections_of": "42", "limit": "10"}, `"limit"`},
		{"empty string limit", map[string]any{"sections_of": "42", "limit": ""}, `"limit"`},
		{"boolean limit", map[string]any{"sections_of": "42", "limit": true}, `"limit"`},
		{"null limit", map[string]any{"sections_of": "42", "limit": nil}, `"limit"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := callSearch(t, srv, tt.args)
			out := resultText(r)
			assert.True(t, r.IsError, out)
			assert.Contains(t, out, tt.names)
			assert.NotContains(t, out, browseBudgetNotice, "an invalid request is not admitted")
			assert.NotContains(t, out, echo, "input is not echoed")
		})
	}
	t.Run("unsupported name is bounded and redacted", func(t *testing.T) {
		name := "ghp_" + strings.Repeat("A", 36) + strings.Repeat("k", 5000)
		r := callSearch(t, srv, map[string]any{"sections_of": "42", name: true})
		out := resultText(r)
		assert.True(t, r.IsError)
		assert.NotContains(t, out, "ghp_")
		assert.LessOrEqual(t, len(out), 512)
		assert.NotContains(t, out, browseBudgetNotice)
	})
	// Nothing above reached credentials, either store, the budget or stats.
	assert.Nil(t, srv.store)
	assert.Nil(t, srv.vault)
	assert.Empty(t, srv.stats.Snapshot().Calls)
	assert.Zero(t, srv.throttle.count)

	// Each accepted page size is admitted with the raw request; the shared
	// budget, not validation, reduces it.
	for i, limit := range []any{1, 8, float64(3), int64(2), "1", "8"} {
		r := callSearch(t, srv, map[string]any{"sections_of": "42", "limit": limit})
		out := resultText(r)
		assert.True(t, r.IsError, "source 42 is not stored: %s", out)
		assert.Contains(t, out, "source 42 is not stored")
		assert.Contains(t, out, fmt.Sprintf("search call #%d/8", i+1), "limit %v", limit)
	}
	assert.Nil(t, srv.vault, "a page never opens the vault")
}

// A label made of digits is still a label: sections_of selects by ID and the
// keyword source filter by label substring.
func TestSearchSections_NumericLabelStaysKeywordSelector(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callIndex(t, srv, map[string]any{"content": "# Padding\n\nfiller text", "source": "padding"})
	require.False(t, r.IsError, resultText(r))
	r = callIndex(t, srv, map[string]any{"content": "# Numbered\n\nnumericlabelmarker text", "source": "42"})
	require.False(t, r.IsError, resultText(r))
	id := receiptSourceID(t, resultText(r))
	require.NotEqual(t, "42", id)

	r = callSearch(t, srv, map[string]any{"queries": []any{"numericlabelmarker"}, "source": "42"})
	out := resultText(r)
	require.False(t, r.IsError, out)
	assert.Contains(t, out, "--- [42] ---")
	assert.Contains(t, out, "Source ID: "+id+" · Sections after this result: ")

	r = callSearch(t, srv, map[string]any{"sections_of": "42"})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "source 42 is not stored")

	r = callSearch(t, srv, map[string]any{"sections_of": id})
	require.False(t, r.IsError, resultText(r))
	assert.Contains(t, resultText(r), `Source `+id+` "42" (durable): 1 stored sections`)
}

// A source ID above 2^53 is exact as a decimal string. The same digits as a
// JSON number would arrive rounded to a different ID, so a number is refused.
func TestSearchSections_SourceIDAboveFloatPrecision(t *testing.T) {
	const id = "9007199254740993" // 2^53 + 1
	srv := newTestServer(t, nil)
	r := callIndex(t, srv, map[string]any{"content": "# First\n\nfiller", "source": "first"})
	require.False(t, r.IsError, resultText(r))
	execKnowledgeSQL(t, srv, `UPDATE sqlite_sequence SET seq = 9007199254740991 WHERE name = 'sources'`)
	// The neighbour a rounded number would select.
	r = callIndex(t, srv, map[string]any{"content": "# Neighbour\n\nneighbour body", "source": "neighbour"})
	require.False(t, r.IsError, resultText(r))
	require.Equal(t, "9007199254740992", receiptSourceID(t, resultText(r)))
	r = callIndex(t, srv, map[string]any{"content": "# Large one\n\nlargeidmarker body\n\n# Large two\n\nsecond large body", "source": "large"})
	require.False(t, r.IsError, resultText(r))
	require.Equal(t, id, receiptSourceID(t, resultText(r)))

	session := newStdioSession(t, srv)
	page := session.search(map[string]any{"sections_of": id})
	require.False(t, page.isError, page.text)
	assert.Contains(t, page.text, `Source `+id+` "large" (durable): 2 stored sections`)

	hit := session.search(map[string]any{"queries": []string{"largeidmarker"}})
	require.False(t, hit.isError, hit.text)
	follow := sectionsCallArgs(t, hit.text, "Sections after this result: ")
	assert.Equal(t, id, follow["sections_of"])
	next := session.search(follow)
	require.False(t, next.isError, next.text)
	assert.Contains(t, next.text, `- "Large two"`)
	assert.NotContains(t, next.text, `- "Large one"`)

	number := session.call("capy_search", `{"sections_of":`+id+`}`)
	assert.True(t, number.isError)
	assert.Contains(t, number.text, `invalid parameter "sections_of"`)
	assert.NotContains(t, number.text, "neighbour")
	assert.NotContains(t, number.text, browseBudgetNotice)
}

// The reader's journey over the stdio transport: follow a ranked hit from each
// knowledge table to exactly the next section, then page on through the shared
// budget's taper and block, retry after the reset and reach the end.
func TestSearchSections_StdioJourney(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := newTestServer(t, nil)
	policy := config.SearchConfig{WindowMS: 60000, TaperAfter: 3, BlockAfter: 5}
	advance := fixSearchClock(srv, policy)
	manual, unrelated := seedBrowseManual(t, srv)
	session := newStdioSession(t, srv)

	var tools struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties map[string]struct {
					Type string `json:"type"`
				} `json:"properties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	session.request("tools/list", json.RawMessage(`{}`), &tools)
	declared := false
	for _, tool := range tools.Tools {
		if tool.Name == "capy_search" {
			declared = true
			assert.Equal(t, "string", tool.InputSchema.Properties["sections_of"].Type)
			assert.Equal(t, "string", tool.InputSchema.Properties["after_section"].Type)
			assert.Equal(t, "number", tool.InputSchema.Properties["limit"].Type)
		}
	}
	require.True(t, declared)

	// tracked sums the replies that were admitted; each must end with the
	// notice of its own admission.
	var tracked int64
	admitted := func(reply stdioReply, call, limit int) {
		t.Helper()
		tracked += int64(len(reply.text))
		assert.Equal(t, 1, strings.Count(reply.text, browseBudgetNotice), reply.text)
		assert.Contains(t, reply.text, fmt.Sprintf("search call #%d/%d in this window. ", call, policy.BlockAfter))
		assert.Contains(t, reply.text, fmt.Sprintf(" limited to %d/", limit))
		assert.Contains(t, reply.text, "resets in 60000 ms")
		assert.Equal(t, limit == 0, strings.Contains(reply.text, "BLOCKED"))
	}

	// Call 1: a keyword hit only the trigram table can supply.
	hit := session.search(map[string]any{"queries": []string{"illfeath"}})
	require.False(t, hit.isError, hit.text)
	admitted(hit, 1, 2)
	assert.Contains(t, hit.text, "Results limited to 2/query")
	assert.Contains(t, hit.text, "body of section 80.")
	fromTrigram := sectionsCallArgs(t, hit.text, "Sections after this result: ")
	assert.Equal(t, manual, fromTrigram["sections_of"])
	require.True(t, strings.HasPrefix(fromTrigram["after_section"].(string), "t."), "%v", fromTrigram)
	assert.NotContains(t, fromTrigram, "limit")

	// Call 2: the default page of three is served as two before the taper.
	page := session.search(fromTrigram)
	require.False(t, page.isError, page.text)
	admitted(page, 2, 2)
	assert.Contains(t, page.text, "Sections limited to 2/page")
	assert.NotContains(t, page.text, "queries array", "batching advice belongs to keyword replies")
	assert.Contains(t, page.text, fmt.Sprintf(`Source %s "manual" (durable): %d stored sections`, manual, browseManualSections))
	assert.Equal(t, []int{81, 82}, previewSections(page.text), page.text)
	assert.Contains(t, page.text, `- "Recurring" (`)
	afterTrigramPage := sectionsCallArgs(t, page.text, "Next page: ")
	assert.Equal(t, manual, afterTrigramPage["sections_of"])
	assert.True(t, strings.HasPrefix(afterTrigramPage["after_section"].(string), "t."))
	assert.NotContains(t, afterTrigramPage, "limit", "a default page size is not repeated")

	// Call 3: the same section found through the porter table has another rowid.
	hit = session.search(map[string]any{"queries": []string{"annotated"}})
	require.False(t, hit.isError, hit.text)
	admitted(hit, 3, 2)
	fromPorter := sectionsCallArgs(t, hit.text, "Sections after this result: ")
	require.True(t, strings.HasPrefix(fromPorter["after_section"].(string), "p."), "%v", fromPorter)
	assert.NotEqual(t, fromPorter["after_section"].(string)[2:], fromTrigram["after_section"].(string)[2:], "the fixture offsets the two tables")

	// Call 4: tapered. An explicit limit of eight is admitted and served as one.
	fromPorter["limit"] = 8
	page = session.search(fromPorter)
	require.False(t, page.isError, page.text)
	admitted(page, 4, 1)
	assert.Equal(t, []int{81}, previewSections(page.text), page.text)
	next := sectionsCallArgs(t, page.text, "Next page: ")
	assert.Equal(t, float64(8), next["limit"], "an explicit page size is repeated")
	assert.True(t, strings.HasPrefix(next["after_section"].(string), "p."), "a page continues in its own table")

	// Call 5: still tapered.
	page = session.search(next)
	require.False(t, page.isError, page.text)
	admitted(page, 5, 1)
	assert.Equal(t, []int{82}, previewSections(page.text))
	next = sectionsCallArgs(t, page.text, "Next page: ")

	// Call 6: blocked. The reply has no page and says when to retry.
	blocked := session.search(next)
	assert.True(t, blocked.isError)
	admitted(blocked, 6, 0)
	assert.Contains(t, blocked.text, "Retry the same arguments after the reset time below")
	assert.NotContains(t, blocked.text, "Source "+manual)
	assert.Empty(t, previewSections(blocked.text))

	// After the reset the same arguments continue where the reader stopped.
	advance(time.Duration(policy.WindowMS) * time.Millisecond)
	seen := []int{}
	for call := 1; ; call++ {
		limit := 2
		if call > policy.TaperAfter {
			limit = 1
		}
		page = session.search(next)
		require.False(t, page.isError, page.text)
		admitted(page, call, limit)
		shown := previewSections(page.text)
		require.Len(t, shown, min(limit, browseManualSections-83-len(seen)), page.text)
		seen = append(seen, shown...)
		if !strings.Contains(page.text, "Next page: ") {
			break
		}
		next = sectionsCallArgs(t, page.text, "Next page: ")
		require.Less(t, call, policy.BlockAfter, "the fixture reaches the end before the block")
	}
	assert.Equal(t, []int{83, 84, 85, 86, 87, 88, 89}, seen, "every remaining section once, in order")

	// A hit on the last section still gives a position; it opens an empty page.
	advance(time.Duration(policy.WindowMS) * time.Millisecond)
	hit = session.search(map[string]any{"queries": []string{"lastmarker"}})
	require.False(t, hit.isError, hit.text)
	admitted(hit, 1, 2)
	atEnd := sectionsCallArgs(t, hit.text, "Sections after this result: ")
	page = session.search(atEnd)
	assert.False(t, page.isError, page.text)
	admitted(page, 2, 2)
	assert.Contains(t, page.text, "No sections after this position.")
	assert.NotContains(t, page.text, "Next page: ")
	assert.Empty(t, previewSections(page.text))

	// A position from one source does not open another.
	foreign := session.search(map[string]any{"sections_of": unrelated, "after_section": atEnd["after_section"]})
	assert.True(t, foreign.isError)
	admitted(foreign, 3, 2)
	assert.Contains(t, foreign.text, fmt.Sprintf(`position %s is not a section of source %s. Start again with capy_search({"sections_of":"%s"}).`, atEnd["after_section"], unrelated, unrelated))

	// A well-formed ID that is not stored is a counted miss.
	missing := session.search(map[string]any{"sections_of": "777777"})
	assert.True(t, missing.isError)
	admitted(missing, 4, 1)
	assert.Contains(t, missing.text, "source 777777 is not stored in this knowledge database")

	// A JSON number is invalid and is not counted: the next call is the fifth.
	number := session.call("capy_search", `{"sections_of":`+manual+`}`)
	assert.True(t, number.isError)
	assert.NotContains(t, number.text, browseBudgetNotice)
	page = session.search(map[string]any{"sections_of": manual, "limit": "8"})
	require.False(t, page.isError, page.text)
	admitted(page, 5, 1)
	assert.Equal(t, []int{0}, previewSections(page.text), "a page without a position starts at the first section")
	assert.Equal(t, float64(8), sectionsCallArgs(t, page.text, "Next page: ")["limit"])

	assert.Equal(t, tracked, srv.stats.Snapshot().BytesReturned["capy_search"], "every admitted reply is tracked, and nothing else")
}

// A blocked page returns before any store is opened.
func TestSearchSections_BlockedOpensNoStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAPY_VAULT_KEY", testVaultSweepKey)
	srv := newTestServer(t, nil)
	fixSearchClock(srv, config.SearchConfig{WindowMS: 60000, TaperAfter: 1, BlockAfter: 2})
	srv.throttle.advance(1)
	srv.throttle.advance(1)
	r := callSearch(t, srv, map[string]any{"sections_of": "1"})
	out := resultText(r)
	assert.True(t, r.IsError)
	assert.Contains(t, out, "BLOCKED")
	assert.Contains(t, out, "search call #3/2 in this window. Sections limited to 0/page.")
	assert.Nil(t, srv.store)
	assert.Nil(t, srv.vault)
	assert.Equal(t, int64(len(out)), srv.stats.Snapshot().BytesReturned["capy_search"])
}

// A failed read is an admitted error: it keeps its notice and is tracked.
func TestSearchSections_ReadFailureKeepsNotice(t *testing.T) {
	srv := newTestServer(t, nil)
	r := callIndex(t, srv, map[string]any{"content": "# One\n\nbody", "source": "one"})
	require.False(t, r.IsError, resultText(r))
	id := receiptSourceID(t, resultText(r))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"sections_of": id}
	result, err := srv.handleSearch(ctx, req)
	require.NoError(t, err)
	out := resultText(result)
	assert.True(t, result.IsError, out)
	assert.Contains(t, out, "Error: reading knowledge sections: ")
	assert.Contains(t, out, "context canceled")
	assert.Contains(t, out, "search call #1/8 in this window. Sections limited to 2/page.")
	assert.NotContains(t, out, `"one"`)
	assert.Equal(t, int64(len(out)), srv.stats.Snapshot().BytesReturned["capy_search"])
}

// A request that is already cancelled when it is admitted is charged and
// answered, but does not open or initialize the knowledge store.
func TestSearchSections_CancelledBeforeReadOpensNoStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := newTestServer(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"sections_of": "1"}
	result, err := srv.handleSearch(ctx, req)
	require.NoError(t, err)
	out := resultText(result)
	assert.True(t, result.IsError, out)
	assert.Contains(t, out, "Error: reading knowledge sections: context canceled")
	assert.Contains(t, out, "search call #1/8 in this window. Sections limited to 2/page.")
	assert.Nil(t, srv.store)
	_, statErr := os.Stat(srv.config.Store.Path)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "no database file is created")
	assert.Equal(t, int64(len(out)), srv.stats.Snapshot().BytesReturned["capy_search"])
}

// A page shows what is stored. It opens no vault and does not re-read a
// backing file that changed after indexing.
func TestSearchSections_ReadsStoredContentOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAPY_VAULT_KEY", testVaultSweepKey)
	project := t.TempDir()
	srv := newTestServerWithProjectDir(t, nil, project)
	path := filepath.Join(project, "guide.md")
	require.NoError(t, os.WriteFile(path, []byte("# Guide\n\noriginalstoredbody\n"), 0o600))
	r := callIndex(t, srv, map[string]any{"path": path})
	require.False(t, r.IsError, resultText(r))
	id := receiptSourceID(t, resultText(r))
	require.NoError(t, os.WriteFile(path, []byte("# Guide\n\nreplacedondiskbody\n"), 0o600))
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(path, later, later))

	r = callSearch(t, srv, map[string]any{"sections_of": id})
	out := resultText(r)
	require.False(t, r.IsError, out)
	assert.Contains(t, out, "originalstoredbody")
	assert.NotContains(t, out, "replacedondiskbody")
	assert.Nil(t, srv.vault)

	// The fixture is refreshable: a keyword search re-reads the file. That
	// replaces the source, so the ID the page used is no longer stored.
	r = callSearch(t, srv, map[string]any{"queries": []any{"replacedondiskbody"}, "source": "guide.md"})
	require.False(t, r.IsError, resultText(r))
	assert.Contains(t, resultText(r), "replacedondiskbody")
	assert.NotEqual(t, id, receiptSourceID(t, resultText(r)))
	r = callSearch(t, srv, map[string]any{"sections_of": id})
	assert.True(t, r.IsError)
	assert.Contains(t, resultText(r), "source "+id+" is not stored in this knowledge database")
}

// An empty stored source is a successful page without a continuation.
func TestSearchSections_EmptySource(t *testing.T) {
	srv := newTestServer(t, nil)
	indexed, err := srv.getStore().IndexChunked("empty transcript", "empty", "plaintext", store.KindDurable, nil)
	require.NoError(t, err)
	r := callSearch(t, srv, map[string]any{"sections_of": strconv.FormatInt(indexed.SourceID, 10)})
	out := resultText(r)
	require.False(t, r.IsError, out)
	assert.True(t, strings.HasPrefix(out, fmt.Sprintf("Source %d \"empty\" (durable): 0 stored sections\n\nThis source has no sections.\n\n%s", indexed.SourceID, browseBudgetNotice)), out)
	assert.NotContains(t, out, "Next page: ")
}

// A session row kept in knowledge from before the vault owned sessions is
// found and opened without a vault, and is labelled as legacy knowledge.
func TestSearchSections_LegacySessionRowWithoutVault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CAPY_VAULT_KEY", "")
	srv := newTestServer(t, nil)
	indexed, err := srv.getStore().IndexChunked("legacysessionmarker first\nsecond turn", "session:legacy-uuid", "plaintext", store.KindSession, []store.Chunk{
		{Title: "Turn 1", Content: "legacysessionmarker first"},
		{Title: "Turn 2", Content: "second turn"},
	})
	require.NoError(t, err)
	id := strconv.FormatInt(indexed.SourceID, 10)

	r := callSearch(t, srv, map[string]any{"queries": []any{"legacysessionmarker"}, "include_kinds": []any{"session"}})
	out := resultText(r)
	require.False(t, r.IsError, out)
	assert.Contains(t, out, "--- [session:legacy-uuid] (knowledge) ---")
	follow := sectionsCallArgs(t, out, "Sections after this result: ")
	assert.Equal(t, id, follow["sections_of"])

	r = callSearch(t, srv, follow)
	out = resultText(r)
	require.False(t, r.IsError, out)
	assert.Contains(t, out, fmt.Sprintf(`Source %s "session:legacy-uuid" (legacy session knowledge): 2 stored sections`, id))
	assert.Contains(t, out, `- "Turn 2" (11 bytes)`)
	assert.NotContains(t, out, `- "Turn 1"`)
	assert.Nil(t, srv.getVault())
}

// A vault hit keeps its session identity: it names no knowledge source and no
// section position, alone or beside a knowledge hit for the same query.
func TestSearchSections_VaultHitKeepsItsIdentity(t *testing.T) {
	block := vaultBlock(vault.SearchResult{SessionUUID: "uuid", Title: "title", Snippet: "passage", HasChunkIndex: true})
	assert.NotContains(t, block, "Source ID")
	assert.NotContains(t, block, "sections_of")

	projectDir, uuid, _ := setupVaultSweepProject(t)
	t.Setenv("CAPY_VAULT_KEY", testVaultSweepKey)
	srv := newTestServerWithProjectDir(t, nil, projectDir)
	srv.vaultSweep(context.Background())
	seedDurableDBGuide(t, srv)
	r := callSearch(t, srv, map[string]any{"queries": []any{"configure the database"}})
	out := resultText(r)
	require.False(t, r.IsError, out)
	groups, _ := replyGroups(t, out)
	require.Len(t, groups, 1)
	var knowledge, session int
	for _, entry := range groups[0] {
		switch {
		case strings.Contains(entry, "--- [session:"+uuid+"] ---"):
			session++
			assert.NotContains(t, entry, "Source ID")
			assert.NotContains(t, entry, "sections_of")
		case strings.Contains(entry, "--- [db-guide] ---"):
			knowledge++
			assert.Contains(t, entry, "\nSource ID: ")
			assert.Contains(t, entry, `· Sections after this result: capy_search({"sections_of":"`)
		}
	}
	assert.Equal(t, 1, knowledge, out)
	assert.Equal(t, 1, session, out)
}

// The browse line is part of a hit's bounded block, and a row retrieval did
// not locate can still be opened from its source's first section.
func TestKnowledgeHit_BrowseLine(t *testing.T) {
	located := knowledgeBlock(store.SearchResult{Label: "label", Title: "title", Content: "body", SourceID: 42, Table: "chunks_trigram", RowID: 905}, "body")
	assert.Equal(t, "--- [label] ---\n### title\nSource ID: 42 · Sections after this result: capy_search({\"sections_of\":\"42\",\"after_section\":\"t.905\"})\n\nbody", located)

	unlocated := knowledgeBlock(store.SearchResult{Label: "label", Title: "title", Content: "body", SourceID: 42}, "body")
	assert.Equal(t, "--- [label] ---\n### title\nSource ID: 42 · List sections: capy_search({\"sections_of\":\"42\"})\n\nbody", unlocated)

	huge := strings.Repeat("ű", 5000)
	largest := knowledgeBlock(store.SearchResult{
		Label: "session:" + huge, Title: huge, Content: strings.Repeat("needle ", 2000),
		SourceID: math.MaxInt64, Table: "chunks_trigram", RowID: math.MaxInt64,
	}, "needle")
	number := fmt.Sprintf("[%d] ", searchReplyMaxBytes)
	assert.LessOrEqual(t, len(hitSeparator)+len(number)+len(largest), searchHitMaxBytes)
	assert.Contains(t, largest, fmt.Sprintf(`"after_section":"t.%d"`, int64(math.MaxInt64)))
}

// The largest page: every metadata field at its limit and previews made of
// line breaks, which the gutter expands about fivefold. It stays far inside
// the reply budget.
func TestSearchSections_ReplyBound(t *testing.T) {
	srv := newTestServer(t, nil)
	huge := strings.Repeat("界", 4000)
	chunks := make([]store.Chunk, 4)
	for i := range chunks {
		chunks[i] = store.Chunk{Title: huge, Content: strings.Repeat("\n", 4000)}
	}
	indexed, err := srv.getStore().IndexChunked(huge, huge, "plaintext", store.KindDurable, chunks)
	require.NoError(t, err)
	before := trackedSearchBytes(srv)
	r := callSearch(t, srv, map[string]any{"sections_of": strconv.FormatInt(indexed.SourceID, 10), "limit": 8})
	require.False(t, r.IsError, resultText(r))
	text := assertBoundedReply(t, srv, r, before)
	assert.Equal(t, 2, strings.Count(text, "\n- \""), text)
	assert.Contains(t, text, "Next page: ")
	// Two admitted sections, each a 160-byte title and a 500-byte preview whose
	// every line carries the gutter, plus the 512-byte label, the continuation
	// and the notice: about 6.4 KiB.
	assert.Greater(t, len(text), 2*len(terminal.Gutter)*(store.SectionPreviewBytes-8))
	assert.LessOrEqual(t, len(text), 8192)
}
