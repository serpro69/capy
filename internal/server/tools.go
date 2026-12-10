package server

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"github.com/serpro69/capy/internal/executor"
)

// registerTools registers all 12 capy MCP tools on the server.
func (s *Server) registerTools() {
	runtimes := s.executor.Runtimes()
	langList := formatRuntimeList(runtimes)

	s.mcpServer.AddTools(
		mcpserver.ServerTool{Tool: toolRuns(), Handler: s.handleRuns},
		mcpserver.ServerTool{
			Tool:    toolExecute(langList),
			Handler: s.handleExecute,
		},
		mcpserver.ServerTool{
			Tool:    toolExecuteFile(langList),
			Handler: s.handleExecuteFile,
		},
		mcpserver.ServerTool{
			Tool:    toolIndex(),
			Handler: s.handleIndex,
		},
		mcpserver.ServerTool{
			Tool:    toolSearch(),
			Handler: s.handleSearch,
		},
		mcpserver.ServerTool{
			Tool:    toolVaultSearch(),
			Handler: s.handleVaultSearch,
		},
		mcpserver.ServerTool{
			Tool:    toolVaultBrief(),
			Handler: s.handleVaultBrief,
		},
		mcpserver.ServerTool{
			Tool:    toolFetchAndIndex(),
			Handler: s.handleFetchAndIndex,
		},
		mcpserver.ServerTool{
			Tool:    toolBatchExecute(),
			Handler: s.handleBatchExecute,
		},
		mcpserver.ServerTool{
			Tool:    toolStats(),
			Handler: s.handleStats,
		},
		mcpserver.ServerTool{
			Tool:    toolDoctor(),
			Handler: s.handleDoctor,
		},
		mcpserver.ServerTool{
			Tool:    toolCleanup(),
			Handler: s.handleCleanup,
		},
	)
}

func formatRuntimeList(runtimes map[executor.Language]string) string {
	var langs []string
	for lang := range runtimes {
		langs = append(langs, string(lang))
	}
	slices.Sort(langs)
	return strings.Join(langs, ", ")
}

// ─── Tool annotations ──────────────────────────────────────────────────────
//
// These hints tell Claude Code how to classify each tool:
//   readOnly:    only reads data, no side effects
//   destructive: can delete or overwrite user data
//   idempotent:  same input always produces the same result
//   openWorld:   accesses external systems (network, processes)

func boolPtr(v bool) *bool { return &v }

var (
	// Tools that execute arbitrary user code — can modify files and access network.
	annotationExecute = mcp.ToolAnnotation{
		ReadOnlyHint:    boolPtr(false),
		DestructiveHint: boolPtr(true),
		IdempotentHint:  boolPtr(false),
		OpenWorldHint:   boolPtr(true),
	}
	// Read-only local queries — no side effects, no network.
	annotationReadOnly = mcp.ToolAnnotation{
		ReadOnlyHint:    boolPtr(true),
		DestructiveHint: boolPtr(false),
		IdempotentHint:  boolPtr(true),
		OpenWorldHint:   boolPtr(false),
	}
	// Writes to local SQLite only — not destructive, no network.
	annotationLocalWrite = mcp.ToolAnnotation{
		ReadOnlyHint:    boolPtr(false),
		DestructiveHint: boolPtr(false),
		IdempotentHint:  boolPtr(true),
		OpenWorldHint:   boolPtr(false),
	}
	// Fetches from network and writes to local SQLite.
	annotationFetch = mcp.ToolAnnotation{
		ReadOnlyHint:    boolPtr(false),
		DestructiveHint: boolPtr(false),
		IdempotentHint:  boolPtr(true),
		OpenWorldHint:   boolPtr(true),
	}
	// Deletes from local SQLite — destructive but no network.
	annotationCleanup = mcp.ToolAnnotation{
		ReadOnlyHint:    boolPtr(false),
		DestructiveHint: boolPtr(true),
		IdempotentHint:  boolPtr(false),
		OpenWorldHint:   boolPtr(false),
	}
)

// ─── Tool definitions ───────────────────────────────────────────────────────

