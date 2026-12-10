package store

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/serpro69/capy/internal/sqliteutil"
)

const fuzzyCacheMaxSize = 256

const optimizeEvery int64 = 50

func (s *ContentStore) ctx() context.Context {
	return context.Background()
}

// ContentStore manages the FTS5 knowledge base.
type ContentStore struct {
	dbPath         string
	projectDir     string
	titleWeight    float64
	maxSourceBytes int

	// Captured at construction and shared by every pool/recovery/maintenance
	// connection, including when this store is reopened after Close.
	encryptionKey    string
	encryptionSource string

	mu sync.Mutex
	db *sql.DB

	// Prepared statements — indexing.
	stmtInsertSource          *sql.Stmt
	stmtInsertChunk           *sql.Stmt
	stmtInsertTrigram         *sql.Stmt
	stmtInsertVocab           *sql.Stmt
	stmtDeleteChunksBySource  *sql.Stmt
	stmtDeleteTrigramBySource *sql.Stmt
	stmtDeleteSource          *sql.Stmt
	stmtFindSourceByLabel     *sql.Stmt
	stmtUpdateSourceAccess    *sql.Stmt
	stmtUpdateSourceKind      *sql.Stmt
	stmtUpdateSourceFilePath  *sql.Stmt
	stmtListFileBackedSources *sql.Stmt

	insertCount atomic.Int64

	// Stale detection: denyChecker re-validates a file's Read deny policy
	// before re-reading it on auto-refresh (TOCTOU defense). Set exactly once
	// by the server inside getStore's sync.Once, before any search is
	// dispatched — that happens-before makes the plain field safe to read from
	// concurrent SearchWithFallback goroutines; it is never mutated afterward.
	// nil in standalone store usage (no deny filtering).
	// lastRefreshTime holds the Unix-nanosecond timestamp of the last stale
	// sweep — an atomic so concurrent SearchWithFallback callers don't race on
	// the 5-second cooldown gate.
	denyChecker     func(string) bool
	lastRefreshTime atomic.Int64
	refreshActive   atomic.Bool
	// Optional clock seam, fixed before concurrent use. Nil uses time.Now.
	refreshNow func() time.Time
	// Optional read seam, fixed before first use. Nil uses fileio.ReadAll.
	readFileContent func(io.Reader, int) ([]byte, error)

	// Optional test seam, nil outside tests and never changed while the store
	// is shared between goroutines. GetSectionPage calls it inside its read
	// transaction, after the source row is read.
	afterSectionSourceRead func()

	// Fuzzy correction cache: nil value = "no correction"; key-missing = "not cached".
	fuzzyCacheMu sync.RWMutex
	fuzzyCache   map[string]*string

	// Prepared statements — search.
	stmtFuzzyVocab *sql.Stmt

	// Prepared statements — queries.
	stmtGetSourceMeta    *sql.Stmt
	stmtListSources      *sql.Stmt
	stmtChunksBySource   *sql.Stmt
	stmtSourceChunkCount *sql.Stmt
	stmtChunkContent     *sql.Stmt
	stmtTrackAccess      *sql.Stmt
}

// Option configures a ContentStore before its first use.
type Option func(*ContentStore)

// WithEncryptionKey selects a key instead of the constructor's environment
// snapshot. An explicit empty key fails on use; it never falls back. source
// must be a safe diagnostic hint (a variable name or credential file path),
// never the passphrase or a DSN.
func WithEncryptionKey(key, source string) Option {
	return func(s *ContentStore) {
		s.encryptionKey = key
		s.encryptionSource = encryptionSourceHint(source)
	}
}

