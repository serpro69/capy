package config

// Config is the top-level configuration for capy.
type Config struct {
	Store    StoreConfig    `toml:"store"`
	Executor ExecutorConfig `toml:"executor"`
	Server   ServerConfig   `toml:"server"`
	Search   SearchConfig   `toml:"search"`
	Vault    VaultConfig    `toml:"vault"`
	Runs     RunsConfig     `toml:"runs"`
	Routing  RoutingConfig  `toml:"routing"`
}

// RoutingConfig describes output policy, independently of security permissions.
// The routine classifier is available before the Codex gate is installed.
type RoutingConfig struct {
	Routine RoutineRoutingConfig `toml:"routine"`
}

type RoutineRoutingConfig struct {
	Enabled     bool     `toml:"enabled"`
	NativeAllow []string `toml:"native_allow"`
}

// RunsConfig controls owner-local run capture. Retention maintenance, yielding,
// and lazy indexes are integrated by later routine-command-capture tasks.
type RunsConfig struct {
	WaitMS           int   `toml:"wait_ms"`
	MaxResponseBytes int   `toml:"max_response_bytes"`
	MaxActive        int   `toml:"max_active"`
	MaxPending       int   `toml:"max_pending"`
	TTLHours         int   `toml:"ttl_hours"`
	MaxRunBytes      int64 `toml:"max_run_bytes"`
	MaxRetainedBytes int64 `toml:"max_retained_bytes"`
}

// VaultConfig controls archive admission and recording of local deletions.
type VaultConfig struct {
	RememberDeletions bool  `toml:"remember_deletions"`
	MinSessionBytes   int64 `toml:"min_session_bytes"` // uncompressed transcript + sidecars; 0 disables
}

// StoreConfig controls the FTS5 knowledge base.
type StoreConfig struct {
	Path           string        `toml:"path"`
	KeyFile        string        `toml:"key_file"`         // literal passphrase file; relative to DBProjectDir
	TitleWeight    float64       `toml:"title_weight"`     // BM25 title weight (default 2.0)
	MaxSourceBytes int           `toml:"max_source_bytes"` // hard cap on total content per source (default 2 MB)
	Cleanup        CleanupConfig `toml:"cleanup"`
	Cache          CacheConfig   `toml:"cache"`

	// pathFromProject and keyFileFromProject record that the effective
	// nonempty Path or KeyFile came from a project file, which must stay inside
	// the database owner (see checkProjectStoreLocations).
	pathFromProject    bool
	keyFileFromProject bool
}

// CacheConfig controls fetch TTL caching.
type CacheConfig struct {
	FetchTTLHours int `toml:"fetch_ttl_hours"` // default: 24
}

// CleanupConfig controls cold-source pruning.
//
// EphemeralTTLHours sets the lifetime for ephemeral sources (command output,
// intent-search writes, batch buffers). Values < 1 are rejected at load time;
// 0 is not treated as "disabled" (there is no disabled mode) nor as "purge
// everything" (use `capy_cleanup purge_ephemeral=true` instead). Default 24.
// Longer values preserve more intra-session recall; shorter values reduce DB
// churn.
type CleanupConfig struct {
	ColdThresholdDays int  `toml:"cold_threshold_days"`
	EphemeralTTLHours int  `toml:"ephemeral_ttl_hours"`
	SessionTTLDays    int  `toml:"session_ttl_days"`
	AutoPrune         bool `toml:"auto_prune"`
}

// ExecutorConfig controls the polyglot executor.
type ExecutorConfig struct {
	Timeout        int `toml:"timeout"`          // seconds
	MaxOutputBytes int `toml:"max_output_bytes"` // legacy output cap; never discards stored run bytes
}

// ServerConfig controls the MCP server.
type ServerConfig struct {
	LogLevel string `toml:"log_level"`
}

// SearchConfig controls the capy_search budget shared by an MCP server.
type SearchConfig struct {
	WindowMS   int `toml:"window_ms"`
	TaperAfter int `toml:"taper_after"`
	BlockAfter int `toml:"block_after"`
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		Vault: VaultConfig{RememberDeletions: true},
		Store: StoreConfig{
			TitleWeight:    2.0,
			MaxSourceBytes: 2 * 1024 * 1024,
			Cleanup: CleanupConfig{
				ColdThresholdDays: 30,
				EphemeralTTLHours: 24,
				SessionTTLDays:    60,
				AutoPrune:         false,
			},
			Cache: CacheConfig{
				FetchTTLHours: 24,
			},
		},
		Executor: ExecutorConfig{
			Timeout:        300,
			MaxOutputBytes: 102400,
		},
		Server: ServerConfig{
			LogLevel: "info",
		},
		Search: SearchConfig{
			WindowMS:   60000,
			TaperAfter: 3,
			BlockAfter: 8,
		},
		Runs: RunsConfig{WaitMS: 25000, MaxResponseBytes: 8192, MaxActive: 4, MaxPending: 64,
			TTLHours: 24, MaxRunBytes: 64 << 20, MaxRetainedBytes: 512 << 20},
		Routing: RoutingConfig{Routine: RoutineRoutingConfig{Enabled: true}},
	}
}