func toolExecute(langList string) mcp.Tool {
	return mcp.NewTool("capy_execute",
		mcp.WithToolAnnotation(annotationExecute),
		mcp.WithDescription(fmt.Sprintf(
			"Execute code once and capture stdout/stderr in an encrypted owner-local run store. Available: [%s]. Returns bounded sanitized output, a run ID and status. Recover output with capy_runs read or search; raw=true explicitly requests unsanitized bytes. Do not repeat commands to recover output. Yielded/background runs remain captured and bound to this server's lifetime.",
			langList,
		)),
		mcp.WithString("language",
			mcp.Required(),
			mcp.Description("Runtime language"),
			mcp.Enum("javascript", "typescript", "python", "shell", "ruby", "go", "rust", "php", "perl", "r", "elixir"),
		),
		mcp.WithString("code",
			mcp.Required(),
			mcp.Description("Source code to execute. Use print/echo/console.log to output a summary to context."),
		),
		mcp.WithString("cwd",
			mcp.Description("Execution directory for this call. Omitted: selected project. Must be a nonempty existing directory; relative paths resolve from the project. Changes execution location only, not storage, credentials or policy."),
		),
		mcp.WithNumber("timeout",
			mcp.Description("Positive integer milliseconds; overrides executor.timeout (default 300 seconds). Execution deadline normally; initial response wait in legacy background mode."),
		),
		mcp.WithNumber("wait_ms", mcp.Min(0), mcp.Max(30000),
			mcp.Description("Response wait in milliseconds (default runs.wait_ms, 25000). Yielded runs remain owned and captured; poll capy_runs. Independent of execution timeout; incompatible with background.")),
		mcp.WithBoolean("background",
			mcp.Description("Legacy mode: timeout is the response wait, with no execution deadline. Capture continues until completion, explicit cancellation or owner shutdown; not a persistent daemon."),
		),
		mcp.WithString("intent",
			mcp.Description("Optional search intent, at most 512 UTF-8 bytes. Selects sanitized previews using bounded lazy indexing; capy_runs search resumes partial coverage. Run output never enters knowledge storage."),
		),
	)
}

func toolExecuteFile(langList string) mcp.Tool {
	return mcp.NewTool("capy_execute_file",
		mcp.WithToolAnnotation(annotationExecute),
		mcp.WithDescription(fmt.Sprintf(
			"Read a checked file into FILE_CONTENT inside the captured subprocess and execute once, capturing stdout/stderr in the encrypted owner-local run store. Returns bounded sanitized output, a run ID and status; recover with capy_runs read or search without repeating execution. Yielded runs remain captured and bound to this server's lifetime. Available: [%s]. Default to Read for the relevant content; use offset/limit to scope large files. Use this tool for a specific question when it avoids loading substantial irrelevant content. If you cannot specify what to extract, read the relevant content first. Do not perform extraction that merely duplicates a read you still need. To find tests related to X, search for candidates, then use Read on the relevant test blocks. Use this tool to count services with a flag enabled.",
			langList,
		)),
		mcp.WithString("path",
			mcp.Required(),
			mcp.Description("Absolute file path or relative to project root"),
		),
		mcp.WithString("language",
			mcp.Required(),
			mcp.Description("Runtime language"),
			mcp.Enum("javascript", "typescript", "python", "shell", "ruby", "go", "rust", "php", "perl", "r", "elixir"),
		),
		mcp.WithString("code",
			mcp.Required(),
			mcp.Description("Code to process FILE_CONTENT. Print summary via console.log/print/echo/IO.puts."),
		),
		mcp.WithString("cwd",
			mcp.Description("Execution directory for this call. Omitted: selected project. Must be a nonempty existing directory; relative paths resolve from the project. The input path, storage, credentials and policy remain anchored to the selected project."),
		),
		mcp.WithNumber("timeout",
			mcp.Description("Positive integer execution deadline in milliseconds; overrides executor.timeout (default 300 seconds). Independent of response wait."),
		),
		mcp.WithNumber("wait_ms", mcp.Min(0), mcp.Max(30000),
			mcp.Description("Response wait in milliseconds (default runs.wait_ms, 25000). Yielded runs remain owned and captured; poll capy_runs. Independent of execution timeout. Background mode is not supported."),
		),
		mcp.WithString("intent",
			mcp.Description("Optional search intent, at most 512 UTF-8 bytes. Selects sanitized previews using bounded lazy indexing; capy_runs search resumes partial coverage. Run output never enters knowledge storage."),
		),
	)
}

