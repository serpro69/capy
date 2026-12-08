package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SectionMeta contains display metadata only, never the chunk's content.
type SectionMeta struct {
	Title string
	Bytes int
}

const (
	MaxInventorySections   = 40
	MaxInventoryTitleBytes = 160
)

// GetSectionInventory returns the stored total and at most 40 section summaries.
// Bound titles in SQL as well as Go so neither huge headings nor chunk bodies
// are loaded into the caller merely to render an inventory. No content is changed.
func (s *ContentStore) GetSectionInventory(ctx context.Context, sourceID int64) (int, []SectionMeta, error) {
	db, err := s.getDB()
	if err != nil {
		return 0, nil, err
	}
	var total int
	if err := s.stmtSourceChunkCount.QueryRowContext(ctx, sourceID).Scan(&total); err != nil {
		return 0, nil, fmt.Errorf("source section count: %w", err)
	}
	rows, err := db.QueryContext(ctx, `
		SELECT substr(CAST(title AS BLOB), 1, ?), length(CAST(content AS BLOB))
		FROM chunks WHERE source_id = ? ORDER BY rowid LIMIT ?`,
		MaxInventoryTitleBytes+1, sourceID, MaxInventorySections)
	if err != nil {
		return total, nil, fmt.Errorf("section inventory: %w", err)
	}
	defer rows.Close()
	var sections []SectionMeta
	for rows.Next() {
		var section SectionMeta
		if err := rows.Scan(&section.Title, &section.Bytes); err != nil {
			return total, nil, fmt.Errorf("scan section metadata: %w", err)
		}
		if len(section.Title) > MaxInventoryTitleBytes {
			end := MaxInventoryTitleBytes - len("…")
			for end > 0 && !utf8.RuneStart(section.Title[end]) {
				end--
			}
			section.Title = section.Title[:end] + "…"
		}
		section.Title = strings.ToValidUTF8(section.Title, "?")
		sections = append(sections, section)
	}
	if err := rows.Err(); err != nil {
		return total, nil, fmt.Errorf("iterate section metadata: %w", err)
	}
	return total, sections, nil
}

// Section browsing limits shared by the terminal and MCP interfaces.
const (
	DefaultSectionPageLimit = 3
	MaxSectionPageLimit     = 8
	// Display budgets for the finished, escaped text of one metadata field
	// and for one body preview, in UTF-8 bytes including any ellipsis.
	SourceLabelDisplayBytes  = 512
	SectionTitleDisplayBytes = 160
	SectionPreviewBytes      = 500
)

var (
	// ErrSourceUnavailable reports a well-formed source ID with no stored
	// source. A replaced or evicted source has the same outcome.
	ErrSourceUnavailable = errors.New("source is not available")
	// ErrPositionNotInSource reports a position whose row is not a section of
	// the requested source in the position's own table.
	ErrPositionNotInSource = errors.New("position does not belong to this source")

	errSourceIDSyntax = errors.New("must be a positive decimal integer without sign, spaces or leading zeros, at most 9223372036854775807")
	errPositionSyntax = errors.New("must be a position of the form p.<rowid> or t.<rowid>, copied unchanged from a search hit or page")
)

// SectionTable names the knowledge FTS table that owns a section position.
// Both tables hold a source's sections in the same order, but each allocates
// its own rowids, so a rowid only identifies a section inside its own table.
type SectionTable uint8

const (
	_                   SectionTable = iota // zero: no position
	SectionTablePorter                      // chunks, tag "p"
	SectionTableTrigram                     // chunks_trigram, tag "t"
)

// SectionPosition identifies one stored section. The zero value means "before
// the first section".
type SectionPosition struct {
	Table SectionTable
	RowID int64
}

func (p SectionPosition) IsZero() bool { return p == SectionPosition{} }

// String renders the wire form accepted by ParseSectionPosition. The zero
// value and unknown tables render as the empty string.
func (p SectionPosition) String() string {
	switch p.Table {
	case SectionTablePorter:
		return "p." + strconv.FormatInt(p.RowID, 10)
	case SectionTableTrigram:
		return "t." + strconv.FormatInt(p.RowID, 10)
	}
	return ""
}

// HitPosition returns the position of the stored section whose body a ranked
// knowledge hit carries; a page read from it starts strictly after that
// section. Fusion keeps one physical row per hit, so the position names that
// row's own table even when both layers matched, or when they matched
// different sections sharing a heading. It is zero for a result that was not
// read from a knowledge layer table.
func HitPosition(r SearchResult) SectionPosition {
	if r.RowID <= 0 {
		return SectionPosition{}
	}
	switch r.Table {
	case "chunks":
		return SectionPosition{Table: SectionTablePorter, RowID: r.RowID}
	case "chunks_trigram":
		return SectionPosition{Table: SectionTableTrigram, RowID: r.RowID}
	}
	return SectionPosition{}
}

// ParseSourceID accepts only the canonical decimal form of a positive int64.
// Its error names the rule and never echoes the input.
func ParseSourceID(s string) (int64, error) {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return 0, errSourceIDSyntax
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, errSourceIDSyntax
		}
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, errSourceIDSyntax
	}
	return id, nil
}

// ParseSectionPosition accepts "p.<rowid>" or "t.<rowid>" with the row ID in
// the same canonical form as a source ID. Its error never echoes the input.
func ParseSectionPosition(s string) (SectionPosition, error) {
	tag, digits, found := strings.Cut(s, ".")
	var table SectionTable
	switch tag {
	case "p":
		table = SectionTablePorter
	case "t":
		table = SectionTableTrigram
	}
	if !found || table == 0 {
		return SectionPosition{}, errPositionSyntax
	}
	rowID, err := ParseSourceID(digits)
	if err != nil {
		return SectionPosition{}, errPositionSyntax
	}
	return SectionPosition{Table: table, RowID: rowID}, nil
}

