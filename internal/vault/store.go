package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/serpro69/capy/internal/sqliteutil"
	"github.com/serpro69/capy/internal/store"
)

// minUUIDPrefix is the shortest partial UUID accepted for lookups (git-style).
const minUUIDPrefix = 8

// sessionIDPrefixPattern returns a LIKE pattern that treats every byte in the
// caller-provided prefix literally. In particular, SQLite's '%' and '_'
// metacharacters must not broaden a session lookup that may lead to mutation.
func sessionIDPrefixPattern(prefix string) (string, error) {
	if len(prefix) < minUUIDPrefix {
		return "", fmt.Errorf("session id must be at least %d characters", minUUIDPrefix)
	}

	var pattern strings.Builder
	pattern.Grow(len(prefix) + 1)
	for i := range len(prefix) {
		switch prefix[i] {
		case '%', '_', '\\':
			pattern.WriteByte('\\')
		}
		pattern.WriteByte(prefix[i])
	}
	pattern.WriteByte('%')
	return pattern.String(), nil
}

// preferExactSession narrows a literal-prefix lookup that matched several
// sessions to the one whose ID equals the input byte for byte, if any. A
// complete ID is therefore never ambiguous merely because it also begins a
// longer ID (legacy filename-derived IDs) or because LIKE's ASCII case folding
// matched an ID differing only in case; without this, such a session could not
// be selected by any input. Other matches are returned unchanged. See ADR-038,
// which also requires callers holding a captured full ID to resolve it exactly.
// briefReader.resolve applies the same rule in SQL, because its LIMIT 2 prefix
// query may not return the exact row; keep the two in step.
func preferExactSession(matches []Session, id string) []Session {
	if len(matches) < 2 {
		return matches
	}
	for i := range matches {
		if matches[i].UUID == id {
			return matches[i : i+1]
		}
	}
	return matches
}

// currentIndexVersion stamps the FTS indexer logic. Bump it whenever scanner.go's
// extraction changes in a way that should re-index already-archived sessions —
// but ONLY across a released boundary. Within an unreleased version (nothing
// shipped, no durable vault holds the version yet) the indexer may be redefined in
// place without a bump, since a single reindex still produces the complete result.
//
//   - v1: tool_result rows indexed as result text only.
//
//   - v2: tool_result rows tagged with their originating call summary
//     (ToolResult.CallSummary, correlated by the Claude decoder), AND FTS-excluded result bodies
//     (scanner.go ftsExcludedResult): Read/NotebookRead file/cell dumps and
//     Edit/Write success boilerplate (its real signal — the diff — lives in
//     toolUseResult, not the indexable message body). Each excluded call stays
//     searchable on the assistant row. Edit/Write exclusion (design.md § Addenda A3)
//     was added in-place on the unreleased vault_v2 branch — no bump, since nothing
//     shipped holds v2 yet and a single reindex still produces the complete result.
//
//   - v3: chunk-granularity FTS added (vault_chunks / vault_chunks_trigram,
//     migration 0004; chunks built by chunker.go from the same scan that feeds
//     vault_fts). Sessions below v3 have empty chunk tables until
//     `capy vault reindex` backfills them.
//
//   - v4: generic/MCP tool-input summaries in scanner.go toolUseSummary (issue
//     #89). Previously only a hard-coded set of common tools (Read/Bash/Agent/…)
//     rendered their inputs; every other tool (MCP tools, ToolSearch, WebFetch,
//     custom tools) indexed as the bare name. v4 extracts a bounded, sanitized
//     key=value summary for those calls, so a v3 session's assistant tool_use and
//     tool_result rows are stale (its chunk tables are intact, but the rows lack
//     the new input text) until `capy vault reindex` rebuilds them.
//
//   - v5: recover a complete Claude conversation record appended directly to a
//     torn JSON object without a newline. Earlier decoders skipped the whole
//     physical line, so an otherwise intact trailing user turn was absent from
//     FTS and semantic chunks until `capy vault reindex` rebuilt them.
//
// Sessions whose index_version is below this are upgraded by `capy vault reindex`
// (DB-driven, covers archived-and-deleted-from-disk sessions) or opportunistically
// by a re-`import` of a still-on-disk session (see import.go skip gate).
const currentIndexVersion = 5

// schemaSQL is the full vault schema for a FRESH vault. Every table uses IF NOT
// EXISTS so the DDL is safe to run on each open. vault_migrations is created by
// the migration framework (migrations.go), not here.
//
// Ordering invariant: openDB runs schemaSQL BEFORE migrateVault, so on a legacy
// vault every CREATE TABLE IF NOT EXISTS here is a no-op against the OLD table
// shape. schemaSQL may therefore only reference columns that exist in every
// historical schema outside its own CREATE TABLE bodies — in particular an
// index over a column a migration adds (idx_sessions_parent over parent_uuid,
// migration 0006) belongs in that migration ONLY, never here.
const schemaSQL = `
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA busy_timeout = 5000;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS vault_sessions (
  uuid               TEXT PRIMARY KEY,
  title              TEXT,
  start_time         DATETIME,
  end_time           DATETIME,
  message_count      INTEGER NOT NULL DEFAULT 0,
  size_bytes         INTEGER NOT NULL DEFAULT 0,
  content_hash       TEXT NOT NULL,
  machine_id         TEXT NOT NULL,
  claude_project_dir TEXT NOT NULL,
  project_path       TEXT NOT NULL,
  git_branch         TEXT,
  archived_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
  index_version      INTEGER NOT NULL DEFAULT 1,
  raw_jsonl          BLOB NOT NULL,
  encoding           TEXT,
  platform           TEXT NOT NULL DEFAULT 'claude-code',
  parent_uuid        TEXT
);

` + sessionNamesTableSQL + sessionProjectsTableSQL + sessionDeletionsTableSQL + `

CREATE TABLE IF NOT EXISTS vault_files (
  session_uuid  TEXT NOT NULL REFERENCES vault_sessions(uuid) ON DELETE CASCADE,
  relative_path TEXT NOT NULL,
  raw_content   BLOB NOT NULL,
  encoding      TEXT,
  PRIMARY KEY (session_uuid, relative_path)
);

CREATE VIRTUAL TABLE IF NOT EXISTS vault_fts USING fts5(
  content_text,
  session_uuid  UNINDEXED,
  subagent_id   UNINDEXED,
  turn_index    UNINDEXED,
  message_index UNINDEXED,
  line_index    UNINDEXED,
  role          UNINDEXED,
  tokenize='porter unicode61'
);

CREATE TABLE IF NOT EXISTS vault_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sessions_end_time ON vault_sessions(end_time DESC);
` + briefIndexSQL + chunkFTSTablesSQL

// sessionNamesTableSQL is shared verbatim between schemaSQL (fresh vaults) and
// migration 0005 (legacy vaults), so both paths enforce the same ownership and
// tombstone contract.
const sessionNamesTableSQL = `
CREATE TABLE IF NOT EXISTS vault_session_names (
  session_uuid  TEXT PRIMARY KEY REFERENCES vault_sessions(uuid) ON DELETE CASCADE,
  custom_title  TEXT CHECK (custom_title IS NULL OR custom_title <> ''),
  renamed_at_ns INTEGER NOT NULL,
  machine_id    TEXT NOT NULL
);
`

// sessionProjectsTableSQL is shared by fresh vaults and migration 0007 so
// ownership, non-empty overrides and clear tombstones have identical constraints.
const sessionProjectsTableSQL = `
CREATE TABLE IF NOT EXISTS vault_session_projects (
  session_uuid   TEXT PRIMARY KEY REFERENCES vault_sessions(uuid) ON DELETE CASCADE,
  custom_project TEXT CHECK (custom_project IS NULL OR custom_project <> ''),
  updated_at_ns  INTEGER NOT NULL,
  machine_id     TEXT NOT NULL
);
`

// chunkFTSTablesSQL creates the two chunk-granularity FTS5 layer tables used by
// the shared retrieval engine (internal/retrieval): a porter-stemmed layer and a
// trigram layer, mirroring knowledge.db's chunks/chunks_trigram design. It is
// shared verbatim between schemaSQL (fresh vaults) and migration 0004 (legacy
// vaults) so the two paths can never diverge.
//
// Column-order invariant: title and content_text MUST stay the first two
// declared columns, in that order — the shared layer-query skeleton hardcodes
// highlight(<table>, 1, …) and bm25(<table>, titleWeight, 1.0) around those
// positions (see retrieval.CorpusConfig).
//
// first_line_index anchors a chunk to the raw-JSONL line of its first
// constituent scanner result, so a chunk hit can open at the right line in the
// TUI / `capy vault show`. The per-line vault_fts table is unrelated and
// untouched (display/navigation).
const chunkFTSTablesSQL = `
CREATE VIRTUAL TABLE IF NOT EXISTS vault_chunks USING fts5(
  title,
  content_text,
  session_uuid     UNINDEXED,
  subagent_id      UNINDEXED,
  chunk_index      UNINDEXED,
  first_line_index UNINDEXED,
  tokenize='porter unicode61'
);

CREATE VIRTUAL TABLE IF NOT EXISTS vault_chunks_trigram USING fts5(
  title,
  content_text,
  session_uuid     UNINDEXED,
  subagent_id      UNINDEXED,
  chunk_index      UNINDEXED,
  first_line_index UNINDEXED,
  tokenize='trigram'
);
`