func toolIndex() mcp.Tool {
	return mcp.NewTool("capy_index",
		mcp.WithToolAnnotation(annotationLocalWrite),
		mcp.WithDescription("Index documentation or knowledge content into a searchable BM25 knowledge base. The full content does NOT stay in context — only a brief summary is returned. After indexing, use capy_search to retrieve specific sections on-demand."),
		mcp.WithString("content",
			mcp.Description("Raw text/markdown to index. Provide this OR path, not both."),
		),
		mcp.WithString("path",
			mcp.Description("File or directory path to index, relative to the selected project or absolute. Directories create one durable source per file, skip descendant symlinks by default, and report partial scans. Provide this OR content."),
		),
		mcp.WithString("source",
			mcp.Description("Label for content/files; directory prefix produces source:relative/path labels. Omit for absolute file-path labels. Reusing a prefix owns that namespace; removed files require explicit cleanup."),
		),
		mcp.WithNumber("max_depth",
			mcp.Description("Directory depth, root = 0 (integer 0–20, default 5). Limits produce successful incomplete scans."),
			mcp.Min(0), mcp.Max(20),
		),
		mcp.WithNumber("max_files",
			mcp.Description("Directory eligible file attempts (integer 1–1000, default 200). Also bounded to 20,000 entries and 32 MiB read per request."),
			mcp.Min(1), mcp.Max(1000),
		),
		mcp.WithArray("extensions",
			mcp.Description("Directory extensions, case-insensitive with optional leading dot. Empty/omitted: md, mdx, txt, json, yaml, yml, toml, ts, tsx, js, jsx, py, rs, go, sh. Nonempty replaces defaults."),
			mcp.Items(map[string]any{"type": "string"}),
		),
		mcp.WithArray("include",
			mcp.Description("Include whole root-relative POSIX paths using *, ? and **. Empty includes all otherwise eligible files; mandatory exclusions still apply."),
			mcp.Items(map[string]any{"type": "string"}),
		),
		mcp.WithArray("exclude",
			mcp.Description("Additional directory path exclusions using *, ? and **. Absolute paths, .., bracket/brace/negation syntax are invalid."),
			mcp.Items(map[string]any{"type": "string"}),
		),
		mcp.WithBoolean("respect_gitignore",
			mcp.Description("Apply the indexed root's Git ignores, including tracked files (default true). Git errors are visible. Nested repositories are always skipped."),
		),
		mcp.WithBoolean("follow_symlinks",
			mcp.Description("Follow descendant symlinks within the canonical directory root (default false). Aliases and targets must pass exclusions and Read policy; selection, labels and Git ignores use canonical targets. Cycles and duplicate targets are skipped; nested repositories remain excluded. Explicit root symlinks are accepted independently."),
		),
	)
}

