# Reading archived conversations in the vault TUI

[Issue #175](https://github.com/serpro69/capy/issues/175) · [Implementation plan](implementation.md) · [Tasks](tasks.md)

A developer reopening a coding session wants to recover what they asked, what the assistant learned and which files changed. Today a command can occupy more screen space than the answer. Ordinary releases also show table syntax and emphasis markers literally. The reader should open directly on the conversation, with the evidence behind it one search or shortcut away.

This is a recurring local workflow for Claude Code and Codex archives on Linux and macOS. The unit of work is an open transcript, including multi-megabyte sessions. A reader may enter via list, global search or direct show, visit nested transcripts and return repeatedly. No layout work is needed for the rest of the vault.

## Acceptance criteria

- In a normal opening, zero tool calls, command inputs or results appear by default. User and assistant Markdown renders in a standard release. Edit outcomes and subagent launches remain visible.
- Every decoded user prompt is reachable from the outline. Every local exact or fuzzy match is reachable without changing a filter, including matches in hidden elements and collapsed details.
- Common interactions complete within 100 ms on the 10,000-line workload. The [measurement protocol](implementation.md#performance-and-evidence) defines the timed paths and separate reflow observations.
- Existing archives work without migration, reimport or reindexing. CLI exports, MCP output, global indexing, raw inspection and keyboard workflows retain their contracts.

## What the reader sees

```text
 Codex · Authentication middleware                  Turn 7/24 · 32%
 ──────────────────────────────────────────────────────────────────
 ╭─ You · 14:32 ──────────────────────────────────────────────────╮
 │ Can we simplify the authentication middleware?                 │
 ╰────────────────────────────────────────────────────────────────╯

 · I'll check how the handlers validate tokens.              14:32
 ▸ 3 files changed (+42 −87)

 ● The handlers now share one validation function.           14:35

   Check                  Result
   ─────────────────────  ──────────
   Regression tests       124 passed
   Duplicate checks       Removed

 ──────────────────────────────────────────────────────────────────
 t tools off   d edits on   p progress on   m Markdown   ? help
```

Prompts provide landmarks with a subtle border or background. Preserve the queued indication. Assistant responses use the available width without repeated role headings on consecutive responses. Dim progress and system text. Distinguish roles, focus and failed outcomes even without color. Show recorded times as local HH:MM where space permits. Omit missing times.

Keep title, platform and existing project/path information available. Show the turn containing the top reading row and progress through the current visible layout. Indicate preamble before the first prompt and omit the counter for promptless sessions. On narrow screens shorten the title and drop optional metadata first. Reserve a compact footer for mode indicators and help. Prioritize active input, status or dialogs in very small terminals.

## Transcript and identity

Use the existing [platform decoders](../../../adr/031-transcript-model-seam-and-multi-platform-vault.md). Keep an unfiltered ordered series of viewer messages per open transcript. Each display element has an identity derived from transcript scope, original message ordinal and constituent part or detail. Filtered ordinals and row positions change as the reader navigates.

- Each human entry, including a queued prompt, starts one turn through the next prompt boundary. Preamble content remains accessible. Turns and outlines belong to the active main, child or sidecar transcript.
- Preserve ordered assistant prose, calls, executable inputs and launch points even when a call occurs between two pieces of prose. Hide empty assistant shells. Only explicit Codex assistant `commentary` is progress. Final, absent and unknown phases and unclassified Claude prose keep ordinary styling. Hiding progress affects prose alone.
- A Claude reconstructed Edit/Write diff and a Codex recorded edit are edits. A failed, declined, unconfirmed, empty or incomplete Codex edit remains an edit even without hunks. Preserve existing diagnostics and completion rules. An ordinary patch call or output alone does not prove a change.
- Keep source-line provenance, subagent bindings, summary and body fields, and original byte offsets. Multiple messages can share a source line. Existing sidecar mapping and [exact captured session IDs](../../../adr/038-complete-session-id-wins-over-prefix.md) govern which transcript opens.

## Visibility and grouping

Preferences follow the reader across sessions and subagents during one TUI invocation. Expansion, focus, temporary reveals and scroll positions belong to one frame. An explicitly opened detail always shows its contents even with its category hidden.

| Key | Initial state | Action in the transcript |
| --- | --- | --- |
| `t` | Hidden | Cycle hidden → grouped → full → hidden |
| `d` | Shown | Toggle edit markers |
| `p` | Shown, dimmed | Toggle explicit progress |
| `s` | Hidden | Toggle decoded system messages |
| `T` | Shown | Toggle timestamps |
| `m` | Rendered | Switch Markdown and plain text |
| `?` | Closed | Show or dismiss contextual help |

Hidden tools leave no placeholder, command summary or empty header. Grouped mode replaces a consecutive run of ordinary tool activity with a focusable row such as **12 tool calls · 5 reads · 3 searches · 4 commands**. Count invocations once, including calls with a separate input marker. Results never increment call counts. Use structured names and generic labels for unknown tools. Give result-only groups a result count. Prompts, prose, edits, system entries and subagent launches break runs even when filtered. Never move a result across an intervening message to pair it.

Enter or a click toggles one group in place. Its header remains available to close it. Expansion shows the same members as full mode. Full mode keeps existing compact summaries, inline results and expandable long or excluded payloads. Preserve the over-20-line or over-2,000-byte thresholds and special output and diff rules. Edit and launch markers stay separate. A transcript with no visible elements shows a small empty state with toggle hints.

## Layout and rendering

Use **structured transcripts with cached layouts and visible-row composition**. Compute exact heights from rendered rows.

1. Derive visible elements from ordered source data, preferences, local expansions and temporary reveals.
2. Lay out changed or newly needed messages. Cache immutable rows by owning element, effective width, rendering mode and style or content variant. Keep one working width and mode per frame. Drop superseded variants and release discarded frames. Focus and selection affect only painting.
3. Maintain visible row ranges and marker positions. Compose the viewport from intersecting rows. Avoid rebuilding a transcript-sized string for focus changes. Each display row occupies one terminal line.
4. Capture the reading element and its offset before reflow. Preserve the exact offset for an unchanged layout. When rows change, restore the element and clamp its offset. If hidden, use the nearest preceding visible element, then the following one. Clamp at the bottom. Keep marker focus and search occurrence distinct from reading position.

Glamour ships in the normal FTS5 build. Use minimal margins, clear headings, emphasis, inline code, aligned tables and highlighted fenced code. Display Mermaid as source. Keep tool input, results, system content and diffs out of Markdown. Render complete prose together when possible. Preserve fences, lists and reference links across text parts. When visible activity interrupts a Markdown construct, use literal prose for the affected message to preserve order. A renderer failure shows escaped readable source and a bounded diagnostic.

Wrap prose. Preserve wide code and tables as horizontally scrollable content. Pan the first visible overflowing region from the viewport top using `h` and `l`, reset with `0`. Show an overflow cue. Surrounding prose stays fixed.

## Navigation

| Keys | Behavior |
| --- | --- |
| `{` / `}` | Previous / next prompt |
| `(` / `)` | Previous / next recorded edit, temporarily revealing hidden edits |
| `[` / `]`, Shift+Tab / Tab | Previous / next visible openable marker |
| `o` | Searchable prompt outline |
| Enter | Toggle focused group, open marker or accept overlay choice |
| `v` | Existing raw view of the containing archive |
| `j` / `k`, paging, `g` / `G` | Existing scrolling and boundary actions |

Turn and edit jumps wrap. Retain a logical target when the last page is clamped so consecutive jumps advance. Empty categories leave the position intact. Keep ordinary marker navigation relative to visible focus or the viewport. Tool details have no independent turns.

The outline starts on the current turn, with chronological numbers and compact previews. Match the full prompt using existing fuzzy matching, retain chronological order and keep the chosen row in view. Duplicate prompts remain distinct. Enter or a click jumps to the source prompt. Esc restores the opening state. Help lists contextual actions, including mouse and copy behavior. Input fields consume printable shortcuts. The list retains its own `s` binding. Existing quit, metadata, restore and resume behavior remains available outside overlays.

## Search and temporary reveal

Search the same complete parsed fields as today, including collapsed summaries, hidden bodies and reconstructed diffs. Synthetic group counts, timestamps, chrome, raw-only records and unopened descendants stay outside local search. Preserve case-sensitive literal `/`, overlapping matches via `n` / `N`, fuzzy line selection via Ctrl+F and the existing plain-text find label. Keep the selected occurrence stable through resize and raw return. Choosing a fuzzy hit replaces exact find.

A hidden match exposes just the required element and context. Open a collapsed body in the existing replaceable detail frame. A temporary reveal never changes a preference or permanently expands a group. Advancing replaces the previous reveal. Explicit group expansions survive. Cancelling a draft restores the prior query, target and offset. Clearing an accepted search restores the preferred rendering at the selected message, retaining the reveal until the reader leaves it. A search-opened detail remains open on clear. Back unwinds its owner as in the [existing search contract](../../../reference/vault.md#viewer-search-and-navigation).

Direct edit jumps and global search use the same temporary reveal policy. Global search supplies a transcript and physical line, sometimes shared by several elements. Use existing source-anchor precedence and expose matching line context where represented. Global hits cannot promise exact byte matches. Preserve the existing fallback for decoder-omitted records. Use `v` to inspect the original archive.

## Mouse and clipboard

Mouse reporting defaults on. `--no-mouse` on TUI launches leaves selection to the terminal. Wheel events scroll the active view. A stationary click opens or toggles the intended marker or accepts an outline row. A drag never activates a marker. Modal input blocks actions on underlying content.

Dragging across transcript or detail rows selects displayed text. Track grapheme boundaries and display cells through clipping, horizontal offsets, wrapping and wide or combining characters. Scroll at the edge while dragging. Preserve the highlighted range through ordinary scrolling. Clear it on a new click, target or layout change, including resize. A completed nonempty drag automatically requests one copy on release. A simple click or interrupted drag sends nothing.

- With a selection, `c` repeats the selected displayed text. Preserve displayed line breaks and meaningful spaces. Exclude padding, borders, focus and highlight decorations and terminal style sequences. Never include filtered content outside the displayed range.
- Otherwise `c` copies the original decoded message at the viewport top, including Markdown syntax. For mixed assistant prose copy the ordered prose without injected command summaries. On a tool or edit detail copy the underlying detail. A synthetic group header has no message body. Offer an expansion hint there.

Use existing local OSC-52 delivery. Report that a copy was requested, surface write failures and avoid claiming that the terminal accepted it. Archived content can contain secrets. Document automatic copy and the opt-out. Escape untrusted terminal text and ensure only application styling and intentional clipboard operations generate terminal controls.

## Assumptions

- A single working layout per frame plus reusable rows can meet the interaction budget. Measure first reveals and repeat toggles.
- Full active layouts are practical for multi-megabyte sessions. Check retained memory after repeated width changes and nested returns.
- Terminal coordinates identify displayed grapheme boundaries reliably. Verify with styled Unicode and an actual terminal.
- Complete prose rendering preserves Markdown across ordered parts. Exercise split fences, lists and reference definitions with calls hidden and visible.

## Not Doing

- Persistent preferences would add configuration and storage for per-invocation choices.
- Storage, index, CLI export and MCP format changes would extend a local display change into unrelated consumers.
- Exact visual parity with each agent would couple the reader to different upstream interfaces.
- External renderers and network services would expose archived content outside the local reader.

## Rejected Alternatives

- **Extend the eager viewer in place (A).** Replacing the full viewport still joins and scans every line even on marker focus. Shared structured identities are needed across visibility, search and copying.
- **Virtualize all layout (C).** Unmeasured rows complicate exact jumps, bottom clamping and off-screen selection. No comparative measurement establishes a need for that cost. Reconsider only if profiling identifies a concrete limit.

The [implementation plan](implementation.md#deferred-work) records deferred UX ideas separately.
