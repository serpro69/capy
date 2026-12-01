package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/serpro69/capy/internal/sanitize"
)

const DefaultMaxSourceBytes = 2 * 1024 * 1024

// SourceTooLargeError is returned when content exceeds the configured
// MaxSourceBytes limit. Callers can use errors.As to extract the details.
type SourceTooLargeError struct {
	Size  int
	Limit int
}

func (e *SourceTooLargeError) Error() string {
	return fmt.Sprintf("source too large: %d bytes exceeds %d byte limit (configure store.max_source_bytes to adjust)", e.Size, e.Limit)
}

// Index indexes content into the knowledge base. It auto-detects
// content type if contentType is empty. Duplicate content (same label
// and hash) is skipped; changed content replaces the old source.
// kind must be a valid SourceKind (KindDurable or KindEphemeral).
func (s *ContentStore) Index(content, label, contentType string, kind SourceKind) (*IndexResult, error) {
	return s.indexContent(content, label, contentType, kind, "", nil)
}

// IndexFetched atomically indexes remote content and records when its body was
// completely read and admitted. The caller captures validatedAt before conversion
// or queueing; this operation never substitutes the commit time. Unchanged
// content renews freshness without advancing indexed_at (retention age).
func (s *ContentStore) IndexFetched(content, label, contentType string, kind SourceKind, validatedAt time.Time) (*IndexResult, error) {
	validatedAtMS := validatedAt.UnixMilli()
	if validatedAt.IsZero() || validatedAtMS <= 0 {
		return nil, fmt.Errorf("invalid fetch validation timestamp")
	}
	return s.indexContent(content, label, contentType, kind, "", &validatedAtMS)
}

func (s *ContentStore) indexContent(content, label, contentType string, kind SourceKind, filePath string, validatedAtMS *int64) (*IndexResult, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("invalid source kind %q", kind)
	}

	if len(content) > s.maxSourceBytes {
		return nil, &SourceTooLargeError{Size: len(content), Limit: s.maxSourceBytes}
	}

	if contentType == "" {
		contentType = DetectContentType(content)
	}

	// Strip secrets before hashing so that re-indexing with new patterns
	// produces a different hash and triggers an update.
	content = sanitize.StripSecrets(content)

	// Chunk content before entering the transaction to minimize lock hold time.
	chunks := chunkContent(content, contentType)

	return s.indexPreparedChunksChecked(s.ctx(), content, label, contentType, kind, filePath, chunks, nil, validatedAtMS)
}

// IndexWithFilePath indexes content like Index but records filePath in the
// source row, marking it file-backed. Stale detection (refreshStaleSources)
// only inspects file-backed sources, so callers that index from disk must use
// this entry point to enable auto-refresh. filePath should be the resolved
// absolute path. content may be either the file's raw bytes (the handleIndex
// path) or already-sanitized content (the refreshStaleSources path) — both are
// accepted because StripSecrets is idempotent.
func (s *ContentStore) IndexWithFilePath(content, label, contentType string, kind SourceKind, filePath string) (*IndexResult, error) {
	return s.indexContent(content, label, contentType, kind, filePath, nil)
}

// IndexChunked indexes pre-chunked content into the knowledge base. The caller
// provides the full transcript (for hashing/vocabulary) and the pre-built chunks.
// This is used by session indexing where chunking happens in the session package.
func (s *ContentStore) IndexChunked(transcript, label, contentType string, kind SourceKind, chunks []Chunk) (*IndexResult, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("invalid source kind %q", kind)
	}

	if len(transcript) > s.maxSourceBytes {
		return nil, &SourceTooLargeError{Size: len(transcript), Limit: s.maxSourceBytes}
	}

	transcript = sanitize.StripSecrets(transcript)

	return s.indexPreparedChunks(transcript, label, contentType, kind, "", chunks)
}

// indexPreparedChunks is the shared transaction body for Index and IndexChunked.
// content is used for hashing and vocabulary extraction; chunks are the pre-built
// pieces to store. filePath, when non-empty, marks the source file-backed for
// stale detection; callers without a backing file pass "".
func (s *ContentStore) indexPreparedChunks(content, label, contentType string, kind SourceKind, filePath string, chunks []Chunk) (*IndexResult, error) {
	return s.indexPreparedChunksChecked(s.ctx(), content, label, contentType, kind, filePath, chunks, nil, nil)
}