func toolSearch() mcp.Tool {
	return mcp.NewTool("capy_search",
		mcp.WithToolAnnotation(annotationReadOnly),
		mcp.WithDescription("Search indexed knowledge AND archived session transcripts (the vault) in one call, rank-merged. Pass ALL search questions as queries array in ONE call. TIPS: 2-4 specific terms per query. Use 'source' to scope to a knowledge label. By default returns durable knowledge and past-session hits; ephemeral content (fetched web pages, historical command output) is excluded — pass include_kinds: [\"durable\",\"ephemeral\"] or an explicit source: filter to recover it. Vault session hits require CAPY_VAULT_KEY and are scoped to the current project — pass all_projects: true (or project: \"*\") to widen. All callers share this MCP server's search budget, configured by [search] window_ms/taper_after/block_after. Every valid response reports its effective limits and reset time. Replies are bounded and number query groups from 1 in input order; a passage this reply already showed (same stored location, window, passage text and attribution) appears as '↑ same passage as [n]', citing its numbered entry. If a reply stops early it names the first unfinished query — retry from that query, inclusive, with the same selectors and requested limit; numbering restarts and the retry searches current data. New captured command output is kept in run storage: recover it with capy_runs, not capy_search. To read one knowledge source in stored order instead of searching, pass sections_of with the Source ID from a knowledge hit or an index/fetch receipt: each page lists section titles, stored sizes and a preview of up to 500 bytes per section, and counts against the same shared budget."),
		mcp.WithArray("queries",
			mcp.Description("Array of search queries. Batch ALL questions in one call."),
			mcp.Items(map[string]any{"type": "string"}),
		),
		mcp.WithNumber("limit",
			mcp.Description("Requested positive integer results per query (default and maximum: 2); capped at 1 after the shared server budget tapers. With sections_of: sections per page, an integer from 1 to 8 (default 3); the shared budget serves at most 2 per page, then 1 after it tapers. The response reports the effective limit."),
		),
		mcp.WithString("sections_of",
			mcp.Description("List one stored knowledge source's sections in order instead of searching. Pass the source ID as a decimal string, for example \"42\", from a capy_index or capy_fetch_and_index receipt or a knowledge hit. Starts at the first section unless after_section is given. Accepts only after_section and limit; any keyword argument, even an empty one, is rejected. Reads stored content only. IDs and positions belong to this project's knowledge database, and the ID of a replaced or removed source stops working."),
		),
		mcp.WithString("after_section",
			mcp.Description("With sections_of: continue strictly after this position (p.<rowid> or t.<rowid>), copied unchanged from a knowledge hit or an earlier page. A hit's position says where to resume and may open an empty page; only a page's Next page line promises another section."),
		),
		mcp.WithString("source",
			mcp.Description("Filter to a specific indexed knowledge source (partial match). When set, kind filtering is bypassed and the session (vault) pass is skipped — caller's named source wins."),
		),
		mcp.WithArray("include_kinds",
			mcp.Description("Source kinds to include. Accepted values: \"durable\" (explicitly indexed reference content, protected from general cleanup), \"ephemeral\" (fetched web pages and command output indexed before run storage, swept by TTL), and \"session\" (past conversation transcripts; archived vault sessions require CAPY_VAULT_KEY). Default: [\"durable\", \"session\"]. Use [\"durable\",\"ephemeral\"] to recover fetched pages or historical command output (new captured output is in capy_runs), or [\"durable\",\"ephemeral\",\"session\"] to search everything."),
			mcp.Items(map[string]any{"type": "string", "enum": []string{"durable", "ephemeral", "session"}}),
		),
		mcp.WithString("project",
			mcp.Description("Match this literal substring against the session's effective project (custom label when set, otherwise imported path). Omitted or empty scopes by the current directory in the imported path, even after reassignment. Exact \"*\" is reserved for all projects; all_projects: true overrides any project selector. No effect on the knowledge pass (already per-project)."),
		),
		mcp.WithBoolean("all_projects",
			mcp.Description("Widen the session (vault) pass to every archived project instead of just the current one (default: false). When true, takes precedence over any `project` substring."),
		),
	)
}

func toolVaultSearch() mcp.Tool {
	return mcp.NewTool("capy_vault_search",
		mcp.WithToolAnnotation(annotationReadOnly),
		mcp.WithDescription("Search archived Claude Code and Codex session transcripts (the vault) using the same two-layer BM25+RRF engine as capy_search. Returns chunk-level snippets from past conversations across sessions, ranked by relevance, each anchored to a session UUID and the zero-based raw-JSONL line index where the chunk starts. Requires CAPY_VAULT_KEY (session archival is opt-in). Scoped to the current project by default — pass all_projects: true (or project: \"*\") to search every archived project. Best for recalling what was discussed, decided, or tried in earlier sessions. Replies are bounded and number query groups from 1 in input order; a passage this reply already showed (same stored location, window, passage text and attribution) appears as '↑ same passage as [n]', citing its numbered entry. If a reply stops early it names the first unfinished query — retry from that query, inclusive, with the same selectors and requested limit; numbering restarts and the retry searches current data. Does not use capy_search's shared search budget."),
		mcp.WithArray("queries",
			mcp.Description("Array of search queries. Batch ALL questions in one call. Every member must be a string; a malformed array is rejected, never partly used."),
			mcp.Items(map[string]any{"type": "string"}),
		),
		mcp.WithNumber("limit",
			mcp.Description("Results per query (default: 3, maximum: 10)"),
		),
		mcp.WithString("project",
			mcp.Description("Match this literal substring against the effective project (custom label when set, otherwise imported path). Omitted or empty scopes by the current directory in the imported path, even after reassignment. Exact \"*\" is reserved for all projects; all_projects: true overrides any project selector."),
		),
		mcp.WithBoolean("all_projects",
			mcp.Description("Search across every archived project instead of just the current one (default: false)."),
		),
		mcp.WithString("after",
			mcp.Description("Only sessions ending on or after this date (YYYY-MM-DD or RFC3339)."),
		),
		mcp.WithString("before",
			mcp.Description("Only sessions ending on or before this date (YYYY-MM-DD or RFC3339)."),
		),
	)
}

