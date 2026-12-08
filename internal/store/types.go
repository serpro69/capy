package store

import (
	"time"

	"github.com/serpro69/capy/internal/retrieval"
)

// SourceKind classifies a source's lifecycle for search filtering and cleanup.
type SourceKind string

const (
	KindDurable   SourceKind = "durable"
	KindEphemeral SourceKind = "ephemeral"
	KindSession   SourceKind = "session"
)

// Valid reports whether k is a recognized source kind.
func (k SourceKind) Valid() bool {
	return k == KindDurable || k == KindEphemeral || k == KindSession
}

// Chunk represents a unit of indexed content.
type Chunk struct {
	Title       string
	Content     string
	HasCode     bool
	ContentType string // "code" or "prose"
}

// SearchOptions controls filtering for search queries.
type SearchOptions struct {
	Source          string       // partial match filter (LIKE '%source%')
	ContentType     string       // "code", "prose", or "" (no filter) — CLI/backend only, not in MCP schema
	SourceMatchMode string       // "like" (default) or "exact"
	MaxPerSource    int          // per-source result cap for diversification; 0 = default (2)
	IncludeKinds    []SourceKind // empty = default (durable + session); ignored when Source != ""
	FailOnError     bool         // return layer query/scan errors instead of best-effort results (CLI)
}

// SearchResult is a single result from a search query. It is an alias for the
// shared retrieval type, which lives in internal/retrieval so the knowledge
// store and the vault can share the search engine without an import cycle.
type SearchResult = retrieval.SearchResult

// SourceInfo describes an indexed source.
type SourceInfo struct {
	ID             int64
	Label          string
	ContentType    string
	ChunkCount     int
	CodeChunkCount int
	IndexedAt      time.Time
	LastAccessedAt time.Time
	AccessCount    int
	ContentHash    string
	Kind           SourceKind
	Tier           string  // "hot", "warm", "cold", "evictable"
	RetentionScore float64 // computed at query time from salience, decay, and access boost
	EvictionReason string  // "oversized", "ttl", or "manual" for eviction results
}

// StoreStats contains knowledge base statistics.
type StoreStats struct {
	SourceCount int
	ChunkCount  int
	VocabCount  int
	DBSizeBytes int64

	// Per-kind source counts.
	DurableSourceCount   int
	EphemeralSourceCount int

	// Durable retention tiers — renamed from Hot/Warm/Cold/EvictableCount
	// to reflect that retention scoring applies only to durable rows.
	DurableHotCount       int
	DurableWarmCount      int
	DurableColdCount      int
	DurableEvictableCount int

	// Ephemeral TTL buckets. fresh = indexed within TTL; stale = past TTL
	// and awaiting the next Cleanup() sweep.
	EphemeralFreshCount int
	EphemeralStaleCount int

	// Session TTL buckets (same semantics as ephemeral).
	SessionSourceCount int
	SessionFreshCount  int
	SessionStaleCount  int
}

// SourceMeta is lightweight metadata for a single source (used by TTL cache).
type SourceMeta struct {
	ID         int64
	Label      string
	ChunkCount int
	IndexedAt  time.Time
	Kind       SourceKind
	// Nil for content that has not been validated by a successful fetch.
	FetchValidatedAtMS *int64
}

// IndexResult is returned after indexing content.
type IndexResult struct {
	SourceID    int64
	Label       string
	TotalChunks int
	CodeChunks  int
	// RetainedChunks is the section count stored for SourceID by the
	// transaction that decided this result: the inserted count for new or
	// changed content, and the count already stored when AlreadyIndexed.
	// TotalChunks and CodeChunks keep their earlier meaning and stay zero on
	// ordinary deduplication.
	RetainedChunks int
	ContentType    string
	Kind           SourceKind
	AlreadyIndexed bool
}