// sessionMetaColumns is the table-qualified column list returned for list and
// lookup queries. Callers append sessionMetaJoin for the s/n/p aliases. It omits
// the potentially large raw_jsonl blob while retaining imported metadata and
// vault-owned title/project provenance.
const sessionMetaColumns = `s.uuid, s.title, s.start_time, s.end_time, s.message_count, s.size_bytes, ` +
	`s.content_hash, s.machine_id, s.claude_project_dir, s.project_path, s.git_branch, s.archived_at, ` +
	`s.index_version, n.custom_title, n.renamed_at_ns, n.machine_id, s.platform, s.parent_uuid, ` +
	`p.custom_project, p.updated_at_ns, p.machine_id`

const sessionMetaJoin = ` FROM vault_sessions s
	LEFT JOIN vault_session_names n ON n.session_uuid = s.uuid
	LEFT JOIN vault_session_projects p ON p.session_uuid = s.uuid`

// ErrSessionNotFound is returned when no session matches a lookup.
var ErrSessionNotFound = errors.New("session not found")

// ErrStoreClosed is returned by a cached-statement read method (GetSession,
// GetFiles) when Close finalized the store's prepared statements concurrently,
// between getDB and the statement snapshot. It is distinct from a real query
// error and, in practice, only surfaces if a caller races the server's shutdown.
var ErrStoreClosed = errors.New("vault store is closed")

// AmbiguousUUIDError is returned when a partial UUID matches more than one
// session. Candidates carries the matches so callers can help the user
// disambiguate (date, project, title).
type AmbiguousUUIDError struct {
	Prefix     string
	Candidates []Session
}

// SessionName is capy-owned name state for one archived session. A nil *SessionName
// means the session has never been named. A non-nil state with CustomTitle == nil
// is an explicit clear tombstone; a non-empty CustomTitle is the active override.
type SessionName struct {
	CustomTitle *string
	RenamedAtNS int64
	MachineID   string
}

func (e *AmbiguousUUIDError) Error() string {
	return fmt.Sprintf("ambiguous session id %q matches %d sessions", e.Prefix, len(e.Candidates))
}

// Session is one archived session row (vault_sessions). RawJSONL is populated
// only by lookups that request it (GetSession); list queries leave it nil.
type Session struct {
	UUID         string
	Title        string
	StartTime    time.Time
	EndTime      time.Time
	MessageCount int
	SizeBytes    int64
	ContentHash  string
	MachineID    string
	// ClaudeProjectDir is the platform's LOCATION HINT (the column keeps its
	// historical name): the mangled ~/.claude/projects dir for Claude Code, the
	// rollout path relative to $CODEX_HOME (slash-separated, .zst stripped) for
	// Codex. Restore writes the session back under it.
	ClaudeProjectDir string
	ProjectPath      string
	GitBranch        string // empty == NULL
	ArchivedAt       string // DB-managed timestamp; opaque string
	IndexVersion     int    // FTS indexer version stamp (see currentIndexVersion)
	// Platform is the agent CLI that produced the session (vault_sessions.platform,
	// migration 0006). Reads always return a stored value (the column defaults to
	// claude-code, so pre-0006 rows read as Claude). On WRITE an empty value is
	// normalized to PlatformClaudeCode — mirroring the column default, so callers
	// that predate the field keep writing Claude rows — while any other value must
	// pass ParsePlatform or the write fails (writeRecord): an unrecognized platform
	// is never persisted. The read-side twin is Platform.OrClaude: a Session built
	// in memory without the field (tests, older callers) is dispatched as Claude by
	// the display and restore paths, while DecoderFor itself stays strict.
	Platform Platform
	// ParentUUID is the parent session of a child rollout (Codex sub-agents are
	// standalone rollouts linked by parent_uuid). Empty == NULL; no foreign key.
	// Invariant relied on by the CLI's short-id rendering: a parent and its
	// children always share one Platform (a child is spawned by its own CLI), so
	// either side's Platform may format the other's id. Revisit if a platform
	// ever links cross-platform children.
	ParentUUID      string
	RawJSONL        []byte
	Name            *SessionName
	ProjectOverride *SessionProject
}

// File is one preserved sidecar from a session directory (vault_files).
type File struct {
	RelativePath string
	RawContent   []byte
}

// FTSRow is one searchable message (vault_fts). SubagentID is "" for main-session
// rows (empty-string sentinel, never NULL).
type FTSRow struct {
	SessionUUID  string
	SubagentID   string
	TurnIndex    int
	MessageIndex int
	LineIndex    int
	Role         string
	ContentText  string
}

// SessionRecord bundles a session row with its associated files, per-line FTS
// rows, and semantic chunks for one transactional write.
type SessionRecord struct {
	Session Session
	Files   []File
	FTS     []FTSRow
	Chunks  []Chunk
}

// ListOptions filters and bounds ListSessions.
type ListOptions struct {
	Project string // literal substring match on the effective project; "" == no filter
	// Name is a literal, case-insensitive substring over the resolved effective
	// title ("" == no filter). Folding is Unicode simple lowercasing in Go
	// (ContainsFold) — SQLite's lower()/NOCASE folds ASCII only — so %, _,
	// quotes, and FTS operators are ordinary characters, never query syntax.
	Name string
	// Limit bounds the result count (<= 0 == no limit). With no Name filter it
	// is pushed into SQL; with a Name filter it must be applied in Go AFTER the
	// name predicate — a SQL LIMIT would pre-truncate the candidate rows before
	// filtering. Any new Go-side predicate must keep the limit after it.
	Limit int
	// IncludeChildren lists child sessions (parent_uuid IS NOT NULL) alongside
	// top-level ones. The default (false) hides them — mirroring Codex's own
	// pickers, which reach sub-agent threads from their parent, not from the
	// top-level list (design § Sub-agent Model). Claude sessions never carry a
	// parent, so a Claude-only vault lists identically either way.
	IncludeChildren bool
	// ChildrenOnly selects archived rows with a parent UUID, including orphans.
	ChildrenOnly bool
	// Platform restricts the listing to one platform ("" == no filter).
	Platform Platform
}

func (opts ListOptions) ValidateChildMode() error {
	if opts.IncludeChildren && opts.ChildrenOnly {
		return errors.New("--include-children and --children-only are mutually exclusive")
	}
	return nil
}

// SearchOptions controls Search.
type SearchOptions struct {
	Query       string
	Raw         bool      // true == raw FTS5 MATCH syntax; false == plain keyword (auto-quoted)
	Project     string    // literal substring of the effective project; mutually exclusive with ProjectPath
	ProjectPath string    // literal substring of the imported path (implicit filesystem scope)
	Platform    Platform  // producing agent CLI; "" == no filter
	Role        string    // "", or user|assistant|tool|system
	After       time.Time // filter on end_time >= After
	Before      time.Time // filter on end_time <= Before
	Limit       int       // <= 0 == default (20)
}

const defaultSearchLimit = 20

// SearchResult is one FTS hit, carrying the navigation anchors (subagent_id +
// line_index) plus enough session metadata for display. It is shared by the
// per-line Search (vault_fts) and the chunk-granularity SearchChunks
// (vault_chunks); fields that only one flavor can populate are documented
// below.
type SearchResult struct {
	SessionUUID string
	SubagentID  string
	// LineIndex is the raw-JSONL anchor: the matched line for per-line hits,
	// the chunk's first_line_index for chunk hits.
	LineIndex int
	// ChunkIndex is the chunk's session-wide number (chunk hits only); zero is
	// a valid first index, so HasChunkIndex records whether the row carried one.
	ChunkIndex    int
	HasChunkIndex bool
	// Role is set on per-line hits only; "" for chunk hits — a semantic chunk
	// spans mixed user/assistant/tool lines, so role is undefined at chunk
	// granularity (design vault-session-search, Not Doing).
	Role          string
	Snippet       string
	SnippetStart  int // byte offset of Snippet's window in the redacted chunk content (chunk hits only)
	Title         string
	ProjectPath   string  // imported filesystem path
	Project       string  // effective project (per-line and chunk search)
	CustomProject *string // non-nil for a literal custom label, including one equal to ProjectPath
	EndTime       time.Time
	// Platform and ParentUUID are the session's stored platform and parent (see
	// Session), so a hit can be labeled per platform and marked as a child.
	Platform   Platform
	ParentUUID string
	// Content and MatchLayer are populated by SearchChunks only: the full
	// chunk text (so callers can run their own snippet extraction, and the
	// retrieval benchmark can test needle recall) and the retrieval layer
	// that matched ("porter", "trigram", "rrf(porter+trigram)", optionally
	// "fuzzy+"-prefixed). Per-line Search leaves both empty.
	Content    string
	MatchLayer string
}

