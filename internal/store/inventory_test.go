package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetSectionInventory(t *testing.T) {
	s := newTestStore(t)
	var content strings.Builder
	for i := range 8000 {
		fmt.Fprintf(&content, "# %04d %s\n\n界\x00tail\n\n", i, strings.Repeat("界", 60))
	}
	indexed, err := s.Index(content.String(), "many sections", "markdown", KindEphemeral)
	require.NoError(t, err)
	for range 2 {
		total, sections, err := s.GetSectionInventory(context.Background(), indexed.SourceID)
		require.NoError(t, err)
		assert.Equal(t, 8000, total)
		require.Len(t, sections, 40)
		for i, section := range sections {
			assert.True(t, strings.HasPrefix(section.Title, fmt.Sprintf("%04d ", i)))
			assert.LessOrEqual(t, len(section.Title), 160)
			assert.True(t, utf8.ValidString(section.Title))
			assert.True(t, strings.HasSuffix(section.Title, "…"))
			assert.Equal(t, len("界\x00tail"), section.Bytes, "byte lengths include Unicode and NUL tails")
		}
		indexed, err = s.Index(content.String(), "many sections", "markdown", KindEphemeral)
		require.NoError(t, err)
		require.True(t, indexed.AlreadyIndexed)
		require.Zero(t, indexed.TotalChunks, "inventory must consult the stored total")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = s.GetSectionInventory(ctx, indexed.SourceID)
	assert.ErrorIs(t, err, context.Canceled)
	_, _, err = s.GetSectionInventory(context.Background(), -1)
	assert.Error(t, err)
}

func TestGetSectionInventoryTitleBoundaries(t *testing.T) {
	s := newTestStore(t)
	for _, tc := range []struct{ name, title string }{
		{"exact ASCII", strings.Repeat("a", 160)},
		{"exact multibyte", strings.Repeat("界", 53) + "a"},
		{"over multibyte", strings.Repeat("界", 54)},
		{"short", "Short heading"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			indexed, err := s.Index("# "+tc.title+"\n\nbody", tc.name, "markdown", KindEphemeral)
			require.NoError(t, err)
			total, sections, err := s.GetSectionInventory(context.Background(), indexed.SourceID)
			require.NoError(t, err)
			assert.Equal(t, 1, total)
			require.Len(t, sections, 1)
			assert.LessOrEqual(t, len(sections[0].Title), 160)
			assert.True(t, utf8.ValidString(sections[0].Title))
			if len(tc.title) <= 160 {
				assert.Equal(t, tc.title, sections[0].Title)
			}
		})
	}
}

func TestParseSectionArguments(t *testing.T) {
	for input, want := range map[string]int64{"1": 1, "42": 42, "9223372036854775807": 1<<63 - 1} {
		got, err := ParseSourceID(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, got)
	}
	for _, input := range []string{"", "0", "042", "+1", "-1", " 1", "1 ", "1.0", "1e3", "0x1f", "１", "9223372036854775808", "99999999999999999999", "source-ID-marker"} {
		_, err := ParseSourceID(input)
		require.Error(t, err, "%q", input)
		assert.NotContains(t, err.Error(), "marker", "error echoes input")
	}
	for input, want := range map[string]SectionPosition{
		"p.1": {SectionTablePorter, 1}, "t.905": {SectionTableTrigram, 905}, "t.9223372036854775807": {SectionTableTrigram, 1<<63 - 1},
	} {
		got, err := ParseSectionPosition(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, got)
		assert.Equal(t, input, got.String(), "position round trip")
	}
	for _, input := range []string{"", "p", "p.", ".5", "5", "x.5", "P.5", "T.5", "pt.5", "p.0", "p.05", "p.-1", "p.+1", "p.5 ", " p.5", "p. 5", "p.5.6", "p.9223372036854775808", "position-marker.7"} {
		_, err := ParseSectionPosition(input)
		require.Error(t, err, "%q", input)
		assert.NotContains(t, err.Error(), "marker", "error echoes input")
	}
	assert.True(t, SectionPosition{}.IsZero())
	assert.Empty(t, SectionPosition{}.String())
}

// sectionDoc builds a markdown source whose section i has the title
// "<name> <i>" and a body naming the same section.
func sectionDoc(name string, sections int) string {
	var b strings.Builder
	for i := range sections {
		fmt.Fprintf(&b, "# %s %d\n\nbody of %s %d\n\n", name, i, name, i)
	}
	return b.String()
}

func sectionRowIDsOf(t *testing.T, s *ContentStore, table string, sourceID int64) []int64 {
	t.Helper()
	db, err := s.getDB()
	require.NoError(t, err)
	rows, err := db.Query("SELECT rowid FROM "+table+" WHERE source_id = ? ORDER BY rowid", sourceID)
	require.NoError(t, err)
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	return ids
}