// SectionPage is one page of a source's sections in insertion order, read
// from a single snapshot.
type SectionPage struct {
	SourceID int64
	Label    string
	Kind     SourceKind
	// Total is the section count stored with the source.
	Total    int
	Sections []PageSection
	// Continuation is the position of the last returned section when the
	// snapshot held at least one more section after it; otherwise zero.
	Continuation SectionPosition
}

// PageSection holds a section's complete stored title and body, so a caller
// can redact whole fields before clipping them for display. len(Body) is the
// stored body length in bytes.
type PageSection struct {
	Title string
	Body  string
}

// sectionQueries are the fixed statements for one FTS table. Table names are
// never interpolated from input.
type sectionQueries struct{ member, identities, section string }

func sectionQueriesFor(table SectionTable) (sectionQueries, error) {
	switch table {
	case SectionTablePorter:
		return sectionQueries{
			member:     `SELECT 1 FROM chunks WHERE rowid = ? AND source_id = ?`,
			identities: `SELECT rowid FROM chunks WHERE source_id = ? AND rowid > ? ORDER BY rowid LIMIT ?`,
			section:    `SELECT title, content FROM chunks WHERE rowid = ?`,
		}, nil
	case SectionTableTrigram:
		return sectionQueries{
			member:     `SELECT 1 FROM chunks_trigram WHERE rowid = ? AND source_id = ?`,
			identities: `SELECT rowid FROM chunks_trigram WHERE source_id = ? AND rowid > ? ORDER BY rowid LIMIT ?`,
			section:    `SELECT title, content FROM chunks_trigram WHERE rowid = ?`,
		}, nil
	}
	return sectionQueries{}, fmt.Errorf("unknown section table %d", table)
}

// GetSectionPage returns up to limit sections of one source, strictly after
// the given position, or from the first section for the zero position. A
// position continues in its own table; the first page reads chunks.
//
// The source row, position membership, page identities and bodies are read in
// one transaction, so a page describes a single incarnation of the source even
// while it is being replaced. An absent source yields ErrSourceUnavailable,
// which takes precedence over ErrPositionNotInSource. Query, scan and
// cancellation errors are returned as such, never as either sentinel.
//
// The read uses stored content only: it refreshes no backing file and updates
// no access time or count.
func (s *ContentStore) GetSectionPage(ctx context.Context, sourceID int64, after SectionPosition, limit int) (*SectionPage, error) {
	if limit < 1 || limit > MaxSectionPageLimit {
		return nil, fmt.Errorf("section page limit must be between 1 and %d", MaxSectionPageLimit)
	}
	table := SectionTablePorter
	if !after.IsZero() {
		table = after.Table
	}
	queries, err := sectionQueriesFor(table)
	if err != nil {
		return nil, err
	}
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning section read: %w", err)
	}
	defer tx.Rollback()

	page := &SectionPage{SourceID: sourceID}
	err = tx.QueryRowContext(ctx, `SELECT label, kind, chunk_count FROM sources WHERE id = ?`, sourceID).
		Scan(&page.Label, &page.Kind, &page.Total)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSourceUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("reading source: %w", err)
	}
	if s.afterSectionSourceRead != nil {
		s.afterSectionSourceRead()
	}

	// source_id is an UNINDEXED FTS column holding integers; an integer
	// compares unequal to its decimal text, so both IDs are bound as int64.
	if !after.IsZero() {
		var member int
		err := tx.QueryRowContext(ctx, queries.member, after.RowID, sourceID).Scan(&member)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrPositionNotInSource
		}
		if err != nil {
			return nil, fmt.Errorf("checking section position: %w", err)
		}
	}

	// FTS5 assigns positive rowids and capy never supplies its own, so the
	// zero position's rowid 0 precedes every section.
	rowIDs, err := sectionRowIDs(ctx, tx, queries.identities, sourceID, after.RowID, limit+1)
	if err != nil {
		return nil, err
	}
	more := len(rowIDs) > limit
	if more {
		rowIDs = rowIDs[:limit]
	}
	// Bodies are read only for displayed rows: the lookahead row may be an
	// oversized legacy section.
	page.Sections = make([]PageSection, len(rowIDs))
	for i, rowID := range rowIDs {
		section := &page.Sections[i]
		if err := tx.QueryRowContext(ctx, queries.section, rowID).Scan(&section.Title, &section.Body); err != nil {
			return nil, fmt.Errorf("reading section: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("finishing section read: %w", err)
	}
	if more {
		page.Continuation = SectionPosition{Table: table, RowID: rowIDs[len(rowIDs)-1]}
	}
	return page, nil
}

// sectionRowIDs closes its cursor before returning, so the caller can run
// further statements on the same transaction.
func sectionRowIDs(ctx context.Context, tx *sql.Tx, query string, sourceID, afterRowID int64, limit int) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, query, sourceID, afterRowID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing sections: %w", err)
	}
	defer rows.Close()
	var rowIDs []int64
	for rows.Next() {
		var rowID int64
		if err := rows.Scan(&rowID); err != nil {
			return nil, fmt.Errorf("scanning section identity: %w", err)
		}
		rowIDs = append(rowIDs, rowID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing sections: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("listing sections: %w", err)
	}
	return rowIDs, nil
}