// VaultStore manages the encrypted vault SQLite database. The DB is opened
// lazily on first use (getDB). It mirrors store.ContentStore's connection
// lifecycle: WAL mode, a canary-verified open, and a WAL checkpoint on Close.
//
// Concurrency: getDB serializes the one-time open under mu; the cached *sql.DB
// and *sql.Stmt objects it holds are themselves safe for concurrent use. Read
// methods that query via the returned *sql.DB (Search, SearchChunks, Stats,
// ListSessions, and the other db.QueryContext callers) run safely alongside the
// single writer (the server startup sweep) — the shared-handle pattern the
// server relies on (see server.getVault, Task 6). Methods that use a CACHED
// statement pointer (GetSession, GetFiles) snapshot it under mu via stmtLocked
// first, so they cannot race Close nil-ing those fields; a call that loses the
// race to Close gets a clean error, not a nil-deref. Close itself must still be
// quiesced against in-flight callers — the server does this via bgWg.Wait in
// shutdown. CLI commands remain single-goroutine.
type VaultStore struct {
	dbPath string

	mu sync.Mutex
	db *sql.DB

	stmtInsertSession        *sql.Stmt
	stmtUpdateSession        *sql.Stmt
	stmtInsertFile           *sql.Stmt
	stmtDeleteFilesBySession *sql.Stmt
	stmtInsertFTS            *sql.Stmt
	stmtDeleteFTSBySession   *sql.Stmt
	stmtInsertChunk          *sql.Stmt // vault_chunks (porter layer)
	stmtInsertChunkTrigram   *sql.Stmt // vault_chunks_trigram (trigram layer)
	stmtDeleteChunksPorter   *sql.Stmt
	stmtDeleteChunksTrigram  *sql.Stmt
	stmtSessionsByPrefix     *sql.Stmt
	stmtFilesBySession       *sql.Stmt
	stmtUpdateIndexVersion   *sql.Stmt
}

// NewVaultStore creates a VaultStore for the database at dbPath. The DB is not
// opened until the first operation.
func NewVaultStore(dbPath string) *VaultStore {
	return &VaultStore{dbPath: dbPath}
}

// Open eagerly opens (lazily creating) the vault DB so a wrong key or corrupt
// file surfaces immediately. The CLI calls it before a bulk Import: without the
// probe, Import would hit the same open error once per session and report N
// identical failures instead of one clean abort (see import.go and the Task 3
// follow-up in docs/feat/wip/vault/tasks.md). ctx cancels the open + canary probe.
func (s *VaultStore) Open(ctx context.Context) error {
	_, err := s.getDB(ctx)
	return err
}

// stmtLocked reads a cached prepared-statement pointer under mu, so a concurrent
// Close (which nils every statement field under the same lock) cannot race the
// pointer read. get is evaluated while mu is held. A nil return means Close won
// the race — the caller surfaces ErrStoreClosed instead of dereferencing nil.
// Using the returned (possibly already-closed) *sql.Stmt is safe: database/sql
// guards the statement object internally and yields a clean "statement is
// closed" error, never a crash. Query methods that go through the returned
// *sql.DB (Search, SearchChunks, Stats, ListSessions) need no snapshot — *sql.DB
// is concurrency-safe and is not nil'd by Close mid-call.
func (s *VaultStore) stmtLocked(get func() *sql.Stmt) *sql.Stmt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return get()
}

// getDB returns the connection, opening it on first call. On corruption it backs
// up the corrupt file and retries once — but a wrong passphrase on a real
// encrypted DB is never treated as corruption (no destructive recovery on a key
// typo). Mirrors store.ContentStore.getDB. ctx cancels the (first-call) open;
// once the connection is cached, ctx is unused on subsequent calls.
func (s *VaultStore) getDB(ctx context.Context) (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db != nil {
		return s.db, nil
	}

	if err := os.MkdirAll(filepath.Dir(s.dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("creating vault DB directory: %w", err)
	}

	db, err := s.openDB(ctx)
	if err != nil && sqliteutil.IsWrongPassphrase(err) && !sqliteutil.IsGarbageFile(s.dbPath) {
		return nil, err
	}
	if err != nil && sqliteutil.IsSQLiteCorruption(err) {
		slog.Warn("corrupt vault database detected, backing up and recreating", "path", s.dbPath, "error", err)
		sqliteutil.BackupCorruptDB(s.dbPath)
		db, err = s.openDB(ctx)
		if err != nil {
			return nil, fmt.Errorf("opening vault database after recovery: %w", err)
		}
	}
	if err != nil {
		return nil, err
	}

	s.db = db
	return db, nil
}

func (s *VaultStore) openDB(ctx context.Context) (*sql.DB, error) {
	key, err := RequireVaultKey()
	if err != nil {
		return nil, err
	}

	dsn := store.EncryptedDSN(s.dbPath, key) +
		"&_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000&_foreign_keys=ON"
	db, err := sqliteutil.OpenWithCanary(ctx, dsn, s.dbPath, vaultKeyEnv)
	if err != nil {
		return nil, err
	}

	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("initializing vault schema: %w", err)
	}

	if err := migrateVault(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("applying vault migrations: %w", err)
	}

	// Refuse a vault whose on-disk format is newer than this binary understands
	// (a future version's compressed blobs would otherwise be mis-read). Runs
	// after migrations so vault_meta exists; an unmarked (v1) vault passes.
	if _, err := checkReaderVersion(ctx, db); err != nil {
		db.Close()
		return nil, err
	}

	if err := s.prepareStatements(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("preparing vault statements: %w", err)
	}

	return db, nil
}

func (s *VaultStore) prepareStatements(ctx context.Context, db *sql.DB) error {
	var err error

	if s.stmtInsertSession, err = db.PrepareContext(ctx, `
		INSERT INTO vault_sessions
			(uuid, title, start_time, end_time, message_count, size_bytes, content_hash,
			 machine_id, claude_project_dir, project_path, git_branch, index_version, raw_jsonl, encoding,
			 platform, parent_uuid)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`); err != nil {
		return err
	}

	// Replacement UPDATE: overwrites metadata, location, and blob in place.
	// archived_at is deliberately omitted so the original archival time survives.
	if s.stmtUpdateSession, err = db.PrepareContext(ctx, `
		UPDATE vault_sessions SET
			title = ?, start_time = ?, end_time = ?, message_count = ?, size_bytes = ?,
			content_hash = ?, machine_id = ?,
			claude_project_dir = CASE WHEN ? AND platform = 'codex' THEN claude_project_dir ELSE ? END, project_path = ?,
			git_branch = ?, index_version = ?, raw_jsonl = ?, encoding = ?,
			platform = ?, parent_uuid = ?
		WHERE uuid = ?`); err != nil {
		return err
	}

	if s.stmtInsertFile, err = db.PrepareContext(ctx, `
		INSERT INTO vault_files (session_uuid, relative_path, raw_content, encoding) VALUES (?, ?, ?, ?)`); err != nil {
		return err
	}

	if s.stmtDeleteFilesBySession, err = db.PrepareContext(ctx, `DELETE FROM vault_files WHERE session_uuid = ?`); err != nil {
		return err
	}

	if s.stmtInsertFTS, err = db.PrepareContext(ctx, `
		INSERT INTO vault_fts
			(content_text, session_uuid, subagent_id, turn_index, message_index, line_index, role)
		VALUES (?, ?, ?, ?, ?, ?, ?)`); err != nil {
		return err
	}

	if s.stmtDeleteFTSBySession, err = db.PrepareContext(ctx, `DELETE FROM vault_fts WHERE session_uuid = ?`); err != nil {
		return err
	}

	if s.stmtInsertChunk, err = db.PrepareContext(ctx, `
		INSERT INTO vault_chunks
			(title, content_text, session_uuid, subagent_id, chunk_index, first_line_index)
		VALUES (?, ?, ?, ?, ?, ?)`); err != nil {
		return err
	}

	if s.stmtInsertChunkTrigram, err = db.PrepareContext(ctx, `
		INSERT INTO vault_chunks_trigram
			(title, content_text, session_uuid, subagent_id, chunk_index, first_line_index)
		VALUES (?, ?, ?, ?, ?, ?)`); err != nil {
		return err
	}

	if s.stmtDeleteChunksPorter, err = db.PrepareContext(ctx, `DELETE FROM vault_chunks WHERE session_uuid = ?`); err != nil {
		return err
	}

	if s.stmtDeleteChunksTrigram, err = db.PrepareContext(ctx, `DELETE FROM vault_chunks_trigram WHERE session_uuid = ?`); err != nil {
		return err
	}

	if s.stmtSessionsByPrefix, err = db.PrepareContext(ctx, `
		SELECT `+sessionMetaColumns+`, s.encoding, s.raw_jsonl
		`+sessionMetaJoin+` WHERE s.uuid LIKE ? ESCAPE '\' ORDER BY s.end_time DESC`); err != nil {
		return err
	}

	if s.stmtFilesBySession, err = db.PrepareContext(ctx, `
		SELECT relative_path, encoding, raw_content FROM vault_files
		WHERE session_uuid = ? ORDER BY relative_path`); err != nil {
		return err
	}

	if s.stmtUpdateIndexVersion, err = db.PrepareContext(ctx, `
		UPDATE vault_sessions SET index_version = ? WHERE uuid = ?`); err != nil {
		return err
	}

	return nil
}