// expected guards a refresh against deletion/replacement while its file was
// read. A nil result with no error means that incarnation no longer exists.
func (s *ContentStore) indexPreparedChunksChecked(ctx context.Context, content, label, contentType string, kind SourceKind, filePath string, chunks []Chunk, expected *fileSource, validatedAtMS *int64) (*IndexResult, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}

	hash := contentHash(content)

	codeChunks := 0
	for i := range chunks {
		if chunks[i].HasCode {
			codeChunks++
			chunks[i].ContentType = "code"
		} else {
			chunks[i].ContentType = "prose"
		}
	}

	// Acquire SQLite's RESERVED write lock for the whole transaction so the
	// dedup SELECT and the INSERT/UPDATE that follows cannot interleave with
	// another writer. database/sql's Begin() issues BEGIN DEFERRED, which
	// only takes the write lock on the first write statement — we force that
	// by executing a no-op DELETE right after opening the tx. Same idiom
	// used by migrate.go's beginImmediate.
	tx, err := db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "DELETE FROM sources WHERE 0"); err != nil {
		return nil, fmt.Errorf("acquiring write lock: %w", err)
	}

	// Check for existing source with same label (inside transaction).
	var existingID int64
	var existingHash sql.NullString
	var existingKind SourceKind
	var existingFilePath sql.NullString
	var existingSeq int64
	var existingChunks int
	err = tx.StmtContext(ctx, s.stmtFindSourceByLabel).QueryRowContext(ctx, label).Scan(&existingID, &existingHash, &existingKind, &existingFilePath, &existingSeq, &existingChunks)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("finding existing source: %w", err)
	}
	if expected != nil && (errors.Is(err, sql.ErrNoRows) || existingID != expected.id ||
		existingHash.String != expected.contentHash || existingKind != expected.kind ||
		!existingFilePath.Valid || existingFilePath.String != expected.filePath) {
		return nil, nil
	}
	var fileCheckSeq int64
	if err == nil {
		if filePath != "" && existingFilePath.Valid && existingFilePath.String == filePath {
			fileCheckSeq = existingSeq
		}
		if existingHash.Valid && existingHash.String == hash {
			// Same content — promote/demote kind if needed, update access time.
			if existingKind != kind {
				if _, err := tx.Stmt(s.stmtUpdateSourceKind).Exec(kind, existingID); err != nil {
					return nil, fmt.Errorf("updating source kind: %w", err)
				}
			} else {
				if _, err := tx.Stmt(s.stmtUpdateSourceAccess).Exec(label, hash); err != nil {
					return nil, fmt.Errorf("updating access time: %w", err)
				}
			}
			// Attach or change the backing file even for identical content.
			// A different backing path starts unchecked; the same path keeps
			// its place in the persistent refresh schedule.
			if filePath != "" && (!existingFilePath.Valid || existingFilePath.String != filePath) {
				if _, err := tx.Stmt(s.stmtUpdateSourceFilePath).Exec(filePath, existingID); err != nil {
					return nil, fmt.Errorf("updating source file_path: %w", err)
				}
			}
			result := &IndexResult{
				SourceID: existingID,
				Label:    label,
				Kind:     kind,
				// The stored count, not len(chunks): dedup keeps the old
				// sections even when today's chunker would split differently.
				RetainedChunks: existingChunks,
				AlreadyIndexed: true,
			}
			if validatedAtMS != nil {
				// Use retained metadata, not newly prepared chunks: dedup does
				// not rechunk old content even if the chunker has changed.
				if err := tx.QueryRowContext(ctx, `SELECT chunk_count, code_chunk_count, content_type FROM sources WHERE id = ?`, existingID).
					Scan(&result.TotalChunks, &result.CodeChunks, &result.ContentType); err != nil {
					return nil, fmt.Errorf("reading retained fetch metadata: %w", err)
				}
				if _, err := tx.ExecContext(ctx, `UPDATE sources SET fetch_validated_at_ms = ? WHERE id = ?`, *validatedAtMS, existingID); err != nil {
					return nil, fmt.Errorf("renewing fetch validation: %w", err)
				}
			}
			if err := tx.Commit(); err != nil {
				return nil, fmt.Errorf("committing transaction: %w", err)
			}
			return result, nil
		}
		// Different content — delete old source + chunks.
		if err := s.deleteSourceTx(tx, existingID); err != nil {
			return nil, fmt.Errorf("deleting old source: %w", err)
		}
	}

	// Insert source and chunks.
	filePathArg := sql.NullString{String: filePath, Valid: filePath != ""}
	// Generic replacements bind NULL, clearing any previous remote validation.
	res, err := tx.Stmt(s.stmtInsertSource).Exec(label, contentType, len(chunks), codeChunks, hash, kind, filePathArg, fileCheckSeq, validatedAtMS)
	if err != nil {
		return nil, fmt.Errorf("inserting source: %w", err)
	}
	sourceID, _ := res.LastInsertId()

	stmtChunk := tx.Stmt(s.stmtInsertChunk)
	stmtTrigram := tx.Stmt(s.stmtInsertTrigram)
	for _, c := range chunks {
		if _, err := stmtChunk.Exec(c.Title, c.Content, sourceID, c.ContentType); err != nil {
			return nil, fmt.Errorf("inserting chunk: %w", err)
		}
		if _, err := stmtTrigram.Exec(c.Title, c.Content, sourceID, c.ContentType); err != nil {
			return nil, fmt.Errorf("inserting trigram chunk: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing transaction: %w", err)
	}

	after := s.insertCount.Add(int64(len(chunks)))
	if after >= optimizeEvery {
		if s.insertCount.CompareAndSwap(after, 0) {
			s.optimizeFTS(db)
		}
	}

	// Extract vocabulary outside the main transaction.
	if err := s.extractAndStoreVocabulary(content); err != nil {
		slog.Warn("vocabulary extraction failed", "label", label, "error", err)
	}

	return &IndexResult{
		SourceID:       sourceID,
		Label:          label,
		TotalChunks:    len(chunks),
		CodeChunks:     codeChunks,
		RetainedChunks: len(chunks),
		ContentType:    contentType,
		Kind:           kind,
	}, nil
}

