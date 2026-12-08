package store_test

import (
	"bytes"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serpro69/capy/internal/sanitize"
	"github.com/serpro69/capy/internal/store"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/stretchr/testify/require"
)

// The section page workload (docs/feat/done/knowledge-source-browsing/
// implementation.md § Verification) measures a browse page on an encrypted
// store of about 50,000 unrelated 300-byte sections, with an eight-section
// source near each end. source_id is UNINDEXED in both FTS tables, so finding
// the first row of a late source, or the end of an early one, scans the rows
// in between. The fixture takes about two minutes to build, so the test runs
// only when CAPY_SECTION_PAGE_WORKLOAD=1.
//
// It reports timings and query plans and asserts only what a page must
// contain: the interactive target is judged from the record, not by this test.
// It is in the external test package because the page renderer,
// internal/terminal, imports this package.
const (
	workloadKey            = "section-page-workload-synthetic-key-0123456789"
	workloadSectionBytes   = 300
	workloadFillerSources  = 100
	workloadFillerSections = 500
	workloadManualSections = 8
	workloadTimedCalls     = 5
	workloadOversizedBytes = 1 << 20
	workloadTarget         = 250 * time.Millisecond
)

var workloadWords = strings.Fields(`anchor basalt cedar delta ember fathom garnet harbor inlet juniper
	kelp lantern meadow nectar orchard pebble quarry rudder saddle timber umber valley willow yarrow zenith`)

// workloadText returns size bytes of words drawn in a seeded order, broken
// into lines of about 80 bytes.
func workloadText(seed uint64, size int, words []string) string {
	rng := rand.New(rand.NewPCG(seed, 0))
	var b strings.Builder
	b.Grow(size + 32)
	line := 0
	for b.Len() < size {
		word := words[rng.IntN(len(words))]
		b.WriteString(word)
		if line += len(word) + 1; line >= 80 {
			b.WriteByte('\n')
			line = 0
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()[:size]
}

func workloadTitle(label string, section int) string {
	return fmt.Sprintf("%s section %d", label, section)
}

// indexWorkloadSource stores one source through the ordinary index
// transaction, including its periodic FTS optimize, and returns its ID.
func indexWorkloadSource(t *testing.T, st *store.ContentStore, label string, bodies []string) int64 {
	t.Helper()
	chunks := make([]store.Chunk, len(bodies))
	for i, body := range bodies {
		chunks[i] = store.Chunk{Title: workloadTitle(label, i+1), Content: body}
	}
	result, err := st.IndexChunked(strings.Join(bodies, "\n"), label, "plaintext", store.KindDurable, chunks)
	require.NoError(t, err)
	require.Equal(t, len(bodies), result.RetainedChunks)
	return result.SourceID
}

var workloadRowIDSQL = map[store.SectionTable]string{
	store.SectionTablePorter:  `SELECT rowid FROM chunks WHERE source_id = ? ORDER BY rowid`,
	store.SectionTableTrigram: `SELECT rowid FROM chunks_trigram WHERE source_id = ? ORDER BY rowid`,
}

func workloadRowIDs(t *testing.T, db *sql.DB, table store.SectionTable, sourceID int64) []int64 {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), workloadRowIDSQL[table], sourceID)
	require.NoError(t, err)
	defer rows.Close()
	var rowIDs []int64
	for rows.Next() {
		var rowID int64
		require.NoError(t, rows.Scan(&rowID))
		rowIDs = append(rowIDs, rowID)
	}
	require.NoError(t, rows.Err())
	return rowIDs
}

func workloadPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		plan = append(plan, detail)
	}
	require.NoError(t, rows.Err())
	return strings.Join(plan, " | ")
}

// workloadTiming holds the medians of the timed calls of one request.
type workloadTiming struct {
	page                     *store.SectionPage
	rendered                 string
	total, read, render, max time.Duration
}

// measureSectionPage discards one call, then times workloadTimedCalls calls
// from the request to the finished text in an in-memory buffer.
func measureSectionPage(t *testing.T, st *store.ContentStore, sourceID int64, after store.SectionPosition, limit int) workloadTiming {
	t.Helper()
	var result workloadTiming
	var out bytes.Buffer
	var totals, reads, renders []time.Duration
	for call := range workloadTimedCalls + 1 {
		out.Reset()
		started := time.Now()
		page, err := st.GetSectionPage(t.Context(), sourceID, after, limit)
		read := time.Since(started)
		require.NoError(t, err)
		out.WriteString(terminal.SectionPageText(page, after.IsZero()))
		total := time.Since(started)
		if call == 0 {
			continue
		}
		totals, reads, renders = append(totals, total), append(reads, read), append(renders, total-read)
		result.page, result.rendered = page, out.String()
	}
	median := func(d []time.Duration) time.Duration {
		slices.Sort(d)
		return d[len(d)/2]
	}
	result.max = slices.Max(totals)
	result.total, result.read, result.render = median(totals), median(reads), median(renders)
	return result
}