func (s *VaultStore) statements() []*sql.Stmt {
	return []*sql.Stmt{
		s.stmtInsertSession, s.stmtUpdateSession, s.stmtInsertFile,
		s.stmtDeleteFilesBySession, s.stmtInsertFTS, s.stmtDeleteFTSBySession,
		s.stmtInsertChunk, s.stmtInsertChunkTrigram,
		s.stmtDeleteChunksPorter, s.stmtDeleteChunksTrigram,
		s.stmtSessionsByPrefix, s.stmtFilesBySession,
		s.stmtUpdateIndexVersion,
	}
}

// Close finalizes statements, closes the connection pool, and checkpoints the
// WAL into the main DB file. Like store.ContentStore.Close, the pool must close
// first so wal_checkpoint(TRUNCATE) gets exclusive access (see ADR-016).
func (s *VaultStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return nil
	}

	for _, stmt := range s.statements() {
		if stmt != nil {
			stmt.Close()
		}
	}
	s.stmtInsertSession = nil
	s.stmtUpdateSession = nil
	s.stmtInsertFile = nil
	s.stmtDeleteFilesBySession = nil
	s.stmtInsertFTS = nil
	s.stmtDeleteFTSBySession = nil
	s.stmtInsertChunk = nil
	s.stmtInsertChunkTrigram = nil
	s.stmtDeleteChunksPorter = nil
	s.stmtDeleteChunksTrigram = nil
	s.stmtSessionsByPrefix = nil
	s.stmtFilesBySession = nil
	s.stmtUpdateIndexVersion = nil

	err := s.db.Close()
	s.db = nil

	if cpErr := s.Checkpoint(); cpErr != nil && err == nil {
		err = cpErr
	}
	return err
}

// Checkpoint flushes the WAL into the main DB file using a dedicated single
// connection (not the pool), mirroring store.ContentStore.Checkpoint. It is the
// correct way to checkpoint from outside the running server — e.g. `capy vault
// checkpoint`, or Close after the pool is closed. Reports an error if another
// process still holds the DB open (busy pages remain, so the WAL can't be fully
// truncated).
func (s *VaultStore) Checkpoint() error {
	key, err := RequireVaultKey()
	if err != nil {
		return err
	}
	dsn := store.EncryptedDSN(s.dbPath, key) + "&_journal_mode=WAL&_busy_timeout=5000"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return fmt.Errorf("opening vault for checkpoint: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var busy, logFrames, checkpointed int
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("vault checkpoint pragma failed: %w", err)
	}
	if busy > 0 {
		return fmt.Errorf("vault checkpoint incomplete: %d pages busy (another process has the DB open)", busy)
	}
	return nil
}

// SessionWrite pairs a record with whether it overwrites an existing row
// (UPDATE) or inserts a new one (INSERT). WriteBatch applies a slice of these in
// a single transaction.
type SessionWrite struct {
	Record  *SessionRecord
	Replace bool
	// A loose rollout may update content but supplies no observed restore
	// path. Preserve the current Codex hint inside the replacement transaction.
	preserveCodexLocation bool
	// Name, when non-nil, is source name state merge carries alongside the
	// session row, reconciled into vault_session_names within the SAME
	// transaction: a new session and its name must commit atomically to satisfy
	// the foreign key, and a replace must not race a concurrent local rename.
	// The tuple is written verbatim iff it supersedes the stored state
	// (reconcileSessionNameTx); nil never touches the table. Disk import leaves
	// it nil — import never creates, changes, or removes a name row.
	Name *SessionName
	// Project carries independently ordered source project state in the same
	// transaction as the session and title. Disk import leaves it nil.
	Project *SessionProject
	// Merge reports the metadata that won inside this write transaction.
	reportMetadata bool
}

// InsertSession writes a new session, its files, and its FTS rows in one
// transaction. Use ReplaceSession to overwrite an existing UUID.
func (s *VaultStore) InsertSession(ctx context.Context, rec *SessionRecord) error {
	outcome, err := s.writeOne(ctx, SessionWrite{Record: rec, Replace: false})
	if err == nil && outcome.reason != "" {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, outcome.reason)
	}
	return err
}

// ReplaceSession overwrites an existing session in place (UPDATE, not
// DELETE+INSERT) so archived_at is preserved, then rebuilds its files and FTS
// rows. All within one transaction.
func (s *VaultStore) ReplaceSession(ctx context.Context, rec *SessionRecord) error {
	outcome, err := s.writeOne(ctx, SessionWrite{Record: rec, Replace: true})
	if err == nil && outcome.reason != "" {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, outcome.reason)
	}
	return err
}

// writeOne applies a single SessionWrite in its own transaction.
func (s *VaultStore) writeOne(ctx context.Context, w SessionWrite) (writeOutcome, error) {
	outcomes, err := s.WriteBatch(ctx, []SessionWrite{w})
	if err != nil {
		return writeOutcome{}, err
	}
	return outcomes[0], nil
}

// stampReaderVersion records the reader-version requirement of a write
// transaction: the highest version any record it wrote requires, or nothing when
// required == 0. Called exactly once per write tx (writeOne, WriteBatch) so the
// upsert runs once, not once per record.
func stampReaderVersion(ctx context.Context, tx *sql.Tx, required int) error {
	if required == 0 {
		return nil
	}
	return markMinReaderVersion(ctx, tx, required)
}

// WriteBatch applies multiple SessionWrites in a single transaction so a bulk
// import amortizes one write-lock acquisition (beginImmediate) across the batch
// instead of contending per session with a concurrent writer (e.g. the
// server-startup sweep). On any error the whole batch rolls back; the caller is
// expected to retry the batch's records individually via InsertSession/
// ReplaceSession (see import.go). A nil/empty batch is a no-op.
func (s *VaultStore) WriteBatch(ctx context.Context, writes []SessionWrite) ([]writeOutcome, error) {
	if len(writes) == 0 {
		return nil, nil
	}
	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := sqliteutil.BeginImmediateContext(ctx, db, "vault_meta")
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	// Stamp the reader marker ONCE per tx with the highest version any record in
	// the batch requires (design § Reader version), not once per record.
	required := 0
	outcomes := make([]writeOutcome, 0, len(writes))
	for _, w := range writes {
		outcome, err := s.writeRecord(ctx, tx, w)
		if err != nil {
			return nil, err
		}
		if w.reportMetadata && outcome.reason == "" {
			outcome.metadata, err = mergeSessionMetadata(ctx, tx, w.Record.Session.UUID)
			if err != nil {
				return nil, err
			}
		}
		required = max(required, outcome.readerVersion)
		outcomes = append(outcomes, outcome)
	}
	if err := stampReaderVersion(ctx, tx, required); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return outcomes, nil
}

// writePlatform resolves the platform value to persist for sess: an empty value
// is the column default (PlatformClaudeCode — callers that predate the field, and
// Claude rows generally, need not set it); any other value must be a known
// constant. An unrecognized value is refused rather than stored, because every
// read path dispatches on the stored value and the reader-version rule (codec.go)
// treats an unknown stored value as corruption.
func writePlatform(sess *Session) (Platform, error) {
	if sess.Platform == "" {
		return PlatformClaudeCode, nil
	}
	p, err := ParsePlatform(string(sess.Platform))
	if err != nil {
		return "", fmt.Errorf("session %s: %w", sess.UUID, err)
	}
	return p, nil
}

// requiredReaderVersion returns the vault_meta.min_reader_version a record needs
// once written: readerVersionPlatform for a non-Claude row (an older,
// platform-blind binary would restore/resume/merge it as Claude — design § Reader
// version), else readerVersionZstd when any of its blobs was zstd-encoded, else
// 0 (no requirement — readable by a v1 binary).
func requiredReaderVersion(platform Platform, anyZstd bool) int {
	if platform != PlatformClaudeCode {
		return readerVersionPlatform
	}
	if anyZstd {
		return readerVersionZstd
	}
	return 0
}

