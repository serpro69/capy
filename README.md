<div align="center">
  <img width="340" height="340" alt="capy logo" src="docs/assets/capy_logo_no_text.svg" />
</div>

# capy

**C**ontext-**A**ware **P**rompting ...or "**Y**et another solution to LLM context problem"

[![GitHub stars](https://img.shields.io/github/stars/serpro69/capy?style=for-the-badge&color=yellow)](https://github.com/serpro69/capy/stargazers) [![GitHub forks](https://img.shields.io/github/forks/serpro69/capy?style=for-the-badge&color=blue)](https://github.com/serpro69/capy/network/members) [![Last commit](https://img.shields.io/github/last-commit/serpro69/capy?style=for-the-badge&color=green)](https://github.com/serpro69/capy/commits) [![License: ELv2](https://img.shields.io/badge/License-ELv2-blue.svg?style=for-the-badge)](LICENSE.md)

capy helps coding agents work with large outputs without filling their context window. It is a local MCP server with integrations for Claude Code and Codex CLI, distributed as a Go binary.

- **Extract what matters.** Process logs, API responses, web pages, and large files in subprocesses; return summaries or search results to the agent.
- **Keep knowledge across sessions.** Index project documentation and notes, then retrieve relevant passages on demand.
- **Archive conversations.** Search, browse, and restore Claude Code and Codex sessions from an encrypted session vault.

Storage and search run locally, with mandatory database encryption and no telemetry, account, or hosted service. Fetches and submitted code can make network requests; results returned to your agent follow that agent's data policies.

## Contents

<!--toc:start-->
- [Quick Start](#quick-start)
- [Everyday Use](#everyday-use)
- [MCP Tools](#mcp-tools)
- [Session Vault](#session-vault)
- [Configuration](#configuration)
- [Encryption](#encryption)
- [Hooks and Permissions](#hooks-and-permissions)
- [Troubleshooting](#troubleshooting)
- [CLI Commands](#cli-commands)
- [Benchmarks](#benchmarks)
- [Contributing](#contributing)
- [Acknowledgements](#acknowledgements)
- [License](#license)
<!--toc:end-->

## Quick Start

### Install

**Homebrew** (macOS/Linux):

```bash
brew install serpro69/tap/capy
```

**Shell script** (Unix):

```bash
curl -sSfL https://raw.githubusercontent.com/serpro69/capy/master/install.sh | sh
```

Or [build from source](CONTRIBUTING.md#clone-and-build) with Go 1.27.2+ and a C compiler. Put the resulting `capy` binary on your `PATH`.

### Set an encryption key

The knowledge database requires a passphrase. For a **new database**, generate and save one:

```bash
export CAPY_DB_KEY=$(openssl rand -base64 48)
echo "export CAPY_DB_KEY='$CAPY_DB_KEY'" >> ~/.zshrc  # or ~/.bashrc
```

Keep this key: reuse it for an existing database instead of generating another. Generated passphrases of at least 32 characters are recommended. Start your agent from an environment that has the key. For separate project keys, use a [private credential file](#project-credentials).

### Setup (Claude Code)

Run from your project root:

```bash
capy setup --platform claude-code
capy doctor
```

Setup registers the MCP server and hooks, and adds routing instructions for the agent. Use `--local` to put Claude hooks in `.claude/settings.local.json`; otherwise setup offers the shared `.claude/settings.json` target. Restart Claude Code to load the configuration.

### Setup (Codex CLI)

Run from your project root with `capy` on your `PATH`:

```bash
capy setup --platform codex
capy doctor
```

Trust the project in Codex, then review and trust the generated definitions in `/hooks`. These are separate steps; setup does not change trust or enable explicitly disabled hooks. Restart Codex after changing its environment or installed configuration, and review changed hook definitions again.

Commit `.codex/hooks.json`, `.codex/config.toml`, and `.codex/capy-owner` together. The owner marker is an installation ID, not a secret; setup preserves it and existing external hooks. Every collaborator who enables these hooks needs a compatible capy on their own `PATH`. If you use `--binary`, it must identify that same executable.

Live integration has been checked with **Codex CLI 0.162.1 on Linux**. Other versions, operating systems, Codex surfaces, and automatic hook discovery outside Git projects remain unverified. Doctor checks configuration on disk, not trust or actual hook delivery. See [Codex hook recovery](#codex-hook-recovery) if calls are blocked by an installation failure.

Omit `--platform` to configure **both** platforms. The `--local` and `--project` flags select the Claude settings file only.

## Everyday Use

Once setup is active, use your agent normally. The routing instructions help it choose capy for large-output extraction. You can also ask explicitly:

> Use capy to find the most frequent errors in the application log, then show the relevant examples.

The agent can process the log with `capy_execute_file` and return only the counts and matching lines. For several commands, `capy_batch_execute` captures their output and optionally searches it in one call.

Use native tools when the agent needs the full content: reading a file before editing, reviewing a Git diff, or understanding a short issue description. capy is most useful when you need specific facts from a large body of data.

### Save and search project knowledge

You can use the same knowledge database from your terminal:

```bash
capy index docs --source project-docs --include '**/*.md'
capy search connection pooling
capy search timeout --source 'project-docs:' --limit 10
```

Indexing creates durable sources, one per file. Reusing a source label updates that source; it does not append another note. Give unrelated notes distinct labels. Directory scans respect Git ignores, skip common credential/build paths, and report incomplete scans. Removed or excluded files remain indexed until explicitly cleaned up.

Search results and single-file index receipts print a source ID. `capy search --sections-of <id>` lists that source's sections in stored order, and a result's `--after-section` position continues with the section after the one it found. The agent's `capy_search` accepts the same request as `sections_of` and `after_section`; see [browsing a source by section](docs/reference/tools.md#browse-a-source-by-section).

Terminal `capy search` searches knowledge only. Use `capy vault search` for conversations, or the agent's `capy_search` tool for both. File refresh is bounded, so results can still contain cached content; see the [indexing and search reference](docs/reference/tools.md#file-and-directory-indexing) for filters, limits, and partial scans.

## MCP Tools

Your agent receives the argument schemas when it connects. The twelve tools are:

| Tool | Purpose |
| --- | --- |
| `capy_execute` | Execute once with encrypted run capture and bounded output; optional `intent` selects relevant excerpts. |
| `capy_execute_file` | Process a file through `FILE_CONTENT` without putting the raw file in context. |
| `capy_batch_execute` | Capture several shell commands and optionally search their retained output. |
| `capy_runs` | Recover run/batch status, list, read or search output, and cancel work owned by this server. |
| `capy_index` | Save text, a file, or a directory as durable knowledge. |
| `capy_search` | Search project knowledge and archived conversations together, or list one stored source's sections in order. |
| `capy_vault_search` | Search archived conversations only, with project and date filters. |
| `capy_vault_brief` | Show one archived conversation's opening request and latest indexed exchange. |
| `capy_fetch_and_index` | Fetch a URL and index its content for extraction and follow-up searches. |
| `capy_stats` | Show context savings and usage statistics. |
| `capy_doctor` | Check the running server's configuration and available capabilities. |
| `capy_cleanup` | Preview or remove knowledge entries and reclaim storage. |

Both search tools return bounded replies with numbered query groups. A passage repeated from the same stored location and window, with the same text and attribution, cites its earlier entry. An interrupted batch names the query to retry from; see [keyword search replies](docs/reference/tools.md#keyword-search-replies).

Execution supports JavaScript, TypeScript, Python, Shell, Ruby, Go, Rust, PHP, Perl, R, and Elixir, using runtimes installed on your machine. Commands run from the selected project by default; optional `cwd` changes the execution directory for that call. It does not change the database, credentials, or the base for an `execute_file` input path.

Execution output is captured in a separate encrypted run store and bounded responses apply with or without `intent`. Run indexing is lazy on search, intent, or batch queries. Use `capy_runs` or `capy runs` to recover retained output instead of repeating execution; new execution logs are not knowledge sources. See the [execution contracts](docs/feat/done/routine-command-capture/contracts.md) for response, retention and recovery limits.

From a terminal, use `capy execute --code 'go test -tags fts5 ./...' --json`,
then `capy runs list --json` and `capy runs read --run-id <returned-id> --json`.
The CLI stays attached; MCP can yield with `wait_ms` while capture continues.
The [run operations guide](docs/reference/runs.md) covers pagination, batches,
cancellation, quotas, owner selection and rotation. Captured execution supports
Linux and macOS 26–27 on Apple Silicon with CGO. Darwin reports bounded cleanup
observations; escaped or racing descendants may survive. Doctor separates
host/build capability from storage health and hook activation. See the guide's
schema-upgrade and explicit-discard rollback procedures before mixing versions.

### Finding earlier results

| Content | Retention | Included in default `capy_search`? |
| --- | --- | --- |
| Indexed notes and files (`durable`) | Protected from general cleanup while durable | Yes |
| Captured command output (run store) | 24 hours by default; completed logs may be evicted earlier | No; use `capy_runs` / `capy runs` |
| Fetched pages and legacy command sources (`ephemeral`) | 24 hours by default | No |
| Archived conversations (`session`) | Kept until explicitly deleted from the vault | Yes, with `CAPY_VAULT_KEY` |

To recover fetched pages or legacy command sources, use `include_kinds: ["durable", "ephemeral"]` or a `source` filter. Source filters match literal label substrings, include matching ephemeral knowledge, and skip vault search. New captured output is addressed by run/batch ID. Fetch reference material with `kind: "durable"` when it should persist across sessions.

MCP session searches default to the current project. Use `all_projects: true` or `project: "*"` to widen them. An explicit `project` matches a custom session project label, falling back to its imported path. Default scoping still uses the imported path: naming a worktree session does not associate it with a different checkout. These selectors affect sessions only.

Fetches reuse cached content for 24 hours by default. Use `force: true` or `ttl: 0` to fetch again; `ttl` is in milliseconds and controls freshness, separately from retention. Git issue/PR/MR URLs receive guidance to use the platform CLI, which is better suited to reading those discussions in full.

## Session Vault

<img width="1690" height="896" alt="capy session vault terminal UI" src="https://github.com/user-attachments/assets/c588e8a0-86d0-44bb-ab9d-c7cb1f7ab74e" />

The vault is an encrypted archive of Claude Code and Codex conversations across projects. It preserves transcripts and available sidecar files so you can search or restore them after the original files are deleted. You can use it independently of the MCP server.

### Setup and import

The vault requires its own key, separate from the knowledge key. For a **new vault**:

```bash
export CAPY_VAULT_KEY=$(openssl rand -base64 48)
echo "export CAPY_VAULT_KEY='$CAPY_VAULT_KEY'" >> ~/.zshrc  # or ~/.bashrc
```

Keep and reuse that key for the existing vault, then import and browse:

```bash
capy vault import
capy vault list --tui
capy vault search "rate limiter"
capy vault brief 3f8a1c2b
capy vault show 3f8a1c2b
```

`brief` shows the session's opening request and its latest indexed exchange in at most 4,096 bytes; `show` prints the full transcript. The index can lag a live session. See the [session brief](docs/reference/vault.md#session-brief).

Import scans the platform roots present on disk, honoring `CLAUDE_CONFIG_DIR` and `CODEX_HOME`. Use `--dry-run` to preview, `--platform claude-code` or `--platform codex` to restrict it, and `--source <path>` to select another directory or a single transcript. Naming a file bypasses the configured minimum size. Repeated imports skip unchanged sessions, update grown ones, and keep the larger archive when the local transcript is smaller.

With `CAPY_VAULT_KEY` in its launch environment, the MCP server also archives the current project's sessions at startup. Set `CAPY_VAULT_SWEEP_ALL=1` to scan all projects on startup. **Run `capy vault import` periodically** to capture sessions from projects you do not reopen; files deleted before import cannot be recovered by capy.

The default location is `~/.local/share/capy/vault.db` (under `XDG_DATA_HOME` when set). Override it with `CAPY_VAULT_PATH` or `capy vault --path <vault.db>`.

**Archives are verbatim.** Search snippets have recognized secrets redacted, but stored transcripts retain them, and restore writes plaintext files. The vault has no automatic expiry.

`capy vault delete <id> [<id> ...]` previews the selected archives and deletes them together after one confirmation. By default capy remembers each full UUID and effective project. The original files stay on disk. Imports and startup sweeps exclude those UUIDs, and merging this vault into another can delete its copies. **Capy cannot undo a remembered deletion.** For a one-time local removal, set `vault.remember_deletions = false` before deleting. Existing and incoming deletions still apply. [Vault deletion and merge examples](docs/reference/vault.md#delete-a-session)

### Browse and find

Add `--tui` to `vault list`, `search`, or `show` for interactive browsing. Project and platform filters remain active inside the UI.

| Key | Action |
| --- | --- |
| `f` in the list | Filter by title, project, or UUID. |
| `m` / `a` / `A` in the list | Toggle the highlighted mark, mark all matches across pages, or clear all marks. |
| `x` in the list | Review marked sessions. Before confirming with `y`, use `d` to toggle descendants or Escape to cancel. |
| `?` in the viewer | Show every key that works in the current view. |
| `t` / `d` / `p` in the viewer | Show or hide tool activity (off, grouped, full), edits and progress notes. |
| `o`, `{` / `}` in the viewer | List the prompts, or go to the previous or next one. |
| `(` / `)` in the viewer | Go to the previous or next edit. |
| `]` / `[`, then `enter` in the viewer | Select and open an edit, a subagent, a tool group or a long tool result. |
| `h` / `l` in the viewer | Move wide code and tables sideways. |
| `/` in the viewer | Find exact, case-sensitive text; `n` / `N` move between matches. |
| `ctrl+f` in the viewer | Find a line with fuzzy matching. |
| `v` | Inspect the archived raw JSONL. |
| `e` (`ctrl+e` in search) | Rename a session. |
| `ctrl+g` | Change its project label. |
| `m` in the viewer | Switch between rendered Markdown and its plain source. |
| `c` in the viewer | Copy the message, call, result or edit at the top of the window. |
| `r` / `R` | Restore / resume a session. |
| `esc` / `q` outside query editing | Esc clears active find before going back; `q` goes back immediately. |

A transcript opens on the conversation, with user and assistant messages rendered as Markdown. Tool calls, their results and system messages are hidden until you ask for them. Viewer search finds hidden and collapsed text too, but not unopened child sessions. See [Read a conversation](docs/reference/vault.md#read-a-conversation) for the viewer, and the rest of the vault reference for filters, exports and environment variables.

#### Codex edits and executable inputs

Codex patches appear as expandable file-change groups with paths, counts, and diffs. Failed, declined, incomplete, and unconfirmed changes are labelled accordingly; archived evidence does not verify the current filesystem. Long executable inputs also collapse into markers, which `t` shows. They can be read or searched without executing them. Existing archives gain this presentation when reopened, without reimport or reindexing. See the [marker reference](docs/reference/vault.md#codex-edit-and-input-markers) for exact labels and their meaning.

### Restore and resume

Lookups accept an unambiguous session UUID prefix of at least eight characters; use the longer displayed ID if a prefix is ambiguous. A complete session ID of at least eight characters always selects that session.

```bash
capy vault restore 3f8a1c2b
capy vault restore 3f8a1c2b --output /path/to/export
capy vault resume 3f8a1c2b
```

Restore writes the transcript and preserved sidecars to the platform's session directory, or to `--output`. Existing files require overwrite confirmation. `resume` restores and launches Claude Code; `--dir` overrides its working directory. A session whose stored ID or location would write outside its own place is refused; this can only come from a merged vault file.

For **Codex**, run `capy vault restore <id>`, then `codex resume <full-uuid>` yourself. Automatic resume is not supported. Codex child sessions are archived separately. Use `--include-children` to browse all sessions or `--children-only` to browse just children (`s` and `S` in the TUI). Deleting a parent keeps its children by default. Add `--with-descendants` to include them in the deletion preview. Codex revert variants are skipped with a warning.

### Names and project labels

```bash
capy vault rename 3f8a1c2b "Rate limiter investigation"
capy vault project 3f8a1c2b "capy"
capy vault list --name "rate limiter"
capy vault search "timeout" --project "capy"
```

Names and labels change vault metadata, leaving transcripts and restore locations intact. Use `rename <id> --clear` or `project <id> --clear` to reveal the imported title or path again. Names are independent of names in the original agent, and transcript search does not search words found only in a name or label.

### Maintenance and cross-machine sync

Use `capy vault stats` to inspect size and indexing status. After an upgrade, run `capy vault reindex` if doctor or stats reports a backlog; it rebuilds search from archived content.

To combine machines' archives, checkpoint the source with `capy vault checkpoint`, copy it to a **separate writable file** on the destination machine, then merge:

```bash
capy vault merge --from /path/to/copied-vault.db --dry-run
capy vault merge --from /path/to/copied-vault.db
```

If the source uses a different passphrase, provide it through `CAPY_VAULT_MERGE_KEY`. Review the preview for archives that will be removed and deletion records that will be carried forward. For live UUIDs without a deletion record, merge adds missing sessions, keeps the larger transcript on overlap, and reconciles names and project labels independently using the latest edit or clear. Replacing the destination `vault.db` directly would lose archives found only there.

Before recording or merging the first deletion, stop all writers attached to shared vaults, upgrade capy on every participating machine, and restart the writers with the upgraded binary. Codex archives require reader version 3. The first locally recorded or received deletion raises the vault's reader requirement to 4. Older capy versions that check this requirement will then refuse to open the vault.

For key rotation, stop MCP and other processes using the vault, set `CAPY_VAULT_KEY` to the new passphrase, then run `capy vault rekey` and enter the old one when prompted. Persist the new key before restarting. The backup remains readable with the old key; `--remove-backup` deletes it after verification but does not guarantee secure erasure. `capy vault compact` can reclaim space from older uncompressed archives; stop MCP before running it.

## Configuration

Configuration is optional. Settings merge in this order, with later files taking precedence:

1. `~/.config/capy/config.toml` (under `XDG_CONFIG_HOME` when set)
2. `.capy/config.toml`
3. `.capy.toml`

Common settings, shown with defaults:

```toml
[store]
# path = ".capy/knowledge.db"  # optional override
# key_file = ".capy/db.key"   # optional private passphrase file
max_source_bytes = 2097152   # 2 MiB per source

[store.cleanup]
ephemeral_ttl_hours = 24

[store.cache]
fetch_ttl_hours = 24

[executor]
timeout = 300               # seconds; explicit execution timeout overrides it
max_output_bytes = 102400    # deprecated preview limit, not a capture limit

[runs]
wait_ms = 25000             # MCP response wait, not execution deadline
max_response_bytes = 8192   # complete serialized result
max_active = 4              # per owner, shared by standalone and batch children
max_pending = 64            # per owner, batch children
ttl_hours = 24
max_run_bytes = 67108864
max_retained_bytes = 536870912

[routing.routine]
enabled = true              # Codex-only mandatory routine capture
native_allow = []           # explicit Bash(pattern) output-policy exceptions

[search]
window_ms = 60000
taper_after = 3
block_after = 8

[vault]
min_session_bytes = 0        # minimum size for new archives; 0 disables
remember_deletions = true    # retain and share future local deletions
```

Restart MCP after configuration changes. Invalid configuration stops knowledge access instead of silently choosing another database. See [all configuration defaults](docs/reference/operations.md#configuration-defaults) for less common settings.

The MCP `capy_search` budget is shared by all callers of one server. With defaults, calls 1–3 return at most two results per query, calls 4–8 at most one, and later calls are blocked until the 60-second window resets. Responses report remaining budget and reset time. Configure `1 <= taper_after < block_after <= 10000` and a `window_ms` of 1,000–3,600,000. Terminal search and `capy_vault_search` are unaffected.

`vault.min_session_bytes` filters new archives by uncompressed transcript plus sidecar size. Existing archives still update. Override it for an import or merge with `--min-size-bytes`; `0` disables an inherited limit.

### Database location and backups

The knowledge database defaults to `~/.local/share/capy/<project-hash>/knowledge.db` (under `XDG_DATA_HOME` when set). Run `capy which` to find it.

A relative `store.path`, such as `.capy/knowledge.db`, lets linked Git worktrees share the main checkout's database and credentials. Absolute paths and the XDG default do not use that sharing rule.

Project files are shared with everyone who clones the repository, so in `.capy/config.toml` and `.capy.toml` both `store.path` and `store.key_file` must be relative paths that stay inside the project, also after resolving symlinked directories. The final component may be a symlink, as in the database-repository layout below. Set an absolute path or a location outside the project in the global `~/.config/capy/config.toml`; a project file that does otherwise is invalid configuration.

Before copying or committing a knowledge database, stop processes using it and run `capy checkpoint`. This flushes SQLite's pending writes into the main file; failure means the file is not ready to copy. Never pull or replace a database while a session is using it.

For Git-based sync, keep databases in a separate private repository to avoid growing your source repository with binary history. A symlink from the project's relative `store.path` keeps worktree sharing and portable configuration. Run `capy setup --db-repo` in the database repository to install a commit guard and ignore SQLite sidecars and `capy encrypt` backups (`*.bak`). The guard rejects a staged unencrypted database under any file name, a staged `*.bak`, and databases with pending writes or open connections; it does not repair them or protect pulls. Re-run `capy setup --db-repo` to update the guard in an existing database repository. Checkpoint from the owning project, or use `capy checkpoint --project-dir <project>`. See the [setup and sync recipe](docs/reference/operations.md#knowledge-databases-in-a-separate-git-repository).

## Encryption

Knowledge, run storage and the vault are encrypted at rest. Knowledge and runs use the selected credential below; the vault always requires `CAPY_VAULT_KEY` in the actual launch environment. Keep keys private and backed up, and keep passphrases out of tracked configuration.

### Project credentials

To give a project its own key, put the passphrase in a private file such as `.capy/db.key`, set its permissions to `0600`, and add this to the project's TOML configuration (merge into an existing `[store]` section):

```toml
[store]
key_file = ".capy/db.key"
```

For an existing database, use its **existing passphrase**. The file contains only the literal passphrase, without assignment syntax or surrounding quotes. Spaces are preserved; one trailing LF or CRLF is removed. The file must be nonempty, at most 4,096 bytes including the newline, and contain no embedded line endings or NUL bytes. Regular files and symlinks to regular files are supported.

Permissions must be `0400` or `0600`. Project `capy setup` repairs broader permissions on an existing configured file's target without changing its contents; normal access rejects unsafe permissions. When the key file is set in a project file, setup repairs it only if its target resolves inside the project; for a target elsewhere setup fails and you chmod the file yourself. Setup ignores `.capy/**`; add your own ignore rule if you keep the key elsewhere.

Credential selection is:

1. Configured `store.key_file`.
2. `CAPY_DB_KEY` in the database owner's `.env`.
3. `CAPY_DB_KEY` in a distinct main-worktree `.env`.
4. Inherited `CAPY_DB_KEY`.

An invalid, inaccessible, or incorrect selected credential fails without trying another key. Relative key-file paths resolve from the database owner; with a relative `store.path`, that is the main checkout, so a linked worktree's own `.env` is ignored. Absolute/XDG database modes consult the selected worktree first. Paths do not expand `~` or environment variables, and a database symlink does not change credential ownership. Set `key_file = ""` to clear an inherited setting.

Dotenv files must be regular and no larger than 1 MiB. When one declares `CAPY_DB_KEY`, the entire file must contain only comments, blank lines, and supported single-line assignments, with optional `export`. Duplicate or empty key declarations fail. Unquoted values cannot contain whitespace, quotes, backslashes, expansion markers, or shell operators. Single quotes preserve literal bytes; double quotes support only escaped backslash and double quote, and reject dollar signs and backticks. Comments after unquoted values require separating whitespace. No shell code or variable expansion runs, and other variables are not exported. Use a key file if your application dotenv uses a richer syntax.

A running server retains its selected key until restart. `capy doctor` reports the selected credential source separately from whether it can open the database.

### Upgrade and credential migration

After upgrading capy, invoke the new binary directly to rerun setup for each installed platform and restart the agent/MCP processes. Preserve the existing Claude settings target (`--local` or `--project`). Check the [compatibility reference](docs/reference/operations.md#upgrades-and-compatibility) if scripts depend on earlier tool argument, permission, or execution behavior.

Before upgrading from wrappers that sourced `.env`:

- Move the existing knowledge passphrase to a key file if the application dotenv does not meet the format above.
- Put `CAPY_VAULT_KEY` in the environment of the process that launches MCP. A vault key stored only in `.env` no longer enables the vault; exporting it in another terminal does not update a running daemon.
- Ensure configured key files have supported permissions, using project setup or `chmod 600`.

Check actual knowledge reads with `capy_search` and vault status with `capy_doctor` through MCP. Terminal doctor cannot verify another process's environment.

For rollback, stop MCP, checkpoint with the current binary, and supply the same knowledge passphrase through the launch environment for versions without key-file support. Keep the vault key separate. Restore a matching binary and generated configuration, restart, and verify reads. Credential-file support itself does not require rewriting the database. See [Codex hook recovery](#codex-hook-recovery) before replacing Codex bindings.

### Initial encryption and key rotation

New databases are encrypted automatically. For a legacy unencrypted knowledge database, or to change an existing database's key, stop all processes using it, then:

```bash
export CAPY_DB_KEY='new-passphrase'
capy encrypt
```

Enter the old passphrase when prompted, or press Enter for an unencrypted database. The new key comes from `CAPY_DB_KEY`, or a confirmed prompt when unset. Project credential files supply neither input and are not rewritten: update them and persist the new key before restarting. The original database remains as `<path>.bak`: plaintext for initial encryption, or readable with the old key after rotation. For a database linked from a separate repository, that file is inside the repository. Delete it once the new database works, or pass `--remove-backup` to delete it after verification; never commit it. This command does not rotate the vault key.

Run logs are not rekeyed. Stop all affected run owners and old execution groups
before rotation; after updating the selected credential, explicitly run
`capy runs reset --discard --project-dir <owner>` for each affected owner.
**This permanently deletes that owner's run logs.** V1 has no run-log-preserving
rekey. See the [complete rotation and rollback workflow](docs/reference/runs.md#key-rotation-and-explicit-data-loss).

## Hooks and Permissions

Hooks guide large-output work toward capy and enforce additional command policies. They do not automatically capture or reduce the output of every native tool call.

- **Claude Code:** main-agent HTTP calls through Bash are redirected to capy. Main-agent WebFetch is allowed with advisory guidance, except git issue/PR/MR URLs, which are redirected to the platform CLI. Read/Grep guidance is advisory; subagents receive routing instructions.
- **Codex CLI:** recognized routine tests/builds/installs require capture through MCP or `capy execute`, including mixed HTTP/routine requests. This applies before HTTP routing regardless of availability evidence. Hosted web/search tools are outside shell-hook coverage. HTTP-only main routing is advisory until a healthy running or successful complete `capy_execute` response; that evidence allows one redirect within 60 seconds.
- **Subagents:** Codex routine capture is mandatory for children too. HTTP-only routing depends on each child's recent successful execute/fetch evidence and permits advisory native fallback when evidence is absent. This does not grant permission or bypass security rules.
- **Downloads:** silent file downloads remain allowed by the HTTP routing rules, subject to permissions.

Capy reads additional Bash and Read rules from `.claude/settings.local.json`, `.claude/settings.json`, your user settings (`~/.claude/settings.json`, or under `CLAUDE_CONFIG_DIR`) and file-based managed settings, even for Codex. Denies win over allows. A settings file capy cannot parse blocks policy-checked commands until it is fixed; see [permission rules](docs/reference/operations.md#permission-rules). In Codex, a matched ask rule blocks with the rule and source named, because the hook cannot request approval.

**Codex's sandbox does not cover capy execution.** `capy_execute`, `capy_execute_file` and `capy_batch_execute` run in capy's MCP server process, which Codex starts outside its sandbox, so `sandbox_mode = "read-only"` or `"workspace-write"` does not confine them. The routine capture gate redirects recognized builds and tests there. Codex still asks for approval before each capy execute call, because those tools declare themselves destructive and open-world, unless you pre-approve the server or tool; under `approval_policy = "never"` the calls are refused. If you rely on Codex's sandbox, keep per-call approval and consider `[routing.routine] enabled = false`. Native commands Codex runs itself remain sandboxed and subject to its own permission rules.

Capy supports a subset of host permission syntax. Read denies protect explicit file indexing, `capy_execute_file`, and stale-file refresh. An external `execute_file` input needs an explicit Read allow covering both its requested and resolved paths, such as `Read(~/reports/**)` or `Read(//absolute/path/**)`; denies still win. Restart MCP after changing rules. Blocking a file read does not remove previously indexed content. See [permission examples and path syntax](docs/reference/operations.md#permission-rules).

Execution has timeouts, output limits, process-group cleanup, environment sanitization, and shell-command checks. Executed programs do not receive `CAPY_DB_KEY`, `CAPY_VAULT_KEY`, or `CAPY_VAULT_MERGE_KEY`; other inherited environment variables, including credentials that commands need, pass through. Fetching blocks private-network and metadata endpoints. Knowledge indexing redacts recognized secret patterns. These checks are **not an OS sandbox for arbitrary code**: file-input checks do not govern every read inside submitted code, and pattern-based redaction cannot catch every secret.

## Troubleshooting

Run `capy doctor` from the project and `capy_doctor` through your agent to compare the terminal and running-server environments.

Both show the run path, policy, capacity, accounted/physical usage and a bounded
recent-state sample without creating run storage. `capy_stats` also counts late
yielded output once at owner completion. Doctor cannot prove activation or sandbox
writability; see [run diagnostics and recovery](docs/reference/runs.md#storage-policy-and-diagnostics).

| Problem | Action |
| --- | --- |
| Hooks or MCP are not registered | Rerun `capy setup --platform claude-code` or `capy setup --platform codex` in the project, then restart the agent. |
| Codex setup cannot find a compatible binary | Install capy on `PATH`; `./capy setup` alone does not put it there. `--binary` must match the PATH executable. |
| Setup rejects an old `.codex/scripts/capy.sh` MCP entry | Install an updated capy on `PATH` and rerun setup; see [Codex upgrade migration](docs/reference/operations.md#upgrades-and-compatibility). |
| Nested Codex setup fails | Upgrade capy on `PATH`; nested installations need distinct owner IDs. See [nested setup](#overlapping-codex-installations). |
| Knowledge credential is missing | Configure a private key file or supply `CAPY_DB_KEY` in the launch environment. |
| Wrong passphrase | Check doctor's selected credential source and restore the existing passphrase there. Restart MCP; do not delete the database. |
| Key-file permissions rejected | Run project setup or set the key file's target to `0600`. |
| Dotenv or TOML rejected | Fix the reported configuration error; use a key file for dotenv syntax capy does not support. |
| Vault is disabled | Supply `CAPY_VAULT_KEY` in the actual launch environment and restart the host/MCP. |
| Archived sessions are missing from search | Run `capy vault import`; if indexing is behind, run `capy vault reindex`. Check the search's project scope. |
| Search is temporarily blocked | Wait for the reset reported by `capy_search`; see [Configuration](#configuration). |
| FTS5 unavailable | Rebuild with `make build`, which includes the required `fts5` tag. |
| No execution runtimes found | Install the runtime the agent needs and make it available on the launcher's `PATH`. |

### Codex hook recovery

Trusted hooks can block matched calls when capy is missing, incompatible, or its installation configuration is invalid. Repair infrastructure failures from an **external terminal**: install the compatible binary, correct PATH or permissions, rerun `capy setup --platform codex`, and restart Codex. Individual capy entries can be disabled in `/hooks` during repair and reviewed/re-enabled afterward. A matched policy denial needs a policy change by its owner, not an installation workaround.

Restore a missing or corrupt `.codex/capy-owner` from committed configuration; do not generate a new ID for existing bindings.

Stop affected sessions before moving or removing loaded artifacts. On rollback, restore matching binary and configuration versions. Preserve external hooks and their metadata; keep the owner marker and compatible capy while any hook or MCP entry references them.

### Overlapping Codex installations

Parent and child projects can each have capy. Run `capy setup --platform codex --project-dir <project>` for each; use `--project-dir .` from a child inside the same Git repository to override Git-root discovery. Reruns preserve each installation's owner ID. A session opened in the child uses the child's capy rules, settings and knowledge database. Ancestor capy hooks do nothing there. A parent MCP command launched inside the child fails with a reload diagnostic instead of opening the wrong database. Global rules and unrelated hooks still apply.

Use setup to create a distinct `.codex/capy-owner` in each project; copying the parent's installation into the child produces ambiguous IDs and is rejected. All ancestor bindings must retain their matching markers, even across Git boundaries. Restart affected Codex sessions after setup and review/trust each project's generated definitions. Doctor checks registration, not activation.

Older capy versions reject all nested installations: upgrade the binary on `PATH` and rerun setup in the child without removing the parent. `--local` still targets both platforms; for Claude-only setup, use `capy setup --platform claude-code --local`. Successful Claude changes remain if the subsequent Codex setup fails.

To intentionally remove an installation, stop affected sessions, remove its capy hook entries (including inline hooks) and MCP registrations, then remove its owner marker. Preserve unrelated configuration. Deleting just the marker leaves broken bindings.

## CLI Commands

Use `capy <command> --help` for flags and examples.

| Command | Purpose |
| --- | --- |
| `capy` / `capy serve` | Start the MCP server over stdio. |
| `capy setup` | Configure project integrations. |
| `capy doctor` | Diagnose the installation. |
| `capy execute` | Run once with encrypted capture and a bounded result. |
| `capy runs status/read/list/search` | Recover retained runs or batch children by ID. |
| `capy runs reset --discard` | Explicitly discard selected-owner run logs after stopping owners and execution groups. |
| `capy index <path>` | Index a file or directory as durable knowledge. |
| `capy search <query...>` | Search knowledge from the terminal; `--sections-of <id>` lists one source's sections. |
| `capy which` / `capy dbsize` | Show the knowledge database's path or disk usage. |
| `capy cleanup` | Preview cleanup; `--force` applies eviction. |
| `capy checkpoint` | Flush pending knowledge database writes before copying or committing. |
| `capy encrypt` | Encrypt a legacy knowledge database or rotate its key. |
| `capy vault <command>` | Import, browse, search, restore, and maintain conversation archives. |
| `capy completion <shell>` | Generate shell completions; Homebrew installs them automatically. |

Use `--project-dir <path>` to select another project. Other MCP clients can register `capy serve` as a stdio server; the automatic hook integrations cover Claude Code and Codex CLI.

## Benchmarks

The published suite uses 156 synthetic cases. It reports a relevant result in the top five for **98.7%** of cases, and **49.8%** context compression with **98.3%** recall of the specified facts. These measure retrieval and summary text, not an LLM's ability to answer correctly.

See [results and methodology](benchmark/RESULTS.md) for limitations and reproduction with `make bench-quality`, or the [cross-tool comparison](benchmark/COMPARISON.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for building, testing, and contribution guidelines, and [architecture](docs/architecture.md) for implementation details.

This project is developed with AI assistance and human review, testing, and rework.

## Acknowledgements

Capy began as a personal pet-project where I explored and borrowed ideas like the original search, chunking, execution, and routing foundations from [context-mode](https://github.com/mksglu/context-mode) and implemented them in Go with the help of AI. It provided me with a playground for learning and improving on how I work with AI-assisted development.

Since then capy has evolved independently of the context-mode and now contains a lot of its own new features like persistent knowledge, mandatory encryption, and the session vault. I also use it daily for various projects, and it's deeply integrated into my other AI-related tooling: [claude-toolbox](https://github.com/serpro69/claude-toolbox).

## License

[Elastic License 2.0](LICENSE.md) (source-available).