func toolFetchAndIndex() mcp.Tool {
	return mcp.NewTool("capy_fetch_and_index",
		mcp.WithToolAnnotation(annotationFetch),
		mcp.WithDescription("Fetches URL content, converts HTML to markdown, indexes as ephemeral (default 24h retention, excluded from default search), and returns a ~3KB preview. Best for large web artifacts where you need extracted facts or follow-up searchable context. DO NOT use for git platform issues/PRs/MRs you need to comprehend fully — use platform CLI (e.g., gh issue view / gh pr view) or WebSearch instead. Use source: filter or include_kinds for follow-up search. Pass kind: 'durable' for reference docs you want to persist across sessions. Optional ttl sets fetch freshness in milliseconds, independently of retention. Content-type aware: HTML→markdown, JSON→chunked by key paths, text→indexed directly."),
		mcp.WithString("url",
			mcp.Description("The URL to fetch and index. Provide this (single-URL mode) OR requests (batch mode)."),
		),
		mcp.WithString("source",
			mcp.Description("Label for the indexed content"),
		),
		mcp.WithArray("requests",
			mcp.Description("Batch mode: array of {url, source?} objects fetched concurrently and indexed together. Alternative to url+source — use with concurrency for I/O-bound multi-source research. Each result's preview is capped at 384 chars."),
			mcp.Items(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url":    map[string]any{"type": "string", "description": "URL to fetch and index"},
					"source": map[string]any{"type": "string", "description": "Label for the indexed content"},
				},
				"required": []any{"url"},
			}),
		),
		mcp.WithNumber("concurrency",
			mcp.Description("Batch mode only: parallel fetch workers (1-8). Default 1 = serial. Use 4-8 for I/O-bound multi-URL fetches."),
			mcp.Min(1),
			mcp.Max(8),
		),
		mcp.WithBoolean("force",
			mcp.Description("Skip cache and re-fetch regardless of ttl, even if content was recently validated. Applies to all URLs in batch mode."),
		),
		mcp.WithNumber("ttl",
			mcp.Description("Fetch freshness in integer milliseconds (decimal integer strings also accepted). Omitted uses store.cache.fetch_ttl_hours; 0 bypasses cache. Applies to every URL in a batch. Does not change source retention."),
			mcp.Min(0),
			mcp.Max(float64(maxFetchTTLMS)),
			mcp.MultipleOf(1),
		),
		mcp.WithString("kind",
			mcp.Description("Source kind for indexed content: 'ephemeral' (default, configurable retention TTL, excluded from default search) or 'durable' (protected from general cleanup, included in default search). Use 'durable' for reference docs you want to persist across sessions. Applies to all URLs in batch mode; ttl does not change retention."),
			mcp.Enum("durable", "ephemeral"),
		),
	)
}

