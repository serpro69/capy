# Session vault reference

Start with the [vault quick start](../../README.md#session-vault). This page covers filtering, exports, viewer controls, metadata, and cross-machine behavior. Every vault command requires `CAPY_VAULT_KEY`; the vault does not need the knowledge database or its key.

## Import and filtering

Import discovers Claude sessions under `~/.claude/projects` and Codex rollouts under `~/.codex/sessions` and `~/.codex/archived_sessions`, subject to the environment overrides below. Codex discovery accepts plain `rollout-*.jsonl` and compressed `rollout-*.jsonl.zst`. Revert variants are skipped with a warning.

```bash
capy vault import --project myproject --dry-run
capy vault import --platform codex
capy vault import --source /path/to/agent-home
capy vault import --source ~/Downloads/rollout-2026-05-01T10-00-00-019e22ba-4c15-7ae0-a903-255537a6a1b3.jsonl
capy vault import --min-size-bytes 102400 --dry-run
capy vault list --project myproject --platform codex --include-children --limit 0
capy vault search "timeout" --project myproject --role assistant --after 2026-01-01 --before 2026-02-01
```

Import is mutating by default; unchanged sessions are skipped and smaller copies do not replace fuller archives. `--source` autodetects a Claude config/projects directory or a Codex home. `import --project` filters physical discovery locations. List, search, and merge instead match a custom project label when set, otherwise the imported path.

Pass a single transcript to `--source` to import just that session. Use its original filename. A Claude `<uuid>.jsonl` includes sidecars from the adjacent `<uuid>/` directory. Claude uses the containing directory name for default restore. If you imported a copy from Downloads, use `capy vault restore <id> --output <project-directory>` to choose its destination.

Codex accepts both plain and compressed rollout files. A rollout in its original layout retains its restore path. A loose copy, such as a download, keeps the path already recorded in the vault. On first import of a loose copy, restore uses `sessions/YYYY/MM/DD/` and the local date from the filename.

Single-file import ignores the configured `vault.min_session_bytes`. Pass `--min-size-bytes` to apply a threshold for that invocation. Project and platform filters, the zero-message exclusion, and remembered deletions still apply.

`vault list` shows top-level sessions by default. Use `--include-children` to list all sessions or `--children-only` to list just independently archived children. Choose one child flag per invocation. A child can appear even when its parent is missing or filtered out.

`--name` matches the displayed title as a Unicode-aware, case-insensitive literal substring. `--project` uses literal ASCII case-insensitive substring matching. Percent, underscore, backslash, and star characters in CLI project filters are ordinary characters. The MCP selector `project: "*"` selects all projects. Project, platform, title and child filters all apply before the list limit. Plain output defaults to the newest 50 matches and the TUI defaults to unlimited. An explicit `--limit 0` is unlimited on either surface. Negative limits are invalid. Ties in end time are resolved by UUID ascending.

Transcript search accepts plain keywords, or FTS5 MATCH syntax with `--raw`. Roles are `user`, `assistant`, `tool`, and `system`; date flags take `YYYY-MM-DD`. Project/role/date filtering occurs before ranked result selection and limits. Names and project labels are not added to transcript search text.

The minimum-size setting applies only to new archives, counting uncompressed transcript and sidecar bytes. Equality qualifies; negative limits fail. Existing sessions continue updating/reindexing, and sessions excluded for size can qualify after growing. Zero-message sessions remain excluded even with the limit disabled. The selected project's configuration applies to the entire import, merge, or startup sweep, including other projects; use global configuration for a consistent policy. This is a byte-size filter, not a conversation-quality measure.

## Delete a session

`capy vault delete <id> [<id> ...]` deletes a reviewed selection in one transaction. Supply full UUIDs or unambiguous prefixes of at least eight characters; a complete ID of at least eight characters always selects that session. Prefixes that resolve to the same UUID select it once. If any argument is too short, missing or ambiguous, the command reports the bad arguments in input order and leaves the entire selection intact.

```bash
capy vault delete 3f8a1c2b 734d92ef
capy vault delete --with-descendants 3f8a1c2b
```

The first command selects exactly the named sessions. The second also follows archived parent links to every depth, even across project labels. A batch preview lists explicit selections first, then each added descendant with its parent and effective project. It also tells you how many direct children will stay archived. Independently archived children survive a parent deletion by default. Claude sub-agent sidecars belong to their containing archive and are removed with it.

Read the preview on stderr. Press Enter to decline, or answer `y` to confirm the entire selection. `--yes` still prints the preview. A single ID with descendants off keeps the detailed preview and short-ID success line. Multiple arguments or `--with-descendants` produce a count and the distinct committed UUIDs on stdout.

At confirmation, capy rechecks each reviewed UUID and its effective project. If either check fails, the whole deletion fails. Review again before retrying. A title edit or growing transcript still qualifies, as does a UUID removed and reimported under the same project before the check. A child archived after the preview survives.

A write failure rolls back the entire selection, including sidecars, search entries, title/project overrides and deletion records. After commit, a reporting or viewer refresh error leaves the deletion in effect. If the process stopped before reporting the outcome, inspect the vault before retrying. Original files and backups stay on disk. Deletion provides no guarantee of physical erasure.

By default the encrypted vault keeps a permanent deletion record containing only the UUID and its effective project at deletion time (custom label if set, otherwise the imported path). A manual import reports that UUID as `excluded` with reason `deleted`, even if its transcript grows or moves. The server's startup sweep counts it in the platform's excluded total. A merge can carry the deletion to other vaults. Capy has no undelete operation.

For a one-time local removal, set the following in the invocation project's `.capy.toml`. This policy applies to the entire CLI or TUI selection, including targets in other projects. Use `--project-dir` to select the configuration project explicitly.

```toml
[vault]
remember_deletions = false
```

That local delete records no pair. A later disk import or a merge from a live copy can restore the session. Changing the setting preserves existing records, and new incoming deletions are always honored. Deletions made before capy supported recording have no record to forward.

### Mark and delete in the session list

1. Open `capy vault list --tui`. To start with only archived child sessions, add `--children-only`. Set any project, platform, name or limit flags before launch. The local `f` finder narrows those rows further.
2. Press `m` to toggle the highlighted row, `a` to mark every match across all pages, or `A` to clear all marks. Check the marked count in the list title. Paging preserves marks. Accepting a filter or refreshing the list drops marks that no longer match. Widening the list leaves those rows unmarked. Single-session actions still use the highlighted row.
3. Press `x` with at least one mark to review the selection. Descendants start off. Press `d` to toggle them and read the fresh preview. **Outside current list** identifies an added descendant absent from the entire filtered list when review opened. An unmarked child on another page is still inside that list.
4. Scroll with Up/Down or PgUp/PgDn. Before confirmation, Escape returns to the list with your marks. Lowercase `y` confirms the displayed plan. Once deletion starts, the viewer ignores Escape and further confirmations. Ctrl+C waits for the result.

If the preview becomes stale, the viewer reloads under the current filters and reports dropped marks. If that reload fails, `x` retries it. Review the surviving selection and confirm again. After a successful delete, the viewer removes the deleted rows and refreshes an active search. If the terminal misses or clips the result, the viewer reports the full outcome on exit, including any output error.

### Preview and propagate a deletion

Checkpoint the source vault, copy it to a separate writable file, then preview the same selection you intend to apply.

```bash
capy vault merge --from /path/to/copied-vault.db --project personal --dry-run
capy vault merge --from /path/to/copied-vault.db --project personal
```

`--project` matches the recorded source project as a literal, ASCII case-insensitive substring. Omit it to select all projects. A deletion recorded under `personal` removes the exact UUID even if the receiver labels its copy `work`. The receiver retains the original `personal` pair for future merges, even if it never held the archive. Other UUIDs in either project are independent.

The preview shows the full UUID, distinct live archives to remove, new UUID/project pairs to add, and selected pairs already present. Two machines can independently delete the same UUID under different labels. Receiving both records for one live archive removes **1** archive and adds **2** pairs. Repeating the merge removes **0**, adds **0**, and reports **2** already present. A failed merge can report earlier committed batches. Retry the same selection to apply the outstanding work.

**Upgrade before the first deletion.** Stop every writer attached to a shared vault, including MCP servers and scheduled imports. Upgrade capy on participating machines to a release supporting reader version 4, then restart the writers before recording or receiving a deletion. Creating the empty deletion table preserves the current reader requirement. Recording the first pair locally or through merge raises it to 4. The version check runs on open, so it cannot protect an already-attached old writer or a binary predating the check.

## Exports and restore locations

```bash
capy vault show 3f8a1c2b --format markdown
capy vault show 3f8a1c2b --format json
capy vault list --json
capy vault search "rate limiter" --json
capy vault stats --json
```

Plain `show` uses `$PAGER` when available. `--format json` emits the archived JSONL verbatim, not a metadata object; Markdown/text are rendered views. Rendered views, tables and the TUI show control characters from a transcript as text (an escape sequence appears as `\x1b[…`), so colour codes in tool output are visible rather than applied. The JSON export is verbatim when piped or redirected, and escaped the same way when printed to a terminal. Archives and raw exports preserve secrets. Search snippets are secret-stripped; no redacted raw-export command is provided.

List/search JSON contains the displayed `title` and effective `project`, while retaining the imported `project_path`, platform, and parent identity. Stats retains raw-path groups under `projects` and adds effective-label groups under `project_groups`; empty collections are arrays. Effective-project grouping uses exact strings, so `capy` and `Capy` remain separate groups despite case-insensitive filtering. Children count once like other sessions.

Lookups accept unambiguous UUID prefixes of eight or more bytes. A complete session ID of at least eight bytes always selects that session, even when it also begins a longer ID or matches another only up to ASCII letter case. Codex displays 12-character short IDs because shorter prefixes commonly collide; ambiguous input prints candidates.

Restore writes Claude transcripts and preserved sidecars beneath the Claude projects directory. Codex restores plain JSONL at the stored relative path under `CODEX_HOME`, even if the source was compressed; an existing compressed twin is left untouched and reported. `--output` changes the restore root. Existing files require confirmation, and unsafe absolute or parent-escaping sidecar paths are skipped.

Claude resume chooses `--dir`, then a usable recorded project path, then the current directory, with an interactive fallback if needed. Codex automatic resume rejects the command before restoring; use the manual steps in the [README](../../README.md#restore-and-resume).

## Session brief

```bash
capy vault brief 48285c38
capy vault --path /path/to/vault.db brief 48285c38-32fd-46f3-b18f-121cba7471ce
```

`brief` helps you decide whether to reopen a conversation. It prints the session's ID, stored platform, current project and title. It quotes the opening indexed user entry, the latest indexed user entry and the last indexed assistant entry in that turn. Each excerpt names its role and the zero-based line where its message starts in the main transcript. A tool-only assistant entry counts. Claude sidecar entries are not used; an independently archived child has its own brief under its own ID. Every field is redacted, escaped and shortened, and the whole brief fits in 4,096 bytes. The agent's `capy_vault_brief` tool returns the same text; see the [tool reference](tools.md#session-brief). There is no JSON form: the brief is a fixed, quoted text layout written to stdout.

`show` prints the full archived transcript, and `resume` restores a Claude Code session and launches Claude. The brief reads only the search index and the session's metadata. It never reads the archived transcript or sidecars, changes the archive or launches anything, so it also works after the original transcript is gone from disk.

If a brief times out on a large vault after an upgrade, run `capy vault stats` once with the same `--path` or `CAPY_VAULT_PATH`, then retry. The first ordinary vault open builds a session lookup index over existing messages. This can take several seconds. Both the CLI and MCP use the index, and neither brief reader creates it. No `vault reindex` is needed for this step.

**Latest means latest indexed.** Archival can lag a live session. A session whose stored index version is below the current one may lack messages that the current decoder would recover. Such a session is still served, with a hint to run `capy vault reindex`. A session without an indexed user entry reports that fact, and a request without an indexed assistant reply in its turn says so. The brief rejects `--through-line`. Use `show` for earlier messages.

The ID is resolved across the selected vault, without a project filter. Supply a complete ID or a literal prefix, at least eight bytes long. A complete ID selects its session even when it begins a longer one. Unlike `show`, an ambiguous prefix asks for a longer ID without listing candidates. Each call reads one committed snapshot, so a later call can show a renamed session, a different latest exchange after an import or merge replaced the archive, or a miss after deletion.

The command exits 0 with a brief, including one that reports no indexed entries, and 1 for any error, with the error on stderr. A closed stdout pipe is reported the same way. If stderr is itself a closed pipe, an error reported before a brief is ready to print can instead end the process with SIGPIPE (shell status 141). A missing `CAPY_VAULT_KEY`, an absent vault file and an incompatible vault are reported separately. The brief opens the vault read-only. It never creates, migrates or repairs it. A vault that predates a required schema migration asks you to open it once with an ordinary command such as `capy vault stats`. That is separate from the per-session reindex hint above. The read has a two-second limit. After a timeout that occurs once the session's metadata has been read, the error suggests `capy vault show` with its ID when the complete ID is displayed intact and is safe to paste into a shell.

On a cleanly closed vault, the read can leave an empty `vault.db-wal` and a 32 KiB `vault.db-shm` beside it. The database file itself is unchanged. The next ordinary vault command normally removes both when it closes the vault, unless another connection still has it open.

## Read a conversation

Open a transcript with `capy vault show <id> --tui`, with Enter in the session list, or from a search result. It opens on the conversation: prompts, answers, progress notes, edits and subagent launches. Tool calls, their results and system messages are hidden. Press `?` for the keys that work in the view on screen. The [README](../../README.md#browse-and-find) lists the most common ones.

```text
 Authentication middleware  3f8a1c2b-111 · Codex · /p/app       Turn 7/24 · 32%
 ╭─ You · 14:32 ──────────────────────────────────────────────────────────────╮
 │ Can we simplify the authentication middleware?                             │
 ╰────────────────────────────────────────────────────────────────────────────╯

 · I'll check how the handlers validate tokens.                           14:32
 ▸ 3 files changed (+42 −87)

 ● The handlers now share one validation function.                        14:35

 t tools off   d edits on   p progress on   m Markdown   / find   ? help
```

A prompt stands in a box. `●` starts an answer and `·` a dimmed progress note. Times are local. They end the first row of a message where the text leaves room, and a record without a time shows none. The reader uses your terminal's own 16 colors and sets no background. Without colors (`NO_COLOR`), borders, cues and Markdown marks carry the structure.

The header shows the turn you are in and how far you are through the rows on screen. It reads `Preamble` before the first prompt, and the progress alone in a transcript without prompts.

### Show and hide

These settings last until you quit, across every session you open.

| Key | At opening | What it changes |
| --- | --- | --- |
| `t` | off | Tool calls and results: off, grouped, full. |
| `d` | on | Recorded edits. |
| `p` | on | The prose of progress notes. Their tool calls follow `t`. |
| `s` | off | System messages. In the session list, `s` switches between roots and all sessions. |
| `T` | on | Recorded times. |
| `m` | Markdown | User and assistant prose as rendered Markdown or as its plain source. Everything else is the same in both. |

**Hiding is a reading aid. It does not keep text out of reach.** Hidden text stays in search, in an opened detail and in the raw view. These keys change no export. The text and Markdown exports leave out some tool output by rules of their own, so use the raw view or `--format json` for the complete record.

- **Tool activity** is every call, its input and its result. `t` shows none of it, then one header for each run, then all of it.
- **A group header** reads like `12 tool calls · 5 reads · 3 searches · 4 commands`. Calls are counted by tool name alone, so a `grep` run through a shell is a command. `Read` and `NotebookRead` are reads. `Grep`, `Glob`, `WebSearch` and `web_search` are searches. `Bash`, `exec`, `exec_command`, `shell` and `shell_command` are commands. Every other tool counts as other, including the call behind an edit. Enter on a header opens or closes the group in place, and the transcript remembers which groups you opened. A prompt, an answer, a progress note, a system message, an edit or a launch ends a group, even while it is hidden.
- **An edit** is what the archive records as a change, whether it succeeded, failed or was declined. A tool's name never makes one. A Claude `Write` that creates a file is recorded without a diff, so it counts as tool activity and is hidden at opening.
- **A progress note** is a Codex message recorded as commentary. Claude records no such distinction, so `p` changes nothing in a Claude session.
- **An opened detail** always shows its contents. Only `T` changes it. The other keys apply to the transcript you return to.

If everything is hidden, the reader says so and names the keys that bring something back.

### Jump between prompts and edits

| Key | Goes to |
| --- | --- |
| `o` | A list of the prompts, starting on your turn. Type to filter by their full text, Enter to jump, Esc to stay where you were. |
| `{` / `}` | The previous or next prompt. |
| `(` / `)` | The previous or next recorded edit, with its marker focused. Enter opens it. |
| `]` / `[`, Tab / Shift+Tab | The next or previous marker that opens: an edit, a subagent, a long input or result, or a tool group. |

Prompt and edit jumps go around the ends and clear a committed search. An edit that `d` hides is shown until you jump again, scroll it away or press `d`. Near the end of a transcript the last page can hold the target below its first row. The counter then names the target's turn, `╭▶` marks the prompt, and the next jump continues from it. A tool detail has no prompts or edits of its own: return to the transcript first.

The list matches the letters of your query in order, anywhere in a prompt. A short query therefore matches many long prompts.

### Code, tables and Markdown source

In the rendered view a code block keeps one row for each line, and a table keeps every cell, at any width. Where the window cannot hold one, `‹` and `›` mark the text beyond it. `h` and `l` move all the blocks on screen by one cell, each to its own end, and `0` puts them back. Plain text and search results wrap instead, so nothing moves there. Mermaid diagrams stay as source. A code block above 1,024 lines or 64 KiB is not highlighted.

A table cell shows its emphasis, code and links. A link reads as its text and destination.

The reader shows a message as its plain source where rendering would lose or distort something:

- code or a table inside a list or a quote
- HTML tags or comments outside code and tables
- tables that could take more than 65,536 cells below their headers
- link references whose definitions or destinations would have to be repeated many times, about 1 MiB in all
- an encoded control character
- Markdown that lays out nothing, such as an empty code block

### While the reader is laying out

A transcript opens as plain text, already filtered, and is rendered a moment later. The header reads `laying out…` until then, and after a resize or `m`. Scrolling, filters, search and quitting work meanwhile, and the finished layout appears at the row you have reached. `Markdown failed · 2 as plain text` means that two messages could not be rendered and are shown as their source. `layout failed` means that the earlier rows stay on screen.

Some unusual prose takes the renderer seconds or longer, for example one word of 32 KiB without a space. The transcript stays readable as plain text.

### Copy

`c` requests a copy of what the top row belongs to, as it was recorded: a prompt, the prose of an answer, a tool call, a result or an edit. Prose keeps its Markdown and leaves out tool calls. A group header has no text to copy. To copy part of a row, select it with your terminal. The reader leaves the mouse to it.

The copied text can contain secrets. Capy sends the OSC-52 request only when stderr is a terminal. Redirecting stderr disables copy, even with interactive stdout. Terminal and multiplexer settings determine whether the clipboard changes.

## Viewer search and navigation

`list`, `search`, and `show` accept `--tui`; `brief` and mutating commands such as `restore`, `resume`, `delete`, and `project` do not. Platform/project launch filters stay active during browsing and live search.

In the session list, `s` switches between roots and all sessions. From child-only mode it shows all sessions. `S` switches to child-only and back to the previous mode, returning to roots on a direct `--children-only` launch. The fixed launch filters and cap apply on each switch. Visible children group under their parents. Top-level sessions and siblings are each ordered by end time, newest first. If a parent is missing or filtered out, its visible child appears at the top level with the parent's short ID.

In a transcript, `/` finds case-sensitive literal text. Typing previews a match; Enter commits. `n` / `N` visit every occurrence, including overlaps, and wrap. Spaces and punctuation are literal; queries are single-line and limited to 256 Unicode code points.

`ctrl+f` opens a case-insensitive fuzzy line picker: `ndl` can match `needle`, with spaces still significant. Empty input browses nonempty lines. Use arrows, `ctrl+p` / `ctrl+n`, or PageUp/PageDown to select, then Enter. Accepting a fuzzy result replaces exact find, so `n` / `N` return to marker navigation.

Both modes include full collapsed tool bodies, summaries, and reconstructed diffs, and everything that `t`, `d`, `p` and `s` hide. They search the parsed transcript, excluding raw-only metadata and content omitted by the decoder. Group headers, times and other text the reader adds are not searched. Unopened sidecars and child sessions are outside that scope.

**A hidden match is shown without changing your settings.** A call, a result, a progress note or a system message appears in place, alone, even inside a closed group. A match in an edit or in a collapsed input or result opens its detail. After you clear the search, the match stays visible until you leave it. The marker behind an opened detail does the same.

A result of a search across sessions works alike. It opens the transcript at the recorded line and shows everything the viewer has from it, hidden or not. If the viewer shows nothing of that line, it opens at the nearest earlier message and reveals nothing. Press `v` for the record itself. A collapsed result opens its detail, and going back returns to its marker.

| Action | Result |
| --- | --- |
| Esc while editing a query | Cancel and restore the prior query, target, and reading position. |
| Esc after accepting | Clear find and restore normal rendering; a hidden detail stays open. |
| Later Esc, or `q` immediately outside query editing | Go back. Manual detail/child navigation restores the parent's search; returning from a search-opened detail clears its owner's query. |
| `]` / `[` or Tab / Shift+Tab outside query editing | Move between markers, including while exact find is active. |
| `{` `}` `(` `)`, or Enter in the prompt list | Clear find and go to that prompt or edit. |
| `t` `d` `p` `s` `T` | Apply at once. The selected match stays visible. |
| `m` | Sets the rendering mode for the return. |
| Resize or return from raw view | Preserve the selected search occurrence. |

Find uses “find · plain text” presentation whatever the rendering mode. It wraps every line, so there is nothing to pan, and gives each message a heading. Selected text is bracketed; `>` marks the fuzzy selection. Printable action keys type into an active query; `ctrl+c` still quits. Search is in-memory, requires no reindex, and does not save queries or excerpts.

Press `v` in list/view mode to inspect archived raw JSONL, including unknown fields and malformed records with line diagnostics. In a child, sidecar, or tool detail, it opens the corresponding containing transcript. From global search, open a result first. Scroll with `j` / `k`, pan with `h` / `l`, use `0` for the left edge and `g` / `G` for top/bottom. Esc, `q`, or `v` returns with position preserved. Terminal controls are escaped; this view works after the original session file is gone.

### Codex edit and input markers

Select a patch marker with `(` / `)` or `]` / `[` and press Enter for sorted per-file add/delete/update/move details. Patch markers are shown at opening, and `d` hides them. Paths under the recorded cwd are shortened; moves show both paths.

| Recorded evidence | Marker | Detail heading |
| --- | --- | --- |
| Completed, complete diffs | `N files changed (+A −R)` | `File changes · completed` |
| Completed, some diffs unavailable | `N files changed · diff incomplete` | `File changes · completed` |
| Completed, empty file list | `Patch completed · no file changes recorded` | `File changes · completed` |
| Completed, unreadable changes | `Patch completed · diff unavailable` | `File changes · completed` |
| Failed | `Patch failed` | `File changes · failed` |
| Declined | `Patch declined` | `File changes · declined` |
| Missing/conflicting outcome or identity | `Patch unconfirmed` | `File changes · unconfirmed` |

A single file uses singular wording. Failed/declined/unconfirmed groups show diagnostics and known paths without presenting candidate hunks as completed edits. Failure does not prove that no partial edit occurred, and completion does not verify today's filesystem.

Inputs and outputs are tool activity: press `t` to show them. Executable inputs over 20 lines or 2,000 bytes become `exec · input` markers with full `Tool input` details. Correlated outputs use `exec · output`; associated successful patch results use `apply_patch · output`. Code is displayed, never executed, and code/diff details bypass Markdown interpretation. Copy, find, and raw-view controls work there too.

These are display changes: reopening existing archives is enough. Raw bytes, plain/Markdown exports, and global search indexing do not change. See [display implementation](../architecture.md#tool-result-display-show-vs---tui) for event normalization and associations.

## Names, labels, and merge behavior

Names and project labels are trimmed, nonempty valid UTF-8 without control characters, limited to 120 Unicode code points. Known credential patterns are redacted before storing this metadata. Duplicates are allowed; the UUID remains the identity. CLI `--clear`, or an emptied TUI editor, restores the current imported value.

A name overrides the imported title throughout CLI, MCP results, and TUI. It does not rename the source agent's session. Labels replace paths for explicit project filtering but leave restore/resume locations and default MCP path scoping unchanged. Edits affect one UUID, not its parent or children. Reassigning a session can remove it from the current filtered list.

Titles and project assignments survive import growth, reindex, compact, rekey, and merge; deleting a session deletes its overrides. Clear operations persist as tombstones so they propagate through merge. On overlap, transcript size wins independently of metadata: the latest title edit/clear and latest project edit/clear each win, with timestamp, machine ID, and deterministic value tie-breaks. This permits a title change on one machine and project change on another to survive together.

Merge treats the source as another machine's data. A session whose ID is not a plain file name, or begins with `-`, or whose stored location is not one Claude project directory name (for Codex: that session's rollout file under `sessions/` or `archived_sessions/`), is reported as an error and not merged; the rest of the source still merges. `restore` and `resume` apply the same checks to sessions already in the vault. For a Claude session with an unusable location, `restore --output <dir>` still works. `resume` does not start Claude Code in a recorded project path inside Claude Code's own projects directory unless you pass it with `--dir`. Merging still imports the source's transcripts as they are: only merge vaults you trust to resume from.

Older vaults lacking metadata contribute no edits. Older capy binaries may omit metadata when merging from a newer vault; upgrade and rerun merge to carry it. `merge --project` now selects the source's effective project, not its rollout-location hint. The source must be writable because merge checkpoints it before reading; the destination can tolerate a concurrent server sweep. See [metadata reconciliation](../architecture.md#session-project-assignments) and [archival paths](../architecture.md#archival-paths).

## Environment and maintenance

| Variable | Purpose |
| --- | --- |
| `CAPY_VAULT_KEY` | Required vault passphrase in the actual launch environment. |
| `CAPY_VAULT_PATH` | Database path; per-invocation `--path` wins. |
| `CAPY_VAULT_SWEEP_ALL` | Any nonempty value enables startup import across all projects. |
| `CAPY_VAULT_MERGE_KEY` | Source merge key; `--key` wins, otherwise fallback is `CAPY_VAULT_KEY`. |
| `CAPY_VAULT_NO_COMPRESS` | Any nonempty value writes new blobs raw; `compact` refuses to run. Intended for debugging/benchmarking. |
| `CAPY_MACHINE_ID` | Override stable import/merge machine identity, for example in CI. |
| `CLAUDE_CONFIG_DIR` | Override Claude discovery/restore root. |
| `CODEX_HOME` | Override Codex discovery/restore home, default `~/.codex`. |

Machine identity otherwise comes from `$XDG_CONFIG_HOME/capy/machine-id` (default `~/.config/capy/machine-id`), generated if missing. Failure to persist it logs a warning and uses a derived hostname/user identity. Copying a vault does not change this machine's identity.

Run scheduled imports in an environment that supplies the vault key; setting it in an interactive shell alone may not configure a scheduler. Imports cannot recover files deleted before they were archived.

Checkpoint before copying a vault, and prefer merge to replacing another machine's archive. Stop attached processes before key rotation. `rekey` requires a new environment key different from the prompted old key and leaves an old-key backup unless `--remove-backup` is used. Neither deletion nor that flag promises secure erasure. `compact` reclaims older uncompressed storage; stop MCP first.

Storage is encrypted, compressed where useful, and has no automatic expiry. The per-row encoding and reader-version guards are described in [vault storage](../architecture.md#blob-compression--storage-encoding); use `stats` for size rather than assuming a fixed monthly growth rate. The [reader-version contract](../architecture.md#reader-version-min_reader_version) prevents unsupported older binaries from opening newer vault formats.