func pageTitles(page *SectionPage) []string {
	titles := make([]string, len(page.Sections))
	for i, section := range page.Sections {
		titles[i] = section.Title
	}
	return titles
}

func TestGetSectionPage(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	db, err := s.getDB()
	require.NoError(t, err)
	// Shift the trigram mirror so the same section has different rowids in the
	// two tables, as historical deletions can leave them.
	for range 3 {
		_, err := db.Exec(`INSERT INTO chunks_trigram (title, content, source_id, content_type) VALUES ('pad', 'pad', 0, 'prose')`)
		require.NoError(t, err)
	}
	manual, err := s.Index(sectionDoc("manual", 5), "manual", "markdown", KindDurable)
	require.NoError(t, err)
	other, err := s.Index(sectionDoc("other", 2), "manual-v2", "markdown", KindEphemeral)
	require.NoError(t, err)
	porter := sectionRowIDsOf(t, s, "chunks", manual.SourceID)
	trigram := sectionRowIDsOf(t, s, "chunks_trigram", manual.SourceID)
	otherPorter := sectionRowIDsOf(t, s, "chunks", other.SourceID)
	require.Len(t, porter, 5)
	require.Len(t, trigram, 5)
	require.NotEqual(t, porter, trigram, "fixture must offset the mirrors")

	t.Run("pages follow insertion order to a final partial page", func(t *testing.T) {
		page, err := s.GetSectionPage(ctx, manual.SourceID, SectionPosition{}, 3)
		require.NoError(t, err)
		assert.Equal(t, manual.SourceID, page.SourceID)
		assert.Equal(t, "manual", page.Label)
		assert.Equal(t, KindDurable, page.Kind)
		assert.Equal(t, 5, page.Total)
		assert.Equal(t, []string{"manual 0", "manual 1", "manual 2"}, pageTitles(page))
		assert.Equal(t, "body of manual 1", page.Sections[1].Body)
		require.Equal(t, SectionPosition{SectionTablePorter, porter[2]}, page.Continuation)

		page, err = s.GetSectionPage(ctx, manual.SourceID, page.Continuation, 3)
		require.NoError(t, err)
		assert.Equal(t, []string{"manual 3", "manual 4"}, pageTitles(page))
		assert.True(t, page.Continuation.IsZero(), "a final page has no continuation")
	})

	t.Run("a full page that ends the source has no continuation", func(t *testing.T) {
		page, err := s.GetSectionPage(ctx, manual.SourceID, SectionPosition{}, 5)
		require.NoError(t, err)
		assert.Len(t, page.Sections, 5)
		assert.True(t, page.Continuation.IsZero())
	})

	t.Run("a position at the last section yields a valid empty page", func(t *testing.T) {
		for _, last := range []SectionPosition{{SectionTablePorter, porter[4]}, {SectionTableTrigram, trigram[4]}} {
			page, err := s.GetSectionPage(ctx, manual.SourceID, last, 3)
			require.NoError(t, err)
			assert.Empty(t, page.Sections)
			assert.Equal(t, 5, page.Total)
			assert.True(t, page.Continuation.IsZero())
		}
	})

	t.Run("a trigram position continues in the trigram table", func(t *testing.T) {
		page, err := s.GetSectionPage(ctx, manual.SourceID, SectionPosition{SectionTableTrigram, trigram[1]}, 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"manual 2", "manual 3"}, pageTitles(page))
		assert.Equal(t, SectionPosition{SectionTableTrigram, trigram[3]}, page.Continuation)
		// The same number read as a primary rowid names another section.
		page, err = s.GetSectionPage(ctx, manual.SourceID, SectionPosition{SectionTablePorter, trigram[1]}, 2)
		require.NoError(t, err)
		assert.NotEqual(t, []string{"manual 2", "manual 3"}, pageTitles(page))
	})

	t.Run("a position must belong to the source in its own table", func(t *testing.T) {
		for name, position := range map[string]SectionPosition{
			"another source's section": {SectionTablePorter, otherPorter[0]},
			"trigram rowid in primary": {SectionTablePorter, trigram[4]},
			"padding row":              {SectionTableTrigram, 1},
			"absent row":               {SectionTableTrigram, 1 << 40},
		} {
			_, err := s.GetSectionPage(ctx, manual.SourceID, position, 3)
			assert.ErrorIs(t, err, ErrPositionNotInSource, name)
		}
	})

	t.Run("an absent source takes precedence over the position", func(t *testing.T) {
		for _, position := range []SectionPosition{{}, {SectionTablePorter, porter[0]}, {SectionTablePorter, 1 << 40}} {
			_, err := s.GetSectionPage(ctx, 1<<40, position, 3)
			assert.ErrorIs(t, err, ErrSourceUnavailable)
		}
	})

	t.Run("limits and unknown tables are rejected", func(t *testing.T) {
		for _, limit := range []int{-1, 0, MaxSectionPageLimit + 1} {
			_, err := s.GetSectionPage(ctx, manual.SourceID, SectionPosition{}, limit)
			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrSourceUnavailable)
		}
		page, err := s.GetSectionPage(ctx, manual.SourceID, SectionPosition{}, MaxSectionPageLimit)
		require.NoError(t, err)
		assert.Len(t, page.Sections, 5)
		_, err = s.GetSectionPage(ctx, manual.SourceID, SectionPosition{Table: 9, RowID: 1}, 3)
		require.Error(t, err)
	})

	t.Run("cancellation is not reported as a missing source", func(t *testing.T) {
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		_, err := s.GetSectionPage(canceled, manual.SourceID, SectionPosition{}, 3)
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotErrorIs(t, err, ErrSourceUnavailable)
	})

	t.Run("an empty legacy session source is a valid empty page", func(t *testing.T) {
		empty, err := s.IndexChunked("retained transcript", "legacy", "plaintext", KindSession, nil)
		require.NoError(t, err)
		page, err := s.GetSectionPage(ctx, empty.SourceID, SectionPosition{}, 3)
		require.NoError(t, err)
		assert.Equal(t, KindSession, page.Kind)
		assert.Zero(t, page.Total)
		assert.Empty(t, page.Sections)
		assert.True(t, page.Continuation.IsZero())
	})

	t.Run("body lengths are stored bytes", func(t *testing.T) {
		const body = "界\x00tail"
		indexed, err := s.Index("# NUL\n\n"+body, "nul", "markdown", KindEphemeral)
		require.NoError(t, err)
		page, err := s.GetSectionPage(ctx, indexed.SourceID, SectionPosition{}, 1)
		require.NoError(t, err)
		require.Len(t, page.Sections, 1)
		var stored int
		require.NoError(t, db.QueryRow(`SELECT length(CAST(content AS BLOB)) FROM chunks WHERE source_id = ?`, indexed.SourceID).Scan(&stored))
		assert.Equal(t, len(body), stored)
		assert.Equal(t, stored, len(page.Sections[0].Body))
	})

	t.Run("a page reads no access state", func(t *testing.T) {
		_, err := db.Exec(`UPDATE sources SET last_accessed_at = '2001-02-03 04:05:06', access_count = 7 WHERE id = ?`, manual.SourceID)
		require.NoError(t, err)
		_, err = s.GetSectionPage(ctx, manual.SourceID, SectionPosition{SectionTableTrigram, trigram[0]}, 3)
		require.NoError(t, err)
		var accessed string
		var count int
		require.NoError(t, db.QueryRow(`SELECT last_accessed_at, access_count FROM sources WHERE id = ?`, manual.SourceID).Scan(&accessed, &count))
		assert.Equal(t, "2001-02-03 04:05:06", accessed)
		assert.Equal(t, 7, count)
	})

	t.Run("replacement and eviction retire the old ID", func(t *testing.T) {
		replaced, err := s.Index(sectionDoc("revised", 2), "manual", "markdown", KindDurable)
		require.NoError(t, err)
		require.NotEqual(t, manual.SourceID, replaced.SourceID)
		_, err = s.GetSectionPage(ctx, manual.SourceID, SectionPosition{SectionTablePorter, porter[0]}, 3)
		assert.ErrorIs(t, err, ErrSourceUnavailable)
		page, err := s.GetSectionPage(ctx, replaced.SourceID, SectionPosition{}, 3)
		require.NoError(t, err)
		assert.Equal(t, []string{"revised 0", "revised 1"}, pageTitles(page))
		// A surviving source's position still fails for the new incarnation.
		_, err = s.GetSectionPage(ctx, replaced.SourceID, SectionPosition{SectionTablePorter, otherPorter[0]}, 3)
		assert.ErrorIs(t, err, ErrPositionNotInSource)

		_, err = s.EvictByLabel("manual-v2", false)
		require.NoError(t, err)
		_, err = s.GetSectionPage(ctx, other.SourceID, SectionPosition{}, 3)
		assert.ErrorIs(t, err, ErrSourceUnavailable)
	})
}

