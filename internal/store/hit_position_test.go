package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rankedManualSections = 90

// rankedManual builds a source for following ranked hits into its sections.
// Each body names its own section. Sections 79 to 81 share one heading, so a
// title cannot tell them apart. Section 80 carries a term for each way a layer
// can supply the hit; see rankedHits.
func rankedManual() string {
	var b strings.Builder
	for i := range rankedManualSections {
		title, extra := fmt.Sprintf("manual %d", i), ""
		switch i {
		case 79:
			title, extra = "Recurring", " The otter was harvesting reeds."
		case 80:
			title, extra = "Recurring", " A quillfeather pen for annotating margins. tamarind xxtamarindxx yytamarindyy."
		case 81:
			title = "Recurring"
		case rankedManualSections - 1:
			extra = " lastmarker"
		}
		fmt.Fprintf(&b, "# %s\n\nbody of section %d.%s\n\n", title, i, extra)
	}
	return b.String()
}

// rankedHits lists one query per way a hit can obtain its row. A stemmed form
// matches only the porter table and an inner substring only the trigram table.
// "tamarind" matches both, and its embedded repeats raise only the trigram
// frequency, so the trigram row ranks ahead after fusion. The two-term queries
// match section 79 in one table and section 80 in the other; the shared
// heading fuses them into one entry that shows a single section.
var rankedHits = []struct {
	query, layer string
	table        SectionTable
	section      int
}{
	{"annotated", "porter", SectionTablePorter, 80},
	{"illfeath", "trigram", SectionTableTrigram, 80},
	{"quillfeather", "rrf(porter+trigram)", SectionTablePorter, 80},
	{"tamarind", "rrf(porter+trigram)", SectionTableTrigram, 80},
	{"harvested illfeath", "rrf(porter+trigram)", SectionTablePorter, 79},
	{"harvested amarin", "rrf(porter+trigram)", SectionTableTrigram, 80},
}

// A ranked hit's position continues strictly after the section it displays,
// whichever table supplied the row, and keeps doing so after unrelated rows are
// deleted and the store is optimized, rebuilt and vacuumed.
func TestHitPosition(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	db, err := s.getDB()
	require.NoError(t, err)
	// Shift the trigram mirror so a section has different rowids in the two
	// tables, and index an earlier source to delete later.
	for range 7 {
		_, err := db.Exec(`INSERT INTO chunks_trigram (title, content, source_id, content_type) VALUES ('pad', 'pad', 0, 'prose')`)
		require.NoError(t, err)
	}
	_, err = s.Index(sectionDoc("unrelated", 4), "unrelated", "markdown", KindDurable)
	require.NoError(t, err)
	manual, err := s.Index(rankedManual(), "manual", "markdown", KindDurable)
	require.NoError(t, err)
	require.Equal(t, rankedManualSections, manual.RetainedChunks)

	rowIDs := func(t *testing.T) map[SectionTable][]int64 {
		t.Helper()
		ids := map[SectionTable][]int64{
			SectionTablePorter:  sectionRowIDsOf(t, s, "chunks", manual.SourceID),
			SectionTableTrigram: sectionRowIDsOf(t, s, "chunks_trigram", manual.SourceID),
		}
		require.Len(t, ids[SectionTablePorter], rankedManualSections)
		require.Len(t, ids[SectionTableTrigram], rankedManualSections)
		return ids
	}
	search := func(t *testing.T, query string) SearchResult {
		t.Helper()
		results, err := s.SearchWithFallbackContext(ctx, query, 3, SearchOptions{FailOnError: true})
		require.NoError(t, err)
		require.Len(t, results, 1, query)
		assert.Equal(t, manual.SourceID, results[0].SourceID, query)
		return results[0]
	}
	// follow checks every hit and returns the position each query produced.
	follow := func(t *testing.T) map[string]SectionPosition {
		t.Helper()
		ids := rowIDs(t)
		positions := map[string]SectionPosition{}
		for _, tc := range rankedHits {
			hit := search(t, tc.query)
			assert.Equal(t, tc.layer, hit.MatchLayer, tc.query)
			assert.True(t, strings.HasPrefix(hit.Content, fmt.Sprintf("body of section %d.", tc.section)), "%s displays %q", tc.query, hit.Content)
			position := HitPosition(hit)
			require.Equal(t, SectionPosition{tc.table, ids[tc.table][tc.section]}, position, tc.query)
			positions[tc.query] = position

			page, err := s.GetSectionPage(ctx, hit.SourceID, position, 1)
			require.NoError(t, err, tc.query)
			require.Len(t, page.Sections, 1, tc.query)
			assert.Equal(t, "Recurring", page.Sections[0].Title, tc.query)
			assert.True(t, strings.HasPrefix(page.Sections[0].Body, fmt.Sprintf("body of section %d.", tc.section+1)),
				"%s continues at %q", tc.query, page.Sections[0].Body)
		}

		last := search(t, "lastmarker")
		position := HitPosition(last)
		require.False(t, position.IsZero())
		positions["lastmarker"] = position
		page, err := s.GetSectionPage(ctx, last.SourceID, position, 3)
		require.NoError(t, err)
		assert.Empty(t, page.Sections, "a hit on the last section continues into an empty page")
		assert.True(t, page.Continuation.IsZero())
		return positions
	}

	ids := rowIDs(t)
	require.NotEqual(t, ids[SectionTablePorter][80], ids[SectionTableTrigram][80], "fixture must offset the mirrors")
	before := follow(t)

	_, err = s.EvictByLabel("unrelated", false)
	require.NoError(t, err)
	s.optimizeFTS(db)
	require.NoError(t, s.Optimize())
	assert.Equal(t, ids, rowIDs(t), "maintenance keeps each table's rowids")
	assert.Equal(t, before, follow(t), "the same hits give the same positions")
}

func TestHitPositionRequiresAKnowledgeRow(t *testing.T) {
	assert.Equal(t, SectionPosition{SectionTablePorter, 5}, HitPosition(SearchResult{Table: "chunks", RowID: 5}))
	assert.Equal(t, SectionPosition{SectionTableTrigram, 9}, HitPosition(SearchResult{Table: "chunks_trigram", RowID: 9}))
	for name, result := range map[string]SearchResult{
		"no location":      {SourceID: 1},
		"no rowid":         {Table: "chunks"},
		"negative rowid":   {Table: "chunks", RowID: -1},
		"vault table":      {Table: "vault_chunks", RowID: 5},
		"run search table": {Table: "run_search_trigram", RowID: 5},
	} {
		assert.True(t, HitPosition(result).IsZero(), name)
	}
}