// IndexPlainText is a convenience entry point that forces plaintext chunking.
func (s *ContentStore) IndexPlainText(content, label string, kind SourceKind) (*IndexResult, error) {
	return s.Index(content, label, "plaintext", kind)
}

// IndexJSON is a convenience entry point that forces JSON chunking.
func (s *ContentStore) IndexJSON(content, label string, kind SourceKind) (*IndexResult, error) {
	return s.Index(content, label, "json", kind)
}

func chunkContent(content, contentType string) []Chunk {
	var chunks []Chunk
	switch contentType {
	case "markdown":
		chunks = chunkMarkdown(content, MaxChunkBytes)
	case "json":
		chunks = chunkJSON(content, MaxChunkBytes)
	default:
		chunks = chunkPlainText(content, 20)
	}
	if len(chunks) == 0 {
		// In particular, whitespace-only plaintext (including malformed JSON's
		// fallback) must not resurrect the entire oversized input here.
		chunks = appendPlainTextChunks(nil, content, "Content")
	}
	return chunks
}

func (s *ContentStore) deleteSourceTx(tx *sql.Tx, sourceID int64) error {
	if _, err := tx.Stmt(s.stmtDeleteChunksBySource).Exec(sourceID); err != nil {
		return err
	}
	if _, err := tx.Stmt(s.stmtDeleteTrigramBySource).Exec(sourceID); err != nil {
		return err
	}
	if _, err := tx.Stmt(s.stmtDeleteSource).Exec(sourceID); err != nil {
		return err
	}
	return nil
}

// chunkJSON parses JSON and chunks it. Falls back to plaintext on parse error.
func chunkJSON(content string, maxBytes int) []Chunk {
	var parsed any
	if err := jsonUnmarshal([]byte(content), &parsed); err != nil {
		return chunkPlainText(content, 20)
	}
	chunks := walkJSON(parsed, nil, maxBytes)
	if len(chunks) == 0 {
		return chunkPlainText(content, 20)
	}
	return chunks
}

func contentHash(content string) string {
	h := sha256.Sum256([]byte(content))
	return hex.EncodeToString(h[:])
}

// jsonUnmarshal wraps json.Unmarshal.
var jsonUnmarshal = json.Unmarshal