// Only displayed rows are read: an unreadable lookahead row does not fail the
// page, and an unreadable displayed row fails it without posing as an absent
// source or a foreign position.
func TestGetSectionPageReadsOnlyDisplayedRows(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	indexed, err := s.Index(sectionDoc("guide", 4), "guide", "markdown", KindDurable)
	require.NoError(t, err)
	rowIDs := sectionRowIDsOf(t, s, "chunks", indexed.SourceID)
	db, err := s.getDB()
	require.NoError(t, err)
	// The row mapper scans into strings, so a NULL title fails only when the
	// row itself is read.
	_, err = db.Exec(`UPDATE chunks SET title = NULL WHERE rowid = ?`, rowIDs[3])
	require.NoError(t, err)

	page, err := s.GetSectionPage(ctx, indexed.SourceID, SectionPosition{}, 3)
	require.NoError(t, err)
	assert.Equal(t, []string{"guide 0", "guide 1", "guide 2"}, pageTitles(page))
	assert.Equal(t, SectionPosition{SectionTablePorter, rowIDs[2]}, page.Continuation)

	_, err = s.GetSectionPage(ctx, indexed.SourceID, page.Continuation, 3)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrSourceUnavailable)
	assert.NotErrorIs(t, err, ErrPositionNotInSource)
}