// NewContentStore creates a new ContentStore, capturing CAPY_DB_KEY unless
// WithEncryptionKey overrides it. The database is not opened
// until the first operation (lazy initialization via getDB).
// titleWeight controls the BM25 title column weight; values <= 0 default to 2.0.
// maxSourceBytes caps the total content size accepted by Index/IndexChunked;
// values <= 0 default to DefaultMaxSourceBytes.
func NewContentStore(dbPath, projectDir string, titleWeight float64, maxSourceBytes int, opts ...Option) *ContentStore {
	if titleWeight <= 0 {
		titleWeight = 2.0
	}
	if maxSourceBytes <= 0 {
		maxSourceBytes = DefaultMaxSourceBytes
	}
	s := &ContentStore{
		dbPath:           dbPath,
		projectDir:       projectDir,
		titleWeight:      titleWeight,
		maxSourceBytes:   maxSourceBytes,
		fuzzyCache:       make(map[string]*string),
		encryptionKey:    EncryptionKeyFromEnv(),
		encryptionSource: encryptionKeyEnv,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// getDB returns the database connection, initializing it on first call.
// On corruption, it backs up the corrupt file and retries once.
func (s *ContentStore) getDB() (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db != nil {
		return s.db, nil
	}
	if err := validateEncryptionKey(s.encryptionKey, s.encryptionSource); err != nil {
		return nil, err
	}

	dbDir := filepath.Dir(s.dbPath)
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating DB directory: %w", err)
	}

	if s.projectDir != "" {
		_ = os.WriteFile(filepath.Join(dbDir, ".project"), []byte(s.projectDir+"\n"), 0o644)
	}

	db, err := s.openDB()
	if err != nil && sqliteutil.IsWrongPassphrase(err) && !sqliteutil.IsGarbageFile(s.dbPath) {
		return nil, err
	}
	if err != nil && sqliteutil.IsSQLiteCorruption(err) {
		slog.Warn("corrupt database detected, backing up and recreating", "path", s.dbPath, "error", err)
		// TODO(#90): BackupCorruptDB renames s.dbPath, so when the DB is a symlink
		// (knowledge.db kept in a separate DB repo and linked into .capy/) it renames
		// the link, not the target — stranding the real file. capy encrypt resolves
		// symlinks before its swap; this path does not yet. Pre-existing, out of scope.
		// Fixing it must not rename the target: a project file may name a symlink
		// to any path as the final component (config.checkProjectStoreLocations
		// confines only its parent directories), so the target is not capy's.
		sqliteutil.BackupCorruptDB(s.dbPath)
		db, err = s.openDB()
		if err != nil {
			return nil, fmt.Errorf("opening database after recovery: %w", err)
		}
	}
	if err != nil {
		return nil, err
	}

	s.db = db
	return db, nil
}

func (s *ContentStore) openDB() (*sql.DB, error) {
	dsn := EncryptedDSN(s.dbPath, s.encryptionKey) +
		"&_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqliteutil.OpenWithCanary(s.ctx(), dsn, s.dbPath, s.encryptionSource)
	if err != nil {
		return nil, err
	}

	if _, err := db.Exec("PRAGMA mmap_size = 268435456"); err != nil {
		slog.Warn("failed to set mmap_size pragma", "error", err)
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("initializing schema: %w", err)
	}

	if err := applyMigrations(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("applying migrations: %w", err)
	}

	if err := s.prepareStatements(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("preparing statements: %w", err)
	}

	return db, nil
}

func (s *ContentStore) prepareStatements(db *sql.DB) error {
	var err error

	// --- Indexing ---

	s.stmtInsertSource, err = db.Prepare(`
		INSERT INTO sources (label, content_type, chunk_count, code_chunk_count, content_hash, kind, file_path, file_check_seq, fetch_validated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}

	s.stmtInsertChunk, err = db.Prepare(`
		INSERT INTO chunks (title, content, source_id, content_type)
		VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}

	s.stmtInsertTrigram, err = db.Prepare(`
		INSERT INTO chunks_trigram (title, content, source_id, content_type)
		VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}

	s.stmtInsertVocab, err = db.Prepare(`INSERT OR IGNORE INTO vocabulary (word) VALUES (?)`)
	if err != nil {
		return err
	}

	s.stmtDeleteChunksBySource, err = db.Prepare(`DELETE FROM chunks WHERE source_id = ?`)
	if err != nil {
		return err
	}

	s.stmtDeleteTrigramBySource, err = db.Prepare(`DELETE FROM chunks_trigram WHERE source_id = ?`)
	if err != nil {
		return err
	}

	s.stmtDeleteSource, err = db.Prepare(`DELETE FROM sources WHERE id = ?`)
	if err != nil {
		return err
	}

	s.stmtFindSourceByLabel, err = db.Prepare(`
		SELECT id, content_hash, kind, file_path, file_check_seq, chunk_count FROM sources WHERE label = ?`)
	if err != nil {
		return err
	}

	s.stmtUpdateSourceAccess, err = db.Prepare(`
		UPDATE sources SET last_accessed_at = datetime('now') WHERE label = ? AND content_hash = ?`)
	if err != nil {
		return err
	}

	s.stmtUpdateSourceKind, err = db.Prepare(`
		UPDATE sources SET kind = ?, last_accessed_at = datetime('now') WHERE id = ?`)
	if err != nil {
		return err
	}

	s.stmtUpdateSourceFilePath, err = db.Prepare(`
		UPDATE sources SET file_path = ?, file_check_seq = 0 WHERE id = ?`)
	if err != nil {
		return err
	}

	s.stmtListFileBackedSources, err = db.Prepare(staleSourcesSQL)
	if err != nil {
		return err
	}

	// --- Search ---

	s.stmtFuzzyVocab, err = db.Prepare(`
		SELECT word FROM vocabulary WHERE length(word) BETWEEN ? AND ?`)
	if err != nil {
		return err
	}

	// --- Queries ---

	s.stmtGetSourceMeta, err = db.Prepare(`
		SELECT id, label, chunk_count, indexed_at, kind, fetch_validated_at_ms FROM sources WHERE label = ?`)
	if err != nil {
		return err
	}

	s.stmtListSources, err = db.Prepare(`
		SELECT id, label, content_type, chunk_count, code_chunk_count,
			indexed_at, last_accessed_at, access_count, content_hash, kind
		FROM sources ORDER BY id DESC`)
	if err != nil {
		return err
	}

	s.stmtChunksBySource, err = db.Prepare(`
		SELECT c.title, c.content, c.content_type, s.label, c.source_id
		FROM chunks c
		JOIN sources s ON s.id = c.source_id
		WHERE c.source_id = ?
		ORDER BY c.rowid`)
	if err != nil {
		return err
	}

	s.stmtSourceChunkCount, err = db.Prepare(`
		SELECT chunk_count FROM sources WHERE id = ?`)
	if err != nil {
		return err
	}

	s.stmtChunkContent, err = db.Prepare(`
		SELECT content FROM chunks WHERE source_id = ?`)
	if err != nil {
		return err
	}

	s.stmtTrackAccess, err = db.Prepare(`
		UPDATE sources SET last_accessed_at = datetime('now'), access_count = access_count + 1
		WHERE id = ?`)
	if err != nil {
		return err
	}

	return nil
}

// Close finalizes statements, checkpoints WAL, and closes the database.
//
// WAL checkpoint architecture (see ADR-016):
//
// SQLite WAL mode creates sidecar files (.db-wal, .db-shm) that must be
// flushed into the main .db file before git operations — git only tracks the
// main file, and stale sidecars cause corruption on branch switches (ADR-015).
//
// Checkpoint requires exclusive WAL access. database/sql maintains a connection
// pool, and wal_checkpoint(TRUNCATE) silently degrades to passive (incomplete)
// if other pool connections hold the WAL open. To solve this:
//
//  1. Close all prepared statements
//  2. Close the connection pool (db.Close) — releases all WAL readers
//  3. Open a fresh single connection and run PRAGMA wal_checkpoint(TRUNCATE)
//
// This is the primary checkpoint mechanism. The CLI command `capy checkpoint`
// uses Checkpoint() which does step 3 standalone (for use when the server is
// not running). A git pre-commit hook calls `capy checkpoint` as a safety net.
func (s *ContentStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return nil
	}

	stmts := []*sql.Stmt{
		s.stmtInsertSource, s.stmtInsertChunk, s.stmtInsertTrigram,
		s.stmtInsertVocab, s.stmtDeleteChunksBySource, s.stmtDeleteTrigramBySource,
		s.stmtDeleteSource, s.stmtFindSourceByLabel, s.stmtUpdateSourceAccess,
		s.stmtUpdateSourceKind, s.stmtUpdateSourceFilePath,
		s.stmtListFileBackedSources,
		s.stmtFuzzyVocab, s.stmtGetSourceMeta,
		s.stmtListSources, s.stmtChunksBySource,
		s.stmtSourceChunkCount, s.stmtChunkContent, s.stmtTrackAccess,
	}
	for _, stmt := range stmts {
		if stmt != nil {
			stmt.Close()
		}
	}

	// Close the connection pool FIRST. This releases all pooled connections
	// that hold the WAL open. Without this, wal_checkpoint(TRUNCATE) can't
	// get exclusive access and silently degrades to passive (incomplete).
	err := s.db.Close()
	s.db = nil

	// Now checkpoint with a fresh single connection — no other connections
	// exist, so TRUNCATE gets exclusive access and fully flushes the WAL.
	if cpErr := s.checkpoint(); cpErr != nil {
		if err == nil {
			err = cpErr
		}
	}

	return err
}

// openSingleConn opens a dedicated single-connection *sql.DB to the encrypted
// database, separate from the pool. Maintenance operations (Vacuum, RebuildFTS,
// Checkpoint, checkpoint) that must run outside the pool share this setup:
// encryption key, WAL journal mode, the given busy timeout, and a hard cap of
// one connection. Callers own the returned handle and must defer Close.
func (s *ContentStore) openSingleConn(busyTimeoutMs int) (*sql.DB, error) {
	if err := validateEncryptionKey(s.encryptionKey, s.encryptionSource); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("%s&_journal_mode=WAL&_busy_timeout=%d", EncryptedDSN(s.dbPath, s.encryptionKey), busyTimeoutMs)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// checkpoint opens a dedicated single connection and runs
// PRAGMA wal_checkpoint(TRUNCATE). Must be called after the
// connection pool is closed so no other connections hold the WAL.
func (s *ContentStore) checkpoint() error {
	db, err := s.openSingleConn(5000)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

func (s *ContentStore) optimizeFTS(db *sql.DB) {
	if _, err := db.Exec("INSERT INTO chunks(chunks) VALUES ('optimize')"); err != nil {
		slog.Warn("FTS5 optimize failed for chunks", "error", err)
	}
	if _, err := db.Exec("INSERT INTO chunks_trigram(chunks_trigram) VALUES ('optimize')"); err != nil {
		slog.Warn("FTS5 optimize failed for chunks_trigram", "error", err)
	}
}

// Vacuum runs VACUUM to reclaim dead pages from the database file. Opens a
// dedicated single connection (not the pool) since VACUUM rewrites the entire
// file — with SQLCipher this also re-encrypts, so it's heavier than plain SQLite.
func (s *ContentStore) Vacuum() error {
	db, err := s.openSingleConn(10000)
	if err != nil {
		return fmt.Errorf("opening database for vacuum: %w", err)
	}
	defer db.Close()

	if _, err := db.Exec("VACUUM"); err != nil {
		return fmt.Errorf("vacuum failed: %w", err)
	}
	return nil
}

// RebuildFTS fully reconstructs the FTS5 indexes (chunks, chunks_trigram) from
// their content tables. Unlike the incremental 'optimize' merge that optimizeFTS
// runs every optimizeEvery inserts, 'rebuild' discards accumulated delete-
// tombstone segments left behind when sources are evicted. Those segments pin
// disk pages that VACUUM cannot reclaim on its own — the freelist stays at 0
// because the pages belong to the FTS5 data tables, not the free list. After a
// rebuild the freed pages land on the freelist, so callers should follow with
// Vacuum to actually shrink the file. Opens a dedicated single connection (not
// the pool), mirroring Vacuum.
func (s *ContentStore) RebuildFTS() error {
	// openSingleConn bypasses the pool's lazy schema creation, so a store that
	// was never opened (fresh project, or `cleanup --optimize` as the first
	// operation) would have no FTS tables to rebuild — "no such table: chunks".
	// Initialize through the pool first; the busy-tolerant checkpoint below
	// already accounts for the pool being open.
	if _, err := s.getDB(); err != nil {
		return fmt.Errorf("initializing database for FTS rebuild: %w", err)
	}
	db, err := s.openSingleConn(10000)
	if err != nil {
		return fmt.Errorf("opening database for FTS rebuild: %w", err)
	}
	defer db.Close()

	if _, err := db.Exec("INSERT INTO chunks(chunks) VALUES ('rebuild')"); err != nil {
		return fmt.Errorf("rebuilding chunks FTS index: %w", err)
	}
	if _, err := db.Exec("INSERT INTO chunks_trigram(chunks_trigram) VALUES ('rebuild')"); err != nil {
		return fmt.Errorf("rebuilding chunks_trigram FTS index: %w", err)
	}
	// Flush the rebuild out of the WAL so the freed pages are visible to the
	// VACUUM that callers run next. Unlike Checkpoint, a busy result is
	// tolerable rather than fatal here: when invoked after a cleanup pass the
	// pool is still open, so TRUNCATE legitimately downgrades to PASSIVE. The
	// subsequent VACUUM opens its own connection and rewrites the full logical
	// DB (WAL frames included), so an incomplete checkpoint costs no
	// reclamation — but it is worth surfacing.
	var busy, logFrames, checkpointed int
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("checkpointing WAL after FTS rebuild: %w", err)
	}
	if busy > 0 {
		slog.Warn("WAL checkpoint incomplete after FTS rebuild (pool connections busy); VACUUM will still reclaim", "busy_pages", busy)
	}
	return nil
}

// Optimize reclaims FTS5 tombstone bloat: RebuildFTS releases the stale
// segment pages to the freelist, then Vacuum compacts the file (ADR-029). This
// is the only sequence that shrinks a DB bloated by index/evict churn — a plain
// Vacuum leaves the tombstone pages because they belong to the FTS5 data
// tables, not the freelist. Shared by `capy cleanup --optimize` and the
// `capy_cleanup` MCP tool's `optimize` flag so both surfaces stay in lockstep.
func (s *ContentStore) Optimize() error {
	if err := s.RebuildFTS(); err != nil {
		return fmt.Errorf("optimize failed: %w", err)
	}
	if err := s.Vacuum(); err != nil {
		return fmt.Errorf("vacuum after optimize failed: %w", err)
	}
	return nil
}

// MaxSourceBytes returns the effective per-source size limit that indexing
// enforces, after the default for unset configuration is applied.
func (s *ContentStore) MaxSourceBytes() int {
	return s.maxSourceBytes
}

// FreelistRatio returns the ratio of freelist pages to total pages.
// Returns 0 if total pages is 0 or on any error.
func (s *ContentStore) FreelistRatio() float64 {
	db, err := s.getDB()
	if err != nil {
		return 0
	}
	var freelist, total int64
	db.QueryRow("PRAGMA freelist_count").Scan(&freelist)
	db.QueryRow("PRAGMA page_count").Scan(&total)
	if total == 0 {
		return 0
	}
	return float64(freelist) / float64(total)
}

// Checkpoint flushes the WAL into the main database file using a dedicated
// single connection (not the connection pool). This is the correct way to
// checkpoint from outside the running server — e.g., from `capy checkpoint`.
func (s *ContentStore) Checkpoint() error {
	db, err := s.openSingleConn(5000)
	if err != nil {
		return fmt.Errorf("opening database for checkpoint: %w", err)
	}
	defer db.Close()

	var busy, log, checkpointed int
	err = db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed)
	if err != nil {
		return fmt.Errorf("checkpoint pragma failed: %w", err)
	}
	if busy > 0 {
		return fmt.Errorf("checkpoint incomplete: %d pages busy (another process has the DB open)", busy)
	}

	return nil
}