func toolBatchExecute() mcp.Tool {
	return mcp.NewTool("capy_batch_execute",
		mcp.WithToolAnnotation(annotationExecute),
		mcp.WithDescription("Execute commands once with complete encrypted run capture and bounded batch status. Serial and parallel children share owner capacity; recover every child and its output with capy_runs. Optional queries search sanitized run output; global scope adds separately labelled knowledge results."),
		mcp.WithArray("commands",
			mcp.Required(),
			mcp.Description("Commands to execute as a batch. Each command object has: label (section header), command (shell command to execute)."),
			mcp.Items(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"label":   map[string]any{"type": "string", "description": "Section header for this command's output"},
					"command": map[string]any{"type": "string", "description": "Shell command to execute"},
				},
				"required": []any{"label", "command"},
			}),
		),
		mcp.WithArray("queries",
			mcp.Description("Optional 1–8 queries of at most 512 UTF-8 bytes. Serial capture is eager; indexing is lazy and only requested by queries. Omit or use [] for capture only."),
			mcp.Items(map[string]any{"type": "string"}),
		),
		mcp.WithString("query_scope",
			mcp.Enum("batch", "global"),
			mcp.Description("batch searches this batch only; global adds durable and ephemeral knowledge, separately labelled. Recovery searches current retained data."),
		),
		mcp.WithNumber("timeout",
			mcp.Description("Positive milliseconds (configured executor.timeout; default 300000). Serial: common admission deadline. Parallel: full deadline per dispatched child; pending dispatch stops at admission plus timeout."),
		),
		mcp.WithNumber("wait_ms", mcp.Min(0), mcp.Max(30000), mcp.Description("Response wait, independent of deadline; default runs.wait_ms (25000). Recover yielded batches with capy_runs.")),
		mcp.WithString("cwd",
			mcp.Description("One execution directory for the entire batch, including parallel workers. Omitted: selected project. Must be a nonempty existing directory; relative paths resolve from the project. Changes execution location only, not storage, credentials or policy."),
		),
		mcp.WithNumber("concurrency",
			mcp.Description("Parallel workers (1-8). Default 1 = serial. Use 4-8 for I/O-bound batches (network, git). Use 1 for CPU-bound (build, test) or stateful commands (ports, locks)."),
			mcp.Min(1),
			mcp.Max(8),
		),
	)
}

func toolStats() mcp.Tool {
	return mcp.NewTool("capy_stats",
		mcp.WithToolAnnotation(annotationReadOnly),
		mcp.WithDescription("Returns context consumption statistics for the current session. Shows total bytes returned to context, breakdown by tool, call counts, estimated token usage, and context savings ratio."),
	)
}

func toolDoctor() mcp.Tool {
	return mcp.NewTool("capy_doctor",
		mcp.WithToolAnnotation(annotationReadOnly),
		mcp.WithDescription("Run diagnostics on capy installation. Checks version, available runtimes, FTS5, config, knowledge base status, hook registration, and MCP registration."),
	)
}

func toolCleanup() mcp.Tool {
	return mcp.NewTool("capy_cleanup",
		mcp.WithToolAnnotation(annotationCleanup),
		mcp.WithDescription("Clean up evictable knowledge base entries. Default cleanup removes expired or oversized ephemeral and legacy session sources. Durable sources require an exact label or a full reset. Set purge_ephemeral=true or purge_session=true for kind-specific purges, source=<label> to evict a specific source, or purge_all=true for a full project-scope reset. Set optimize=true to reclaim FTS5 tombstone bloat (rebuild FTS indexes + VACUUM) — alone it runs immediately regardless of dry_run; combined with an eviction it runs after the eviction (skipped on dry runs). Mirrors `capy cleanup --optimize`."),
		mcp.WithBoolean("dry_run",
			mcp.Description("Preview what would be removed without deleting (default: true)"),
		),
		mcp.WithString("source",
			mcp.Description("Evict a specific source by exact label, regardless of retention score or TTL"),
		),
		mcp.WithBoolean("purge_ephemeral",
			mcp.Description("When true, only evict ephemeral sources past the TTL window; durable and session sources are untouched (default: false)"),
		),
		mcp.WithBoolean("purge_session",
			mcp.Description("When true, only evict session sources past the TTL window; durable and ephemeral sources are untouched (default: false)"),
		),
		mcp.WithBoolean("purge_all",
			mcp.Description("When true, remove ALL knowledge base entries (sources, chunks, vocabulary) and reset session stats — a full project-scope reset. Cannot be combined with source, purge_ephemeral, or purge_session (default: false)"),
		),
		mcp.WithBoolean("optimize",
			mcp.Description("When true, rebuild the FTS5 indexes and VACUUM to reclaim tombstone bloat that vacuum alone cannot (ADR-029). Runs standalone when no eviction is requested (ignores dry_run), otherwise after a non-dry-run eviction. Supersedes vacuum (default: false)"),
		),
		mcp.WithBoolean("vacuum",
			mcp.Description("When true, run VACUUM to reclaim freelist pages. Runs standalone when no eviction is requested (ignores dry_run), otherwise after a non-dry-run eviction. Use optimize instead for FTS bloat (default: false)"),
		),
	)
}