// writeRecord writes one session record within tx. A replace UPDATEs the row in
// place (preserving archived_at) and clears its files/FTS before rebuilding;
// an insert adds a fresh row. Children (files + FTS) are written in both cases.
// It returns the reader version the written record requires
// (requiredReaderVersion); the caller stamps the marker once per transaction.
func (s *VaultStore) writeRecord(ctx context.Context, tx *sql.Tx, w SessionWrite) (writeOutcome, error) {
	sess := &w.Record.Session
	deleted, err := sessionDeleted(ctx, tx, sess.UUID)
	if err != nil || deleted {
		return writeOutcome{reason: reasonDeleted}, err
	}
	platform, err := writePlatform(sess)
	if err != nil {
		return writeOutcome{}, err
	}
	// Compress at the blob seam only — content_hash/size_bytes/FTS were already
	// computed on the uncompressed bytes upstream (import.go), so encoding never
	// affects idempotency, the larger-wins merge tiebreaker, or search.
	rawData, rawEnc := encodeBlob(sess.RawJSONL)
	if w.Replace {
		res, err := tx.StmtContext(ctx, s.stmtUpdateSession).ExecContext(ctx,
			nullString(sess.Title), writeTime(sess.StartTime), writeTime(sess.EndTime),
			sess.MessageCount, sess.SizeBytes, sess.ContentHash, sess.MachineID,
			w.preserveCodexLocation, sess.ClaudeProjectDir, sess.ProjectPath, nullString(sess.GitBranch),
			sess.IndexVersion, rawData, rawEnc,
			string(platform), nullString(sess.ParentUUID),
			sess.UUID,
		)
		if err != nil {
			return writeOutcome{}, fmt.Errorf("update session: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return writeOutcome{reason: reasonDisappeared}, err
		}
		if _, err := tx.StmtContext(ctx, s.stmtDeleteFilesBySession).ExecContext(ctx, sess.UUID); err != nil {
			return writeOutcome{}, fmt.Errorf("delete files: %w", err)
		}
		if _, err := tx.StmtContext(ctx, s.stmtDeleteFTSBySession).ExecContext(ctx, sess.UUID); err != nil {
			return writeOutcome{}, fmt.Errorf("delete fts: %w", err)
		}
		if err := s.deleteChunks(ctx, tx, sess.UUID); err != nil {
			return writeOutcome{}, err
		}
	} else {
		if _, err := tx.StmtContext(ctx, s.stmtInsertSession).ExecContext(ctx,
			sess.UUID, nullString(sess.Title), writeTime(sess.StartTime), writeTime(sess.EndTime),
			sess.MessageCount, sess.SizeBytes, sess.ContentHash, sess.MachineID,
			sess.ClaudeProjectDir, sess.ProjectPath, nullString(sess.GitBranch),
			sess.IndexVersion, rawData, rawEnc,
			string(platform), nullString(sess.ParentUUID),
		); err != nil {
			return writeOutcome{}, fmt.Errorf("insert session: %w", err)
		}
	}
	// After the session row exists (FK parent) and before children: carried
	// title and project state reconcile in the same tx as the session.
	if w.Name != nil {
		if _, err := reconcileSessionNameTx(ctx, tx, sess.UUID, *w.Name); err != nil {
			return writeOutcome{}, err
		}
	}
	if w.Project != nil {
		if _, err := reconcileSessionProjectTx(ctx, tx, sess.UUID, *w.Project); err != nil {
			return writeOutcome{}, err
		}
	}
	childCompressed, err := s.writeChildren(ctx, tx, w.Record)
	if err != nil {
		return writeOutcome{}, err
	}
	return writeOutcome{readerVersion: requiredReaderVersion(platform, rawEnc == encodingZstd || childCompressed)}, nil
}

// writeChildren inserts the file and FTS rows for rec within tx. File blobs are
// compressed at the same seam as the main transcript; it reports whether any file
// blob was zstd-encoded so the caller can stamp min_reader_version once per tx.
func (s *VaultStore) writeChildren(ctx context.Context, tx *sql.Tx, rec *SessionRecord) (bool, error) {
	insFile := tx.StmtContext(ctx, s.stmtInsertFile)
	anyCompressed := false
	for _, f := range rec.Files {
		data, enc := encodeBlob(f.RawContent)
		if _, err := insFile.ExecContext(ctx, rec.Session.UUID, f.RelativePath, data, enc); err != nil {
			return false, fmt.Errorf("insert file %q: %w", f.RelativePath, err)
		}
		if enc == encodingZstd {
			anyCompressed = true
		}
	}

	insFTS := tx.StmtContext(ctx, s.stmtInsertFTS)
	for _, r := range rec.FTS {
		if _, err := insFTS.ExecContext(ctx,
			r.ContentText, rec.Session.UUID, r.SubagentID,
			r.TurnIndex, r.MessageIndex, r.LineIndex, r.Role,
		); err != nil {
			return false, fmt.Errorf("insert fts row: %w", err)
		}
	}
	if err := s.insertChunks(ctx, tx, rec.Session.UUID, rec.Chunks); err != nil {
		return false, err
	}
	return anyCompressed, nil
}

// insertChunks writes a session's chunk rows into BOTH layer tables (porter +
// trigram) within tx — the two-layer mirror of knowledge.db's chunks/
// chunks_trigram that the shared retrieval engine fuses with RRF.
func (s *VaultStore) insertChunks(ctx context.Context, tx *sql.Tx, uuid string, chunks []Chunk) error {
	insPorter := tx.StmtContext(ctx, s.stmtInsertChunk)
	insTrigram := tx.StmtContext(ctx, s.stmtInsertChunkTrigram)
	for _, c := range chunks {
		for _, ins := range []*sql.Stmt{insPorter, insTrigram} {
			if _, err := ins.ExecContext(ctx,
				c.Title, c.ContentText, uuid, c.SubagentID, c.ChunkIndex, c.FirstLineIndex,
			); err != nil {
				return fmt.Errorf("insert chunk row: %w", err)
			}
		}
	}
	return nil
}

// deleteChunks clears a session's rows from both chunk tables within tx.
// Like vault_fts, session_uuid is UNINDEXED so each delete is a full table
// scan — batch paths (RebuildFTSBatch) use one IN-scan instead.
func (s *VaultStore) deleteChunks(ctx context.Context, tx *sql.Tx, uuid string) error {
	if _, err := tx.StmtContext(ctx, s.stmtDeleteChunksPorter).ExecContext(ctx, uuid); err != nil {
		return fmt.Errorf("delete chunks: %w", err)
	}
	if _, err := tx.StmtContext(ctx, s.stmtDeleteChunksTrigram).ExecContext(ctx, uuid); err != nil {
		return fmt.Errorf("delete trigram chunks: %w", err)
	}
	return nil
}

// FTSRebuild bundles one session's freshly-scanned FTS rows and semantic
// chunks with the index_version they were produced at, for a batched
// index-only rebuild (RebuildFTSBatch). It carries no blob — a rebuild never
// rewrites raw_jsonl.
type FTSRebuild struct {
	UUID       string
	NewVersion int
	FTS        []FTSRow
	Chunks     []Chunk
}

// UpdateSessionFTS rebuilds a single session's FTS rows + chunks and bumps its
// index_version. It is the single-session convenience wrapper over
// RebuildFTSBatch (see there for the full semantics). A missing session is a safe
// no-op (returns nil).
func (s *VaultStore) UpdateSessionFTS(ctx context.Context, uuid string, newVersion int, fts []FTSRow, chunks []Chunk) error {
	_, err := s.RebuildFTSBatch(ctx, []FTSRebuild{{UUID: uuid, NewVersion: newVersion, FTS: fts, Chunks: chunks}})
	return err
}

// RebuildFTSBatch rebuilds the FTS rows for many sessions and bumps each one's
// index_version, in a single transaction. Unlike ReplaceSession it touches ONLY
// the search index and the version stamp — it does NOT rewrite raw_jsonl or any
// sidecar blob, so a full-vault reindex avoids massive WAL bloat / write
// amplification (the stored content is unchanged; only the derived index is
// rebuilt). Used by Reindex and by import's version-stale upgrade path.
//
// The per-session delete is collapsed into ONE `WHERE session_uuid IN (...)` pass
// over vault_fts instead of one delete per session. This matters because
// vault_fts.session_uuid is UNINDEXED (a deliberate schema choice — no external
// content table), so a `WHERE session_uuid = ?` delete is a full scan of the whole
// FTS index. Doing that once per session across a large vault is what turned
// reindex/import into an effective hang; one IN-scan per batch bounds it.
//
// Versions are bumped FIRST and RowsAffected is used as a per-session existence
// check: vault_fts has no foreign key to vault_sessions, so a session deleted
// concurrently (e.g. `capy vault delete` racing a reindex) is dropped from the
// batch before its FTS rows are deleted/reinserted — avoiding orphaned rows.
// Returns the number of sessions actually rebuilt (survivors); callers treat
// items - survivors as silently-skipped (vanished), not errors.
func (s *VaultStore) RebuildFTSBatch(ctx context.Context, items []FTSRebuild) (int, error) {
	outcomes, err := s.rebuildFTSBatch(ctx, items)
	n := 0
	for _, outcome := range outcomes {
		if outcome.reason == "" {
			n++
		}
	}
	return n, err
}

func (s *VaultStore) rebuildFTSBatch(ctx context.Context, items []FTSRebuild) ([]writeOutcome, error) {
	if len(items) == 0 {
		return nil, nil
	}
	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := sqliteutil.BeginImmediateContext(ctx, db, "vault_meta")
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	// Bump every version; keep only sessions that still exist (RowsAffected > 0).
	bump := tx.StmtContext(ctx, s.stmtUpdateIndexVersion)
	survivors := make([]FTSRebuild, 0, len(items))
	outcomes := make([]writeOutcome, len(items))
	for i, it := range items {
		deleted, err := sessionDeleted(ctx, tx, it.UUID)
		if err != nil {
			return nil, err
		}
		if deleted {
			outcomes[i].reason = reasonDeleted
			continue
		}
		res, err := bump.ExecContext(ctx, it.NewVersion, it.UUID)
		if err != nil {
			return nil, fmt.Errorf("update index_version %s: %w", it.UUID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n > 0 {
			survivors = append(survivors, it)
		} else {
			outcomes[i].reason = reasonDisappeared
		}
	}

	// One scan per index table deletes all survivors' existing rows (vault_fts +
	// both chunk tables — all three keep session_uuid UNINDEXED, so a per-session
	// delete would be a full scan each). The queries hold only `?` placeholders
	// (len(survivors) >= 1 here); the UUIDs are bound, never interpolated, and the
	// batch size (<= reindexBatchSessions) stays well under SQLite's
	// bind-parameter limit.
	uuids := make([]any, len(survivors))
	for i, it := range survivors {
		uuids[i] = it.UUID
	}
	if err := deleteSessionIndexes(ctx, tx, uuids); err != nil {
		return nil, err
	}

	insFTS := tx.StmtContext(ctx, s.stmtInsertFTS)
	for _, it := range survivors {
		for _, r := range it.FTS {
			if _, err := insFTS.ExecContext(ctx,
				r.ContentText, it.UUID, r.SubagentID,
				r.TurnIndex, r.MessageIndex, r.LineIndex, r.Role,
			); err != nil {
				return nil, fmt.Errorf("insert fts row for %s: %w", it.UUID, err)
			}
		}
		if err := s.insertChunks(ctx, tx, it.UUID, it.Chunks); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return outcomes, nil
}

// checkpointWAL truncates the WAL into the main DB file on the live connection
// pool. Reindex calls it between batches so a long run does not let the WAL grow
// to the high-water mark of the largest batch and stay there. Best-effort: a
// partial checkpoint under reader contention is harmless, so only a hard error is
// surfaced (the pragma's result row is discarded by Exec).
func (s *VaultStore) checkpointWAL(ctx context.Context) error {
	db, err := s.getDB(ctx)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("wal checkpoint: %w", err)
	}
	return nil
}

// OutdatedSessionUUIDs returns the UUIDs of sessions whose index_version is below
// maxVersion (indexed by an older indexer), newest first. Reindex walks these to
// rebuild their FTS from the stored raw_jsonl + sidecars. ctx cancels the query —
// this is the one potentially heavy read in the reindex path.
func (s *VaultStore) OutdatedSessionUUIDs(ctx context.Context, maxVersion int) ([]string, error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT uuid FROM vault_sessions WHERE index_version < ? ORDER BY end_time DESC`, maxVersion)
	if err != nil {
		return nil, fmt.Errorf("querying outdated sessions: %w", err)
	}
	defer rows.Close()

	uuids := make([]string, 0)
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, fmt.Errorf("scanning uuid: %w", err)
		}
		uuids = append(uuids, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating outdated sessions: %w", err)
	}
	return uuids, nil
}

// DeleteSession removes the exact UUID's archive and indexes in one transaction.
// When remember is true, the UUID and effective project also survive for
// suppression and forwarding. A missing archive returns false in either mode.
func (s *VaultStore) DeleteSession(ctx context.Context, uuid string, remember bool) (bool, error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return false, err
	}
	tx, err := sqliteutil.BeginImmediateContext(ctx, db, "vault_meta")
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	target := DeleteTarget{UUID: uuid}
	if remember {
		target.Project, err = deletionProject(ctx, tx, uuid)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	n, err := deleteArchiveGroup(ctx, tx, []DeleteTarget{target}, remember)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return n > 0, nil
}

// GetSession resolves a partial UUID (>= 8 chars) to a single session, including
// its raw_jsonl blob. Returns ErrSessionNotFound on no match and
// *AmbiguousUUIDError when more than one session matches.
func (s *VaultStore) GetSession(ctx context.Context, prefix string) (*Session, error) {
	pattern, err := sessionIDPrefixPattern(prefix)
	if err != nil {
		return nil, err
	}
	if _, err := s.getDB(ctx); err != nil {
		return nil, err
	}

	stmt := s.stmtLocked(func() *sql.Stmt { return s.stmtSessionsByPrefix })
	if stmt == nil {
		return nil, ErrStoreClosed
	}
	rows, err := stmt.QueryContext(ctx, pattern)
	if err != nil {
		return nil, fmt.Errorf("querying sessions: %w", err)
	}
	defer rows.Close()

	// Transcripts stay encoded until one session is selected: a damaged
	// candidate must not fail the lookup of another, and ambiguity needs only
	// metadata.
	var matches []Session
	blobs := map[string]storedBlob{}
	for rows.Next() {
		var sess Session
		var blob storedBlob
		if err := scanSessionMetaBlob(rows, &sess, &blob); err != nil {
			return nil, err
		}
		blobs[sess.UUID] = blob
		matches = append(matches, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating sessions: %w", err)
	}

	matches = preferExactSession(matches, prefix)
	switch len(matches) {
	case 0:
		return nil, ErrSessionNotFound
	case 1:
		sess := matches[0]
		raw, err := blobs[sess.UUID].decode(sess.UUID)
		if err != nil {
			return nil, err
		}
		sess.RawJSONL = raw
		return &sess, nil
	default:
		return nil, &AmbiguousUUIDError{Prefix: prefix, Candidates: matches}
	}
}

// GetFiles returns all stored sidecar files for a session, ordered by path.
func (s *VaultStore) GetFiles(ctx context.Context, sessionUUID string) ([]File, error) {
	if _, err := s.getDB(ctx); err != nil {
		return nil, err
	}
	stmt := s.stmtLocked(func() *sql.Stmt { return s.stmtFilesBySession })
	if stmt == nil {
		return nil, ErrStoreClosed
	}
	rows, err := stmt.QueryContext(ctx, sessionUUID)
	if err != nil {
		return nil, fmt.Errorf("querying files: %w", err)
	}
	defer rows.Close()

	files := make([]File, 0)
	for rows.Next() {
		var f File
		var encoding sql.NullString
		var raw []byte
		if err := rows.Scan(&f.RelativePath, &encoding, &raw); err != nil {
			return nil, fmt.Errorf("scanning file: %w", err)
		}
		decoded, err := decodeBlob(encoding.String, raw)
		if err != nil {
			return nil, fmt.Errorf("decoding file %q: %w", f.RelativePath, err)
		}
		f.RawContent = decoded
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating files: %w", err)
	}
	return files, nil
}

// ListSessions returns sessions in reverse-chronological order. Location is 1:1
// on the row, so this is a plain SELECT (no GROUP BY). --project is a substring
// match on the effective project (LIKE %...%), which no index can accelerate;
// a full scan over a single-user vault is cheap. The name predicate runs in Go over the resolved
// effective title (see ListOptions.Name), so with a name filter the SQL LIMIT
// must not pre-truncate the candidate rows — the limit applies after both
// predicates.
func (s *VaultStore) ListSessions(ctx context.Context, opts ListOptions) ([]Session, error) {
	if err := opts.ValidateChildMode(); err != nil {
		return nil, err
	}
	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}

	query := `SELECT ` + sessionMetaColumns + sessionMetaJoin
	var (
		where []string
		args  []any
	)
	if opts.Project != "" {
		predicate, pattern := effectiveProjectPredicate(opts.Project)
		where = append(where, predicate)
		args = append(args, pattern)
	}
	if opts.ChildrenOnly {
		where = append(where, `s.parent_uuid IS NOT NULL`)
	} else if !opts.IncludeChildren {
		where = append(where, `s.parent_uuid IS NULL`)
	}
	if opts.Platform != "" {
		where = append(where, `s.platform = ?`)
		args = append(args, string(opts.Platform))
	}
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, ` AND `)
	}
	query += ` ORDER BY s.end_time DESC, s.uuid ASC`
	if opts.Limit > 0 && opts.Name == "" {
		query += ` LIMIT ?`
		args = append(args, opts.Limit)
	}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing sessions: %w", err)
	}
	defer rows.Close()

	out := make([]Session, 0)
	for rows.Next() {
		var sess Session
		if err := scanSessionMeta(rows, &sess); err != nil {
			return nil, err
		}
		if opts.Name != "" && !ContainsFold(sess.EffectiveTitle(), opts.Name) {
			continue
		}
		out = append(out, sess)
		if opts.Limit > 0 && len(out) == opts.Limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating sessions: %w", err)
	}
	return out, nil
}

// Children returns the sessions whose parent_uuid is parentUUID (Codex sub-agent
// rollouts), in spawn order (start_time, then uuid as a stable tiebreaker).
// Metadata only — no blob. A session with no children yields an empty slice.
func (s *VaultStore) Children(ctx context.Context, parentUUID string) ([]Session, error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}
	return childMetadata(ctx, db, parentUUID)
}

func childMetadata(ctx context.Context, q ctxQueryer, parentUUID string) ([]Session, error) {
	return querySessionMetadata(ctx, q, "WHERE s.parent_uuid = ? ORDER BY s.start_time, s.uuid", parentUUID)
}

func querySessionMetadata(ctx context.Context, q ctxQueryer, clause string, args ...any) ([]Session, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+sessionMetaColumns+sessionMetaJoin+" "+clause, args...)
	if err != nil {
		return nil, fmt.Errorf("reading session metadata: %w", err)
	}
	defer rows.Close()

	out := make([]Session, 0)
	for rows.Next() {
		var sess Session
		if err := scanSessionMeta(rows, &sess); err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating session metadata: %w", err)
	}
	return out, nil
}

// SessionDigest returns the stored content_hash, total size_bytes, index_version
// and location hint (claude_project_dir — see Session.ClaudeProjectDir) for an
// exact UUID, used by the import pipeline's idempotency + reindex-gate check and
// by its Codex location policy (a same-hash rollout seen at a different relative
// path moves the hint). found is false (with a nil error) when the session is
// not yet archived.
func (s *VaultStore) SessionDigest(ctx context.Context, uuid string) (hash string, size int64, indexVersion int, claudeProjectDir string, found bool, err error) {
	digest, err := s.importDigest(ctx, uuid)
	return digest.hash, digest.size, digest.version, digest.hint, digest.found, err
}

type archiveDigest struct {
	hash, hint     string
	size           int64
	version        int
	found, deleted bool
}

// Classify admission against one snapshot after the candidate's files are read.
func (s *VaultStore) importDigest(ctx context.Context, uuid string) (archiveDigest, error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return archiveDigest{}, err
	}
	var d archiveDigest
	err = db.QueryRowContext(ctx, `SELECT s.uuid IS NOT NULL, COALESCE(s.content_hash,''),
		COALESCE(s.size_bytes,0), COALESCE(s.index_version,0), COALESCE(s.claude_project_dir,''),
		EXISTS(SELECT 1 FROM vault_session_deletions WHERE session_uuid = candidate.id)
		FROM (SELECT ? AS id) candidate LEFT JOIN vault_sessions s ON s.uuid = candidate.id`, uuid).
		Scan(&d.found, &d.hash, &d.size, &d.version, &d.hint, &d.deleted)
	if err != nil {
		return archiveDigest{}, fmt.Errorf("querying session digest: %w", err)
	}
	return d, nil
}

// UpdateLocationHint rewrites ONLY a session's location hint (claude_project_dir)
// in its own immediate transaction. It is the metadata-only update import's Codex
// location policy performs when a same-hash rollout reappears at a new relative
// path (Codex archive/unarchive is a move): no blob, hash, FTS, index_version or
// archived_at is touched, so it deliberately stays outside WriteBatch's two
// write shapes. Returns ErrSessionNotFound when uuid matches no row.
func (s *VaultStore) UpdateLocationHint(ctx context.Context, uuid, hint string) error {
	outcome, err := s.updateLocationHint(ctx, uuid, hint)
	if err == nil && outcome.reason != "" {
		return ErrSessionNotFound
	}
	return err
}

func (s *VaultStore) updateLocationHint(ctx context.Context, uuid, hint string) (writeOutcome, error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return writeOutcome{}, err
	}
	tx, err := sqliteutil.BeginImmediateContext(ctx, db, "vault_meta")
	if err != nil {
		return writeOutcome{}, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	deleted, err := sessionDeleted(ctx, tx, uuid)
	if err != nil || deleted {
		return writeOutcome{reason: reasonDeleted}, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE vault_sessions SET claude_project_dir = ? WHERE uuid = ?`, hint, uuid)
	if err != nil {
		return writeOutcome{}, fmt.Errorf("updating location hint: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		// Never conflate a driver error with "no such session".
		return writeOutcome{}, fmt.Errorf("updating location hint: rows affected: %w", err)
	}
	if n == 0 {
		return writeOutcome{reason: reasonDisappeared}, nil
	}
	return writeOutcome{}, tx.Commit()
}

// CodexLocationSizes returns claude_project_dir → size_bytes for every Codex row:
// the relative rollout path and its UNCOMPRESSED content size. The server sweep
// turns it into the discovery skip predicate (a plain rollout already archived at
// the same path with the same on-disk size is never opened; rollouts are
// append-only, so an unchanged size means unchanged content for sweep purposes).
func (s *VaultStore) CodexLocationSizes(ctx context.Context) (map[string]int64, error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT claude_project_dir, size_bytes FROM vault_sessions WHERE platform = ?`, string(PlatformCodex))
	if err != nil {
		return nil, fmt.Errorf("querying codex locations: %w", err)
	}
	defer rows.Close()

	out := make(map[string]int64)
	for rows.Next() {
		var rel string
		var size int64
		if err := rows.Scan(&rel, &size); err != nil {
			return nil, fmt.Errorf("scanning codex location: %w", err)
		}
		out[rel] = size
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating codex locations: %w", err)
	}
	return out, nil
}

// MachineSummary reports the total session count and how many were archived by
// machineID. The import pipeline uses it to warn before overwriting a vault.db
// that holds only other machines' sessions (total > 0 && matching == 0).
func (s *VaultStore) MachineSummary(ctx context.Context, machineID string) (total, matching int, err error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return 0, 0, err
	}
	err = db.QueryRowContext(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN machine_id = ? THEN 1 ELSE 0 END), 0)
		FROM vault_sessions`, machineID).Scan(&total, &matching)
	if err != nil {
		return 0, 0, fmt.Errorf("querying machine summary: %w", err)
	}
	return total, matching, nil
}

// Search runs a full-text query over vault_fts and joins back to session
// metadata. Plain keyword mode auto-quotes each token to neutralize FTS5
// operators; Raw passes the query through unchanged. Results carry subagent_id
// and line_index — the anchors a viewer uses to jump to the match.
func (s *VaultStore) Search(ctx context.Context, opts SearchOptions) ([]SearchResult, error) {
	predicate, projectArg, err := projectScopePredicate(opts.Project, opts.ProjectPath)
	if err != nil {
		return nil, err
	}
	match := opts.Query
	if !opts.Raw {
		match = autoQuoteFTS(opts.Query)
	}
	if strings.TrimSpace(match) == "" {
		return nil, nil
	}

	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}

	// Names and projects are metadata only: neither custom value participates
	// in MATCH. Project scope is applied before ranking and the result limit.
	query := `
		SELECT f.session_uuid, f.subagent_id, f.line_index, f.role,
		       snippet(vault_fts, 0, '[', ']', '…', 16),
		       s.title, n.custom_title, s.project_path, p.custom_project, s.end_time, s.platform, s.parent_uuid
		FROM vault_fts f
		JOIN vault_sessions s ON s.uuid = f.session_uuid
		LEFT JOIN vault_session_names n ON n.session_uuid = f.session_uuid
		LEFT JOIN vault_session_projects p ON p.session_uuid = s.uuid
		WHERE vault_fts MATCH ?`
	args := []any{match}

	if predicate != "" {
		query += " AND " + predicate
		args = append(args, projectArg)
	}
	if opts.Platform != "" {
		query += ` AND s.platform = ?`
		args = append(args, string(opts.Platform))
	}
	if opts.Role != "" {
		query += ` AND f.role = ?`
		args = append(args, opts.Role)
	}
	if !opts.After.IsZero() {
		query += ` AND s.end_time >= ?`
		args = append(args, writeTime(opts.After))
	}
	if !opts.Before.IsZero() {
		query += ` AND s.end_time <= ?`
		args = append(args, writeTime(opts.Before))
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	query += ` ORDER BY rank LIMIT ?`
	args = append(args, limit)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("searching: %w", err)
	}
	defer rows.Close()

	out := make([]SearchResult, 0)
	for rows.Next() {
		var r SearchResult
		var title, customTitle, customProject sql.NullString
		var endTime, parentUUID sql.NullString
		var platform string
		if err := rows.Scan(&r.SessionUUID, &r.SubagentID, &r.LineIndex, &r.Role,
			&r.Snippet, &title, &customTitle, &r.ProjectPath, &customProject, &endTime, &platform, &parentUUID); err != nil {
			return nil, fmt.Errorf("scanning search result: %w", err)
		}
		r.Title = effectiveSearchTitle(title, customTitle)
		r.CustomProject = nullStringPointer(customProject)
		r.Project = effectiveProject(r.ProjectPath, r.CustomProject)
		r.EndTime = parseTime(endTime)
		r.Platform = Platform(platform)
		r.ParentUUID = parentUUID.String
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating search results: %w", err)
	}
	return out, nil
}

// ProjectStat is the archived-session count for one project_path.
type ProjectStat struct {
	ProjectPath string
	Count       int
}

// EffectiveProjectStat is the archived-session count for one exact effective
// project value, which may be a custom label or an imported path.
type EffectiveProjectStat struct {
	Project string
	Count   int
}

// VaultStats aggregates vault-wide counts for `capy vault stats`. TotalBytes is
// the summed content size (vault_sessions.size_bytes), distinct from the on-disk
// DB file size, which the CLI adds separately via os.Stat. Oldest/Newest are the
// min start_time / max end_time across all sessions (zero when the vault is empty).
type VaultStats struct {
	Sessions   int
	TotalBytes int64
	Oldest     time.Time
	Newest     time.Time
	ByProject  []ProjectStat
	// ByEffectiveProject groups overrides and fallback paths without changing
	// the raw-path breakdown in ByProject. Case-distinct values stay separate.
	ByEffectiveProject []EffectiveProjectStat
	// IndexVersion is the indexer version this binary writes (currentIndexVersion);
	// OutdatedSessions counts archived rows still below it — i.e. how many a
	// `capy vault reindex` would rebuild. Surfaced so the version and any reindex
	// backlog are visible in `capy vault stats`.
	IndexVersion     int
	OutdatedSessions int
	// ByPlatform breaks the archive down per producing agent CLI (stored
	// platform value, ascending); Children counts rows with a parent_uuid —
	// the sub-agent sessions `list` hides by default.
	ByPlatform []PlatformStat
	Children   int
}

// PlatformStat is the archived-session count and summed content size for one
// platform value.
type PlatformStat struct {
	Platform Platform
	Sessions int
	Bytes    int64
}

// Stats returns the session count, summed content size, oldest/newest activity,
// raw/effective project and per-platform breakdowns, and the child-session count.
// start_time/end_time are stored as fixed-width RFC3339 UTC strings, so MIN/MAX
// over them is chronological.
func (s *VaultStore) Stats(ctx context.Context) (*VaultStats, error) {
	db, err := s.getDB(ctx)
	if err != nil {
		return nil, err
	}

	var st VaultStats
	st.IndexVersion = currentIndexVersion
	var oldest, newest sql.NullString
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(size_bytes), 0), MIN(start_time), MAX(end_time),
		        COALESCE(SUM(CASE WHEN index_version < ? THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN parent_uuid IS NOT NULL THEN 1 ELSE 0 END), 0)
		 FROM vault_sessions`, currentIndexVersion,
	).Scan(&st.Sessions, &st.TotalBytes, &oldest, &newest, &st.OutdatedSessions, &st.Children); err != nil {
		return nil, fmt.Errorf("querying vault stats: %w", err)
	}
	st.Oldest = parseTime(oldest)
	st.Newest = parseTime(newest)

	projects, err := db.QueryContext(ctx,
		`SELECT project_path, COUNT(*) FROM vault_sessions GROUP BY project_path ORDER BY COUNT(*) DESC, project_path`)
	if err != nil {
		return nil, fmt.Errorf("querying project stats: %w", err)
	}
	defer projects.Close()
	for projects.Next() {
		var p ProjectStat
		if err := projects.Scan(&p.ProjectPath, &p.Count); err != nil {
			return nil, fmt.Errorf("scanning project stat: %w", err)
		}
		st.ByProject = append(st.ByProject, p)
	}
	if err := projects.Err(); err != nil {
		return nil, fmt.Errorf("iterating project stats: %w", err)
	}

	groups, err := db.QueryContext(ctx,
		`SELECT `+effectiveProjectSQL+`, COUNT(*)
		 FROM vault_sessions s
		 LEFT JOIN vault_session_projects p ON p.session_uuid = s.uuid
		 GROUP BY `+effectiveProjectSQL+` ORDER BY COUNT(*) DESC, `+effectiveProjectSQL)
	if err != nil {
		return nil, fmt.Errorf("querying effective project stats: %w", err)
	}
	defer groups.Close()
	for groups.Next() {
		var p EffectiveProjectStat
		if err := groups.Scan(&p.Project, &p.Count); err != nil {
			return nil, fmt.Errorf("scanning effective project stat: %w", err)
		}
		st.ByEffectiveProject = append(st.ByEffectiveProject, p)
	}
	if err := groups.Err(); err != nil {
		return nil, fmt.Errorf("iterating effective project stats: %w", err)
	}

	platforms, err := db.QueryContext(ctx,
		`SELECT platform, COUNT(*), COALESCE(SUM(size_bytes), 0) FROM vault_sessions GROUP BY platform ORDER BY platform`)
	if err != nil {
		return nil, fmt.Errorf("querying platform stats: %w", err)
	}
	defer platforms.Close()
	for platforms.Next() {
		var p PlatformStat
		var platform string
		if err := platforms.Scan(&platform, &p.Sessions, &p.Bytes); err != nil {
			return nil, fmt.Errorf("scanning platform stat: %w", err)
		}
		p.Platform = Platform(platform)
		st.ByPlatform = append(st.ByPlatform, p)
	}
	if err := platforms.Err(); err != nil {
		return nil, fmt.Errorf("iterating platform stats: %w", err)
	}
	return &st, nil
}

// scanSessionMeta scans the sessionMetaColumns into sess (metadata only).
func scanSessionMeta(rows *sql.Rows, sess *Session) error {
	return scanSessionMetaBlob(rows, sess, nil)
}

// scanSessionMetaBlob scans the sessionMetaColumns into sess and, when blob is
// non-nil, the two trailing columns encoding and raw_jsonl without decoding
// them; such callers must SELECT `sessionMetaColumns, encoding, raw_jsonl` in
// that order. GetSession decodes only the session it selects (storedBlob.decode).
func scanSessionMetaBlob(rows *sql.Rows, sess *Session, blob *storedBlob) error {
	var title, gitBranch, archivedAt sql.NullString
	var startTime, endTime sql.NullString
	var customTitle, nameMachineID sql.NullString
	var renamedAtNS sql.NullInt64
	var customProject, projectMachineID sql.NullString
	var projectUpdatedAtNS sql.NullInt64
	var platform string
	var parentUUID sql.NullString
	dest := []any{
		&sess.UUID, &title, &startTime, &endTime, &sess.MessageCount, &sess.SizeBytes,
		&sess.ContentHash, &sess.MachineID, &sess.ClaudeProjectDir, &sess.ProjectPath,
		&gitBranch, &archivedAt, &sess.IndexVersion,
		&customTitle, &renamedAtNS, &nameMachineID,
		&platform, &parentUUID,
		&customProject, &projectUpdatedAtNS, &projectMachineID,
	}
	if blob != nil {
		dest = append(dest, &blob.encoding, &blob.data)
	}
	if err := rows.Scan(dest...); err != nil {
		return fmt.Errorf("scanning session: %w", err)
	}
	sess.Title = title.String
	sess.GitBranch = gitBranch.String
	sess.ArchivedAt = archivedAt.String
	sess.StartTime = parseTime(startTime)
	sess.EndTime = parseTime(endTime)
	// Stored verbatim, not re-validated: a read must surface a corrupted value
	// (so reindex/merge can warn on it) rather than fail the whole listing.
	sess.Platform = Platform(platform)
	sess.ParentUUID = parentUUID.String
	if renamedAtNS.Valid {
		sess.Name = &SessionName{
			CustomTitle: nullStringPointer(customTitle),
			RenamedAtNS: renamedAtNS.Int64,
			MachineID:   nameMachineID.String,
		}
	} else {
		sess.Name = nil
	}
	if projectUpdatedAtNS.Valid {
		sess.ProjectOverride = &SessionProject{
			CustomProject: nullStringPointer(customProject),
			UpdatedAtNS:   projectUpdatedAtNS.Int64,
			MachineID:     projectMachineID.String,
		}
	} else {
		sess.ProjectOverride = nil
	}
	return nil
}

// storedBlob is a session's raw_jsonl column as stored, before decoding.
type storedBlob struct {
	encoding sql.NullString
	data     []byte
}

func (b storedBlob) decode(uuid string) ([]byte, error) {
	decoded, err := decodeBlob(b.encoding.String, b.data)
	if err != nil {
		return nil, fmt.Errorf("decoding raw_jsonl for %s: %w", uuid, err)
	}
	return decoded, nil
}

// autoQuoteFTS wraps each whitespace-separated token in double quotes so FTS5
// treats them as literal terms (implicit AND), neutralizing operators like
// AND/OR/NEAR and column filters in user input.
func autoQuoteFTS(query string) string {
	fields := strings.Fields(query)
	if len(fields) == 0 {
		return ""
	}
	quoted := make([]string, len(fields))
	for i, f := range fields {
		quoted[i] = `"` + strings.ReplaceAll(f, `"`, `""`) + `"`
	}
	return strings.Join(quoted, " ")
}

// writeTime renders t as an RFC3339 UTC string for storage, or nil (SQL NULL)
// for the zero time.
func writeTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// parseTime parses a stored RFC3339 timestamp, returning the zero time on a
// NULL or unparseable value.
func parseTime(ns sql.NullString) time.Time {
	if !ns.Valid || ns.String == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, ns.String)
	if err != nil {
		return time.Time{}
	}
	return t
}

// nullString maps "" to SQL NULL so nullable columns (title, git_branch) store
// NULL rather than an empty string when absent.
func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullStringPointer(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

// effectiveSearchTitle resolves a search row's display title from the imported
// title and the left-joined custom_title, through the one vault-package
// resolver so precedence cannot drift. A NULL custom_title covers both "no name
// row" and a clear tombstone; either falls back to the imported title
// (custom_title is never empty by construction).
func effectiveSearchTitle(imported, custom sql.NullString) string {
	return effectiveTitle(imported.String, &SessionName{CustomTitle: nullStringPointer(custom)})
}