// workloadRequest is one page request, resolved before any call is timed.
type workloadRequest struct {
	name     string
	label    string
	sourceID int64
	// after is the section the page continues after, counted from 1; 0 reads
	// from the start.
	after    int
	position store.SectionPosition
	limit    int
}

func TestSectionPageWorkload(t *testing.T) {
	if os.Getenv("CAPY_SECTION_PAGE_WORKLOAD") != "1" {
		t.Skip("set CAPY_SECTION_PAGE_WORKLOAD=1 to run the encrypted section page workload")
	}
	t.Setenv("CAPY_DB_KEY", workloadKey)
	dir := t.TempDir()
	path := filepath.Join(dir, "knowledge.db")
	writer := store.NewContentStore(path, dir, 0, 0)
	t.Cleanup(func() { writer.Close() })

	built := time.Now()
	seed := uint64(0)
	bodies := func(sections int) []string {
		out := make([]string, sections)
		for i := range out {
			seed++
			out[i] = workloadText(seed, workloadSectionBytes, workloadWords)
		}
		return out
	}
	fillers := 0
	filler := func(count int) {
		for range count {
			fillers++
			indexWorkloadSource(t, writer, fmt.Sprintf("filler-%03d", fillers), bodies(workloadFillerSections))
		}
	}
	filler(1)
	early := indexWorkloadSource(t, writer, "manual-early", bodies(workloadManualSections))
	filler(workloadFillerSources - 2)
	late := indexWorkloadSource(t, writer, "manual-late", bodies(workloadManualSections))
	filler(1)
	t.Logf("fixture built in %s", time.Since(built).Round(time.Millisecond))

	size := func(name string) int64 {
		info, err := os.Stat(name)
		if err != nil {
			return 0
		}
		return info.Size()
	}

	// Positions and plans come from a second connection, closed before timing.
	db, err := sql.Open("sqlite3", store.EncryptedDSN(path, workloadKey))
	require.NoError(t, err)
	defer db.Close()
	var sqliteVersion string
	var sections, sectionBytes int64
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT sqlite_version()`).Scan(&sqliteVersion))
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*), sum(length(CAST(content AS BLOB))) FROM chunks`).Scan(&sections, &sectionBytes))
	t.Logf("%s %s/%s, %d CPUs, SQLite %s; %d sections, %d body bytes; OS cache not purged",
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), sqliteVersion, sections, sectionBytes)

	// The source row is read by primary key; this is a copy of that statement.
	t.Logf("plan, source row: %s", workloadPlan(t, db, `SELECT label, kind, chunk_count FROM sources WHERE id = ?`, late))

	shapes := []struct {
		name     string
		label    string
		sourceID int64
		after    func(limit int) int
	}{
		{"first page of the late source", "manual-late", late, func(int) int { return 0 }},
		{"interior page of the late source", "manual-late", late, func(limit int) int { return limit }},
		{"final partial page of the early source", "manual-early", early, func(limit int) int { return workloadManualSections - limit + 1 }},
		{"position at the early source's last section", "manual-early", early, func(int) int { return workloadManualSections }},
	}
	tables := []struct {
		table store.SectionTable
		name  string
	}{{store.SectionTablePorter, "chunks"}, {store.SectionTableTrigram, "chunks_trigram"}}
	// Page sizes: the default of both interfaces, and the most MCP serves.
	limits := []int{store.DefaultSectionPageLimit, 2}

	var requests []workloadRequest
	for _, shape := range shapes {
		for _, table := range tables {
			if shape.after(limits[0]) == 0 && table.table != store.SectionTablePorter {
				continue // a page without a position always reads chunks
			}
			rowIDs := workloadRowIDs(t, db, table.table, shape.sourceID)
			require.Len(t, rowIDs, workloadManualSections)
			member, identities, section, err := store.SectionPageSQL(table.table)
			require.NoError(t, err)
			for _, limit := range limits {
				request := workloadRequest{
					name:  fmt.Sprintf("%s, %s, limit %d", shape.name, table.name, limit),
					label: shape.label, sourceID: shape.sourceID, after: shape.after(limit), limit: limit,
				}
				if request.after > 0 {
					request.position = store.SectionPosition{Table: table.table, RowID: rowIDs[request.after-1]}
				}
				requests = append(requests, request)
				if limit != limits[0] {
					continue // the page size is a bound parameter: one plan per statement
				}
				if request.after > 0 {
					t.Logf("plan, %s, membership: %s", request.name,
						workloadPlan(t, db, member, request.position.RowID, request.sourceID))
				}
				t.Logf("plan, %s, identities: %s", request.name,
					workloadPlan(t, db, identities, request.sourceID, request.position.RowID, limit+1))
				if request.after < workloadManualSections {
					t.Logf("plan, %s, each body: %s", request.name, workloadPlan(t, db, section, rowIDs[request.after]))
				}
			}
		}
	}
	require.NoError(t, db.Close())

	ordinaryPages := func(state string, st *store.ContentStore) {
		t.Logf("%s: db %d B, wal %d B", state, size(path), size(path+"-wal"))
		for _, request := range requests {
			timing := measureSectionPage(t, st, request.sourceID, request.position, request.limit)
			want := min(request.limit, workloadManualSections-request.after)
			require.Len(t, timing.page.Sections, want, request.name)
			for i, got := range timing.page.Sections {
				require.Equal(t, workloadTitle(request.label, request.after+i+1), got.Title, request.name)
				require.Len(t, got.Body, workloadSectionBytes, request.name)
			}
			require.Equal(t, request.after+want < workloadManualSections, !timing.page.Continuation.IsZero(), request.name)
			verdict := "within"
			if timing.total > workloadTarget {
				verdict = "OVER"
			}
			t.Logf("%-70s median %9s (read %9s, render %9s), slowest %9s, %4d B rendered, %s the %s target",
				request.name, timing.total.Round(time.Microsecond), timing.read.Round(time.Microsecond),
				timing.render.Round(time.Microsecond), timing.max.Round(time.Microsecond),
				len(timing.rendered), verdict, workloadTarget)
		}
	}
	// A server that has just indexed keeps its write-ahead log; a terminal
	// command, or a restarted server, opens the checkpointed file.
	ordinaryPages("store that indexed the fixture", writer)
	require.NoError(t, writer.Close())
	reader := store.NewContentStore(path, dir, 0, 0)
	t.Cleanup(func() { reader.Close() })
	ordinaryPages("reopened store", reader)

	// An oversized legacy section, measured after the ordinary pages so its
	// rows are not part of their scans. The renderer redacts the complete body
	// before it keeps the first 500 bytes. Near-miss values are too short to be
	// redacted but start more candidate matches than prose does.
	nearMiss := strings.Fields(`token: password=hunter2 api_key=short secret: sk-live pk-test eyJhbGci ghp_abc
		AKIA1234 <private xoxb-1 glpat-x credential=none auth_token: pool.max_idle=48 status=200`)
	for _, shape := range []struct {
		name  string
		words []string
	}{{"prose", workloadWords}, {"near-miss values", nearMiss}} {
		seed++
		body := workloadText(seed, workloadOversizedBytes, shape.words)
		label := "oversized " + shape.name
		require.Equal(t, body, sanitize.StripSecrets(body), "%s: the fixture must hold nothing to redact", label)
		sourceID := indexWorkloadSource(t, reader, label, []string{body})
		timing := measureSectionPage(t, reader, sourceID, store.SectionPosition{}, store.DefaultSectionPageLimit)
		require.Len(t, timing.page.Sections, 1, label)
		require.Len(t, timing.page.Sections[0].Body, workloadOversizedBytes, label)
		require.Contains(t, timing.rendered, fmt.Sprintf("(%d bytes)", workloadOversizedBytes), label)
		require.Contains(t, timing.rendered, terminal.Gutter+body[:40], label)
		t.Logf("%-70s median %9s (read %9s, render %9s), slowest %9s, %4d B rendered",
			fmt.Sprintf("one %d-byte section at the end of the store, %s", workloadOversizedBytes, shape.name),
			timing.total.Round(time.Microsecond), timing.read.Round(time.Microsecond),
			timing.render.Round(time.Microsecond), timing.max.Round(time.Microsecond), len(timing.rendered))
	}
}