// A page read while the source is replaced describes one incarnation. The
// replacement commits on another connection after the page has read its source
// row and before it reads any section; the page must still be the complete
// page of the source it found.
func TestGetSectionPageSnapshotDuringReplacement(t *testing.T) {
	for _, start := range []string{"first page", "trigram continuation"} {
		t.Run(start, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			before, err := s.Index(sectionDoc("before", 5), "manual", "markdown", KindDurable)
			require.NoError(t, err)
			var after SectionPosition
			want := []string{"before 0", "before 1", "before 2"}
			if start == "trigram continuation" {
				after = SectionPosition{SectionTableTrigram, sectionRowIDsOf(t, s, "chunks_trigram", before.SourceID)[1]}
				want = []string{"before 2", "before 3", "before 4"}
			}

			var replacement *IndexResult
			s.afterSectionSourceRead = func() {
				s.afterSectionSourceRead = nil
				var err error
				replacement, err = s.Index(sectionDoc("after", 2), "manual", "markdown", KindDurable)
				require.NoError(t, err)
			}
			page, err := s.GetSectionPage(ctx, before.SourceID, after, 3)
			require.NoError(t, err)
			require.NotNil(t, replacement, "the replacement did not run inside the page read")
			assert.Equal(t, 5, page.Total)
			assert.Equal(t, want, pageTitles(page))
			assert.Equal(t, start == "first page", !page.Continuation.IsZero())

			// The next read starts a new snapshot and sees the replacement.
			_, err = s.GetSectionPage(ctx, before.SourceID, after, 3)
			assert.ErrorIs(t, err, ErrSourceUnavailable)
			page, err = s.GetSectionPage(ctx, replacement.SourceID, SectionPosition{}, 3)
			require.NoError(t, err)
			assert.Equal(t, []string{"after 0", "after 1"}, pageTitles(page))
		})
	}
}

func TestIndexRetainedChunks(t *testing.T) {
	s := newTestStore(t)
	content := sectionDoc("history", 3)
	indexed, err := s.Index(content, "history", "markdown", KindDurable)
	require.NoError(t, err)
	assert.Equal(t, 3, indexed.RetainedChunks)
	assert.Equal(t, 3, indexed.TotalChunks)

	// Give the stored source the shape an older chunker left behind: the same
	// content hash with a different section count than today's chunker makes.
	db, err := s.getDB()
	require.NoError(t, err)
	porter := sectionRowIDsOf(t, s, "chunks", indexed.SourceID)
	trigram := sectionRowIDsOf(t, s, "chunks_trigram", indexed.SourceID)
	_, err = db.Exec(`DELETE FROM chunks WHERE rowid = ?`, porter[2])
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM chunks_trigram WHERE rowid = ?`, trigram[2])
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE sources SET chunk_count = 2 WHERE id = ?`, indexed.SourceID)
	require.NoError(t, err)

	unchanged, err := s.Index(content, "history", "markdown", KindDurable)
	require.NoError(t, err)
	require.True(t, unchanged.AlreadyIndexed)
	assert.Equal(t, indexed.SourceID, unchanged.SourceID)
	assert.Equal(t, 2, unchanged.RetainedChunks, "an unchanged result reports the stored sections")
	assert.Zero(t, unchanged.TotalChunks, "ordinary dedup keeps its zero counters")
	assert.Zero(t, unchanged.CodeChunks)

	revalidated, err := s.IndexFetched(content, "history", "markdown", KindDurable, time.Now())
	require.NoError(t, err)
	require.True(t, revalidated.AlreadyIndexed)
	assert.Equal(t, 2, revalidated.RetainedChunks)
	assert.Equal(t, 2, revalidated.TotalChunks, "fetch revalidation keeps reporting retained metadata")

	changed, err := s.Index(sectionDoc("history", 4), "history", "markdown", KindDurable)
	require.NoError(t, err)
	assert.False(t, changed.AlreadyIndexed)
	assert.NotEqual(t, indexed.SourceID, changed.SourceID)
	assert.Equal(t, 4, changed.RetainedChunks)
}
