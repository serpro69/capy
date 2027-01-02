# Implementation plan for the vault conversation reader

[Design](design.md) · [Task list](tasks.md) · [Review record](review-resolution.md) · [Issue #175](https://github.com/serpro69/capy/issues/175)

The original design reviews were consolidated in `c5bea62` (“Resolve the vault reader design reviews for #175”). Start from the current tree, retaining the terminal safeguards from `5600310` (“Guard vault clipboard writes and Markdown terminal output”) and the follow-up handling of stale clipboard errors. Use the actual pre-implementation revision for performance comparisons. Unqualified TUI filenames refer to `internal/vault/tui/`. The transcript model and decoders live one directory above it. Suggested new filenames are illustrative.

| Stage | Deliverable |
| --- | --- |
| [1–4](#1-paint-marker-focus-on-visible-rows) | Establish a baseline and preserve source identity through display and copy. |
| [5–10](#5-hide-system-text-and-reveal-local-hits) | Filter and group activity while keeping hidden search results accessible. |
| [11–16](#11-reflow-without-blocking-navigation) | Prepare layouts off the UI thread, render wide content and navigate by turn. |
| [17–18](#17-ship-markdown-by-default) | Change release linkage and verify the keyboard reader. |
| [19–24](#19-route-wheel-events) | Complete and verify the optional second delivery with mouse support. |

Start each change with a behavioral test. Keep CLI and storage tests independent of viewer layout. Use the [performance protocol](#performance-and-evidence) from the first task onward.

## Starting points

- `internal/vault/transcript_model.go` defines decoded entries. The Claude and Codex decoders feed scanner, exports and viewer separately. `internal/vault/transcript.go` builds viewer messages. `internal/vault/transcript_inputs.go` currently mixes call summaries with prose. `internal/vault/transcript_changes.go` preserves recorded change outcomes. Keep display decisions downstream of decoding.
- `app.go` owns the store, modes, metadata editors, child sessions, clipboard and action dispatch. `viewer.go` owns the active reader. `viewer_targets.go` stacks local sidecar and tool frames. `raw.go` suspends the reader. Preserve exact session checks and deferred restore/resume.
- `find_text.go` indexes original fields. `find_render.go` tracks wrapped byte ranges. `viewer_find.go` schedules one running and one replaceable pending request. Immutable snapshots cross worker boundaries. Only Update may publish results. Preserve scope epochs, query and layout revisions, cancellation and the distinction between selection and reading position.
- Keep a complete ordered slice of canonical messages per scope. Add viewer-only metadata and references into message fields where needed. Reuse decoded text and call identifiers. Avoid copying large bodies, storing raw JSON a second time or scraping strings beginning with arrows. A filtered row index always refers back to canonical ordinals.

### Position and ownership rules

| Need | Stable reference | Rule |
| --- | --- | --- |
| Global search | Session, sidecar and physical entry line | Resolve on canonical entries before filtering. A line can identify several elements. |
| Local search | Scope, message ordinal, summary/body and original byte range | Preserve the unfiltered corpus, including current summary and body multiplicity. |
| Display and navigation | Scope, canonical owner and part or linked detail | Index actual display order separately. Do not binary-search a reordered list by canonical ordinal. |
| Reading position | Display element and row delta | Restore within the element, clamped to its new height. A synthetic group maps to its first member when leaving grouped mode. |
| Drag selection | Frame, applied layout and displayed cell boundaries | Discard a range if the mapping changes. A scroll alone changes only the window. |

`app.go` holds one preference set for the invocation. Give the active frame a value snapshot. Local frames own expansion, temporary reveals, pan and focus. Invalidate stale layouts on return if either width **or preferences** changed. Check `restoreTarget`, `resumeViewer`, `cancelFind` and `clearFindAt`, which currently have width-based shortcuts. Never replace the canonical slice with visible messages.

## 1. Paint marker focus on visible rows

Before changing the measured path, freeze the raw companion inputs and record the baseline in [Performance and evidence](#performance-and-evidence). This can use a separate checkout of the recorded base. Input generation must work without future viewer fields.

In `render.go` and `viewer.go`, replace normal marker repaint through `focusedContent` and whole-transcript `SetContent` with slicing the prepared layout, then painting focus on the visible row. Today even one focus movement copies and joins all rows. The pinned [Bubbles viewport](https://github.com/charmbracelet/bubbles/blob/v1.0.0/viewport/viewport.go#L124-L133) splits the replacement and measures every line. Follow `findViewport` for the visible loop.

Keep current scrolling and viewport content installation on load in this task. Precompute marker counts once. Render an immutable base plus a screen-sized focus overlay.

**Step → verify:** Exercise marker movement on and off screen, including the last page. Instrument content installation in the focus test and assert zero full replacements after load.

## 2. Scroll and restore prepared rows

Use one authoritative total row count and vertical offset per active presentation. Normal scrolling, page steps, percentage, clamping, marker visibility and bottom jumps must consult the prepared layout even if the viewport no longer contains every line. Audit `viewer.go`, `viewer_targets.go` and `viewer_find.go`, including the saved `normalVP` in `runFindRequest`. Remove the need to join and install a full normal document for focus, scrolling or restoration. Keep the plain find projection’s own row bounds until Task 5 adds filtered rows. Leave raw mode independent. Retain immutable base rows and frame snapshots, modifying only screen-sized scratch rows.

**Step → verify:** Move focus on and off screen, scroll past focus and return from child, sidecar, find and raw. Check exact same-width offsets including a clamped last page, and no full render or whole-content installation on ordinary focus. Exercise `marker_nav_test.go`, `viewer_targets_test.go` and existing find return cases.

## 3. Keep assistant prose and calls distinct

Keep three concerns separate.

1. **Canonical fields.** In `internal/vault/transcript_inputs.go`, extend `assistantBodyAndDetails` to retain ordered text and call descriptors while composing the existing body. Store byte spans into the original fields, call names and links to appended input or launch details by occurrence. In `internal/vault/transcript.go`, preserve launch-only entries, sidecar-count mapping and messages without descriptors. Do not serialize display metadata in compatibility fixtures.
2. **Physical order.** Record the physical line at Codex `attachCall` for function, custom and web calls. Use a viewer-only field on `ToolCall` in `internal/vault/transcript_model.go` with absence distinct from zero. Preserve the decoder's open assistant slot across edit events. Sort the display index by entry line for prose, outcomes and results, by call line for invocations and linked input or launch markers, and by original occurrence for ties. Claude uses merged snapshot order. Keep scanner, export and global FTS anchors unchanged.
3. **Copy.** In `viewer.go` and `app.go`, resolve the top row through its owner, including structural rows. Prose copy omits injected call summaries. A call row copies its decoded summary or linked input, a result or edit marker copies its underlying body, and a detail copies the full detail. No copy action consults a synthetic row index as a message ordinal.

For prose, start with the ordered text parts joined by a single newline and retain boundary offsets. Promote a boundary between ordinary prose parts to a blank line for display and copy. Keep the single separator within a continuous structure such as a fence, table or list. If uncertain, retain the original separator. Use the same join for plain and styled modes. Do not modify canonical search fields. A literal arrow in prose is text.

Accepted exception (maintainer, 2026-12-22): the join tracks block constructs only. A link, emphasis or code span split across two text parts gets a blank line. No assistant message with more than one text part was found in local Claude or Codex archives. See [Task 3](tasks.md#task-3-keep-assistant-prose-and-calls-distinct).

**Step → verify:** Exercise text → call → text, split fences, paragraph breaks, launch-only and call-only entries, repeated or missing IDs and long executable input. Reproduce `TestCodexFileChangeLegacy_AnchorsAndWarnings` with both custom and function calls. Verify A → edit → B on screen, and check scanner and export parity.

## 4. Recognize all edit outcomes

In `internal/vault/transcript.go` classify every `viewerToolMessage` result with `Entry.Diff` as an edit, including Codex successful eventless patches. In `internal/vault/transcript_changes.go` do the same for every recorded change state. Retain `Diff` for rendering hunks. Keep ordinary failure and success outputs as tool activity even when a separate recorded change exists. Never infer an edit from a command name.

**Step → verify:** Exercise the existing `apply_patch_success` and failure fixtures from `internal/vault/codex_consumers_test.go`, Claude Edit/Write and all recorded outcomes. Assert exactly one outcome marker per recorded event.

## 5. Hide system text and reveal local hits

Introduce the visibility projection with `s`. Derive visible ranges, marker order and reverse lookup from the complete ordered display index. Save the top element plus row delta and focus before changes. Handle empty projections. If an owner disappears, prefer its visible group header, then the preceding visible element, then the following one.

### Find projection

Keep `buildFindCorpus` and its canonical ordering. In `find_render.go`, map the original summary/body spans into visible plain rows. A line in a mixed field maps to its own part. Use a reverse map for row → element → canonical position. Replace ordinal-based row searches in `findReadingAnchor` and `positionForRow`. Retain binary search on ordered corpus hits. A hit in call B of A → edit → B must scroll past the edit even though both calls share an assistant entry.

Select the occurrence **before** looking up a visible row. Keep one temporary reveal per active scope. A match in a collapsed message's summary or body uses the existing replaceable tool detail. A filtered inline match reveals the matching element, including inside a collapsed group, without changing stored expansion. Exclude group labels from the corpus. Preserve empty-query fuzzy point anchors as well as matched spans.

### Restoration

Include the applied visibility and reveal identities in presentation reuse checks. Scope and width alone cannot validate the owner projection. A change of filter while find is committed keeps the selected occurrence visible, even if the category just became hidden. Keep plain presentation until clear. Once `m` is available, it affects the next normal view.

Cancelling a draft restores the saved target, query, reveal and anchor. Clearing an accepted search keeps the selected element accessible in normal mode. Retire a reveal when superseded by navigation, explicitly made visible, or scrolled fully off screen. Re-anchor before removing it. Resize and status changes alone do not dismiss it. Retain the existing distinction between manual and search-selected detail returns in `viewer_targets.go`.

**Step → verify:** Exercise hidden system hits, exact and fuzzy selection, cancellation, clear, visibility changes at the same width, stale results, an empty projection and child or raw return. Add mixed-call and group cases when those controls land.

## 6. Open hidden global results

For global jumps, resolve `jumpTo` against canonical source groups before applying filters. Preserve `SourceAnchor` and last-same-line fallback. Temporarily expose the represented group if the line alone cannot distinguish prose from a hidden call. Distinguish an actual search hit at line zero from a normal open, which must show no automatic reveal. Reuse the selected main or sidecar source. In `app.go`, carry an explicit jump through `showSession` instead of relying on `line > 0`. For an exact source group, open the chosen collapsed message as a detail with its parent saved. If an omitted record maps only to a preceding group, anchor near the nearest visible row without exposing or opening that unrelated group. No new FTS query.

**Step → verify:** Open a hidden global result in a main session or sidecar. Cover line zero, duplicate line anchors, ordinary list opening and a decoder-omitted record.

## 7. Read without commands

Show a compact `t tools off` or `t tools full` hint immediately, even before the full help overlay. Use ordered descriptors to hide calls, results, associated input placeholders and successful patch output. Keep launches and edits independent. For hidden tools render the prose from Task 3 once. Keep visible calls out of Markdown even in the existing tagged build. For visible interleavings use literal ordered text when rich rendering cannot preserve structure across the interruption. A trailing call can follow an intact rendered message. Map a matching byte range in a mixed field back to its specific call or prose. Keep a call's canonical placeholder searchable even when the display uses only a linked marker. A find hit on the placeholder exposes its original plain field. The linked input body still opens as a detail. Full mode retains the existing collapse policy. A tools-only view may be empty. Keep find, `t`, help when available, raw inspection and back usable even then. Provide hidden and full views first, inserting grouped between them in Task 8.

**Step → verify:** Default to zero tools on both platforms even for a tools-only transcript. Test first and repeated toggles, reference links and fenced blocks split by calls, no duplicate headers, visible subagents, hidden result hits, search-opened details, raw return and copying. Verify a mixed assistant message never flows command summaries into a paragraph. Existing tests specifically exercising tool presentation should select full mode explicitly and retain their original assertions.

## 8. Expand a group

Build runs in the physical display order from Task 3 before filtering in the visibility projection. Use first and last member identities as the local group key. Count calls from descriptors, with structured read, search and command breakdown using the [exact name mapping](design.md#visibility-and-grouping). Include other calls, use singular and plural labels, and drop the breakdown before clipping the total. Keep input details and results in source order without recounting calls. Provide an expandable fallback for output-only runs. Paint a single-line escaped header and toggle it through the same marker dispatch as keyboard Enter. Preserve focus on the header. Group headers are synthetic. Keep them navigable but out of the search corpus and whole-message copy. Resolve focus by group identity across toggles. Retain individual marker behavior inside expanded groups.

**Step → verify:** Cycle `t` through all three states. Test unmatched results, linked inputs, two independently expanded groups, search reveals, unknown tools and shell-wrapped searches. A → edit → B must yield two groups. Test a boundary hidden by `s` now. Check hidden edits and progress in Task 17 once `d` and `p` are present.

## 9. Filter edits independently

Route `d` to the independent edit class in `visibility.go` and `viewer.go`. Keep open details readable. A filter never reclassifies an outcome or changes group boundaries.

**Step → verify:** Cross the available tool modes with edits on and off, including successful eventless Codex and failed structured edits. Verify search can still reach each hidden detail. Repeat with grouped mode in Task 17.

## 10. Style and filter progress and times

In `internal/vault/codex_types.go` read the optional assistant phase. Carry explicit commentary through `codexSlot` and final assistant emission in `internal/vault/codex_decoder.go` to `Entry` in `internal/vault/transcript_model.go`. Preserve behavior for absent, unknown and malformed optional values. Decode the optional value independently so a wrong JSON type cannot drop the entire assistant message. Keep Claude snapshot merging unchanged. Forward `Entry.Timestamp` and progress metadata to viewer messages in `internal/vault/transcript.go`. Keep presentation metadata out of serialized compatibility fixtures and test it directly. Preserve original golden outputs for scanner and exports.

Render subdued progress and local times, with `T` controlling timestamp visibility. Use a recorded owning entry time once. Never synthesize a missing timestamp. Use root application preferences. Apply `p` to explicit commentary prose only, including in mixed entries. Keep calls accessible when progress is hidden. Update the compact hints.

**Step → verify:** Open Codex commentary, final and missing-phase messages plus Claude queued messages. Check times, omission, dimming, mixed prose and calls, and `p` and `T` across a child round trip. Scanner, export and golden parity remain intact.

## 11. Reflow without blocking navigation

Use one running job and one replaceable pending request for the active viewer. Extend the `viewer_find.go` scheduling pattern to normal layouts. Tag work by purpose, frame epoch, source, preferences, effective width and revision. Let the root Update retire every completion, including discarded ones, before scheduling the latest eligible request. Keep request inputs immutable. Never install a result while its frame is suspended. Cancel between messages and during long scans. A renderer call already in progress may finish, so check its revision again before publication.

| Event | Applied frame and pending work |
| --- | --- |
| Open main, sidecar, child or detail | Never reuse another target’s rows. Show a loading state until the first escaped, filtered plain layout is available. Resolve any requested global jump with that layout. Enrich only at a measured width. |
| Resize or switch rendering | Keep clipped usable rows while preparing replacements. Height-only changes clamp the live offset without rebuilding rows. |
| Filter change | Immediately exclude newly hidden rows from painting, focus and copy. Reuse current rows and prepare any new text as plain content first if rich layout is slow. |
| Scroll during reflow | Apply at the current reading element, row delta and focus. Explicit jumps after submission take priority over the job's initial anchor. |
| Find, cancel, clear or return | Preserve the desired normal layout independently of find. Reissue it if necessary when leaving plain find or restoring a suspended frame. |
| Error | Keep the last usable layout for the same target and visibility or show escaped source. Report failure without exposing transcript text. Keep back and quit usable. |

Handle direct launch in `app.go`, where the first terminal width can arrive after model construction. Audit `loadSession`, `pushTarget`, `restoreTarget` and `runFindRequest`. None may synchronously run Glamour from Update. Keep independent raw formatting and exact child resolution intact.

**Step → verify:** Hold a worker through two resizes, scroll, find, a preference change in a child and same-width parent return. Reorder stale completions. Check the first and final frames, worker retirement, correct hit and reading positions, cancellation, failure and quit.

## 12. Reuse layouts when switching modes

Exercise `m` in the tagged build until Task 17. The ordinary build still shows plain text and omits the unavailable switch. Keep one active variant per owner, keyed by source identity, content or part composition, width, mode and relevant styles. Reuse immutable rows for unchanged owners. When a call becomes visible inside prose, invalidate any affected joined document. Reuse a cached layout only when the composition, owner and formatting match, including after returning from a child. A hidden element can retain its current variant. Drop superseded widths and release all data on source replacement, including when the UUID is unchanged.

Workers build private results from immutable snapshots. Publish only current entries on the model side. Keep transient old rows only while displayed or referenced by a live transaction. Preserve source whitespace, terminal resets and cell alignment. Remove renderer-added right padding before caching, with a compact copy when a substring would otherwise retain the entire padded allocation.

**Step → verify:** Count rendering calls for unchanged owners during repeated toggles. Check a composition change, mode switching during find, stale work, resized parent restoration, replaced content with the same ID and retained memory after nested returns.

## 13. Pan intact code and tables

Implement the [wide content policy](#wide-content-policy) upstream of wrapping in `render_glamour.go`. Keep overflow text and region identity in `render.go`. In `viewer.go` maintain one cell offset per overflowing region. Each `h` or `l` moves all regions intersecting the viewport by one cell, independently clamped against each region's widest row. Reset visible regions on `0` and invalidate offsets on layout replacement. Clip between graphemes, balancing styling. Reserve space for cues before computing pan bounds. Ensure the last grapheme can be brought fully into view whenever it fits the available cells. Keep tabs consistent between measurement, display and selection. Exclude overflow indicators from selection. Plain source and find retain their existing wrapping. Keep raw mode separate.

**Step → verify:** At 40 columns exercise a space-separated code line, a punctuated line and a five-column table with labelled headers and final sentinel. Place two different overflow widths around normal prose on a single short page and again on a clamped last page. Reach both ends, verify independent bounds, reset and unchanged prose. Verify large-fence bypass by instrumenting the rich renderer.

## 14. Style the conversation

Use `styles.go`, `render.go` and `render_glamour.go` for the [approved layout](design.md#what-the-reader-sees). Derive heading, timestamp, progress, inline code and syntax-token colors from the terminal's ANSI 16 palette. Avoid hard-coded background assumptions. Retain weight, spacing, role and focus cues without color. Keep user borders separate from owned text. Use available width after chrome. Avoid repeated assistant headings. Keep commands and diagnostics literal.

**Step → verify:** Compare a fixed conversation with the design at 100×30 and 40×9, in light, dark and colorless terminals. Check prompt boundaries, queued status, adjacent responses, compact progress, available footer hints and intact syntax.

## 15. Jump by turn and edit

Derive prompt and edit targets from canonical messages once per scope. In `viewer.go` and a small `navigation.go`, resolve `{}` and `()` from the logical target or reading row. Wrap in source order, including when the last page clamps several targets to one offset. Manual scrolling re-establishes the reading anchor. Use the temporary reveal for hidden edit jumps. Keep `[]` limited to visible openable markers. Add turn and visible scroll progress to `header`, keeping original metadata accessible. For an edit jump, focus the destination marker so Enter opens it. For a prompt jump, indicate the destination when clamped. Clear committed find with the explicit jump as its restoration anchor. A later clear result cannot restore the previous match. Exclude prompt and edit jumps in tool-only details.

**Step → verify:** Exercise preamble, promptless, queued, consecutive and identical prompts, hidden failures, off-screen focus, bottom clamping and return from child sessions. Confirm help or navigation keys typed in an editor never navigate. Include a jump to and from an eventless Codex fallback diff with `d` off. Use the cross-mode check in Task 17 for grouped navigation.

## 16. Browse prompts and help

Add `outline.go` alongside `find_picker.go`. Reuse `matchFindFuzzy` with its folded query and size bound over full prompt text. For an empty query list every prompt directly, since `matchFindFuzzy` returns no spans for an empty query. Keep original turn numbers and ordering. Flatten and escape previews, truncate by display cells and reuse picker window logic. Start on the current logical turn or first prompt. Show clear empty and no-match states. Keep a snapshot for Esc, including active search. Enter uses Task 15's jump. The overlay owns its input and consumes underlying actions. Keep Ctrl+C behavior. Match the existing 256-rune editor bound and disable the widget's external clipboard shortcut as in `startFind`. Handle arrows, paging, Enter and Esc before forwarding printable input. During pending filtering, ignore acceptance of obsolete results.

Add scrollable contextual `?` help and compact settings in `viewer.go` and `styles.go`. Retain only essential hints at narrow widths. Use root routing in `app.go` to honor existing confirmation dialogs, editors and search before viewer actions.

**Step → verify:** Find a term beyond a truncated preview, jump to the second identical prompt, cancel over a committed match, resize a scrolled picker, and exercise help in monochrome and short windows.

## 17. Ship Markdown by default

First run the [startup comparison](#startup-comparison) with the last plain and tagged builds. Then remove the mutually exclusive build constraints in `render_default.go` and `render_glamour.go`, retaining a single runtime dispatch. Preserve width-bound renderer reuse and synchronization. Keep the plain path for `m`, unsupported roles, unavailable width and rendering failure.

Update `go.mod` commentary, `Makefile` and `.github/workflows/ci.yml`. Make `build-glamour` a compatibility alias for the regular build. Replace the guard excluding Glamour with coverage for both rendering modes in the default FTS5 build. Keep race and vet coverage. Confirm `.github/workflows/release.yml` already uses the standard tags. Convert the tagged renderer tests and `reader_markdown_bench_test.go` to always run. Keep historical feature documents intact.

**Step → verify:** Verify the standard binary under the same release flags. Exercise headings, aligned tables, Mermaid source, mixed calls and a full `m` round trip. Rerun the [terminal safety checks](#terminal-safety-on-every-path). Check the cross-task cases here, after all filters and navigation exist.

- Cycle all three `t` states with edits and progress independently on and off. In A → edit → B, a hidden edit still separates groups. A hit in B lands after the edit in both plain and rendered return views.
- Exercise a successful eventless Codex patch, an unavailable diff and a failed patch through `d`, `()`, Enter, search, back and copy.
- Check a hidden progress boundary, two manually expanded groups, a temporary reveal and a same-width return with changed preferences.

## 18. Verify the keyboard reader

Run the [measurement protocol](#performance-and-evidence) and [repository checks](#24-release-verification) on the keyboard reader. Include only available interaction classes. Leave selection tests for Tasks 21–24. Verify new shortcuts, the three tool modes and search across edits, mixed messages and sidecars. Document keyboard behavior and release linkage in `README.md`, `docs/reference/vault.md`, `docs/architecture.md` and `AGENTS.md`. The keyboard reader may ship independently. Keep mouse reporting off until the full mouse increment passes. If shipping independently, complete the same applicable review and verification steps as the final task for this scope. Keep the feature in WIP until the mouse milestone is complete. This task does not publish a release.

**Step → verify:** Record fixture digests, performance decisions, hook observations and platform evidence, including missing measurements. Confirm no unimplemented mouse support is advertised.

## 19. Route wheel events

Declare `--no-mouse` for the three interactive entry points (list, search and show) alongside their TUI options. Pass it from the vault command in `cmd/capy/vault.go` through `runVaultTUI` to `tui.Options`. With the flag set, omit application mouse reporting. During development exercise mouse reporting through the program options in tests. Only enable reporting by default once Task 22 passes. Use [Bubble Tea cell motion](https://pkg.go.dev/github.com/charmbracelet/bubbletea@v1.3.10#WithMouseCellMotion) in `app.go`. Keep the existing terminal teardown for deferred actions.

Route wheel events to the topmost scrollable screen. Use list, global results, raw, viewer, picker and help scrolling without sending printable keys into editors. In `search.go`, render a window around the selection. Today `View` always starts at result zero, so moving just the cursor can put it below the visible rows. This already affects keyboard selection whenever the results outnumber the visible rows. The default limit is 20 results. The fix does not depend on mouse capture and can land earlier as a separate change. Apply the same window to wheel and keyboard movement, resizing and search refresh. Block underlying clicks during rename, project and deletion dialogs.

**Step → verify:** Exercise wheel events on each screen, including a scrolled result and a modal. Verify the opt-out on all three entry points.

## 20. Activate mouse targets

Derive hit coordinates from the same header, viewport, footer and overlay dimensions as View. A press and release over the same target without intervening drag invokes its normal keyboard action once. Track the original target, applied layout, visible window and press position. Motion away from the press, including a return to the same cell, cancels click activation. Drop pending clicks on new geometry, scroll, modal, scope or layout replacement. No mouse gesture triggers restore, resume or deletion.

**Step → verify:** Run each launch path with and without the flag, wheel through views, click an unfocused marker and a scrolled outline entry. Test press-drag-release over a marker, a resize between events and clicks behind a modal.

## 21. Copy displayed selections

In `selection.go`, hold an anchor and extent as absolute layout row and grapheme boundaries tied to the active frame and layout revision. Derive cells from the same escaped, clipped display runs used for painting. Keep content and decorations separate so a literal bracket or border in code survives. Exclude injected find brackets and ANSI styles. For each selected row use only its displayed slice, respecting horizontal clipping. Preserve displayed row breaks. Support reverse drags. Keep selection separate from exact and fuzzy selection and disable underlying drag dispatch while a picker or editor owns input.

Share the selection extraction path between nonempty left-button release and `c`. Route both through `Model.requestCopy` so terminal eligibility of stderr is checked independently of stdout. A missing or redirected destination produces a readable status with no OSC-52 write to either stream. Never auto-copy a raw message or an empty selection. Use one application-generated base64 OSC-52 request per action via `actions.go`. Surface write errors without logging payloads. A successful write is a request, never a verified clipboard update. Keep the highlight through copy status and scrolling. Do not reflow the selected content just to show status. `requestCopy` numbers each sent request, so a late failure from a superseded request cannot replace newer feedback. A failure of the latest request still surfaces after scrolling or other keys. A horizontal pan, modal, resize, newly applied layout or target change cancels selection and pending release. Ordinary vertical scrolling retains it. Count only actual selectable text toward a nonempty range. A selection consisting solely of decorations sends nothing.

**Step → verify:** Decode the captured clipboard sequence from a test writer. Compare selected text against actual clipped rows and whole-message copy against decoded source. Include mixed direction drags, wide and combining characters, ANSI styling, control escapes, diff and find views, empty clicks, repeated `c` and a failing writer. Exercise both copy paths with a PTY on stdout and stderr redirected to a file or pipe. Verify zero clipboard bytes and an unavailable status in each case.

## 22. Extend a drag beyond the viewport

Use a short repeating Bubble Tea command only while dragging at the top or bottom edge. Clamp scroll to the layout and extend the endpoint into each newly visible row. Tag ticks with drag identity and layout revision. Stop scheduling ticks on re-entry or reaching the scroll limit, retaining the range until release. Cancel the drag on a target or layout change or teardown. Stale ticks must never restart a drag or request a copy.

**Step → verify:** Drive deterministic tick messages across several screens in both directions. Scroll with an existing selection. Release once and assert one copy with all intervening displayed rows. After cancel, resize or child navigation, inject an old tick and release and assert no motion or write. Enable mouse capture by default in `app.go` only with passing wheel, click, drag and terminal destination checks. Verify `--no-mouse` leaves terminal selection alone.

## 23. Verify terminal delivery and document controls

Exercise a real terminal with synthetic Claude and Codex archives, a narrow pane, mouse drag beyond an edge, disabled capture and a terminal without clipboard support. A pseudo-terminal can verify emitted sequences but cannot confirm OS clipboard delivery. Record commands, outcomes, missing evidence and the performance table alongside the feature before closing. Do not include archived text or keys.

Extend Task 18's keyboard documentation with automatic copy on release, terminal destination checks, the mouse opt-out, terminal-dependent Shift+drag and capture effects outside transcripts. Verify that raw inspection and all keyboard shortcuts remain available.

**Step → verify:** Exercise terminal and redirected outputs, literal controls and the complete keyboard-only path on both release platforms.

## 24. Release verification

Follow [CONTRIBUTING](../../../../CONTRIBUTING.md) with both synthetic keys and isolated credentials. Use captured execution. Preserve Go caches and the installed compiler paths, including Rust, when isolating HOME. Use a capture deadline adequate for the full run. If the CLI package hits the Go test timeout, use the [CI package timeout](../../../../.github/workflows/ci.yml) of 20 minutes on the same scope. Record both attempts. Check the [known baseline failures](review-resolution.md#verification-of-the-two-live-fixes) against the actual base before attributing failures.

Run focused FTS5 tests for the vault, TUI and CLI plus race coverage, `make build`, `make vet`, `make test`, `make test-race` and the opt-in latency protocol with `CAPY_FIND_BENCH=1`. Run `make bench-quality` and compare with the baseline per repository policy for search changes. Treat retrieval metrics and UI timings separately. Confirm the standard release build and compatibility target. Check Linux and macOS CI evidence or label outstanding platform gaps explicitly. Expand testing where changes affect shared decoder output, concurrency or terminal teardown.

**Step → verify:** Run the mouse classes as well as the keyboard checks and compare with the recorded baseline. Complete independent code and spec reviews and durably record or resolve findings before moving the documents.

## Wide content policy

### Document boundaries

Use the existing pinned Markdown parser's whole-document structure and source ranges before any width-dependent rendering. Keep ranges in the escaped presentation source separate from original search bytes. For messages with no code blocks or tables, keep the normal Glamour path. For mixed messages, partition the already parsed document into ordered runs of ordinary top-level blocks and protected blocks. Render ordinary runs with resolved reference definitions and list context intact. Route code and table nodes directly to the row builders. Never insert a sentinel into untrusted text or reconstruct source from styled output.

Glamour's public `TermRenderer` renders a whole string and offers no protected-row contract. Prove the partitioned path with a link defined after a table, an escaped pipe and a nested fence. If the public rendering path cannot preserve a protected block, or cannot isolate a nested block without changing structure, show that message as escaped literal lines with pan. This fallback must never send the oversized block to Glamour, even for measurement. Use the same logic for a message that contains both ordinary prose and a large block, and for a message with HTML outside code and tables, whose tags Glamour drops.

### Code and tables

- Keep one row per source code line. Before highlighting, bypass Glamour's code accumulation for fenced **and indented** blocks. Use a linear pass and unwrapped highlighting for bounded code. Above 64 KiB or 1,024 content lines, emit escaped literal rows directly. These are initial design limits motivated by the [allocation measurements](review-resolution.md#process-and-layout-measurements). Test exactly at and one above both limits, a long line, an unclosed fence and a fence inside a list. Mermaid stays source.
- Measure every header and body cell by display width before table formatting. Sum column maxima plus actual padding and separators. Compare against the content width after indentation, borders and gutters. Draw every table in unwrapped aligned rows for panning, with each cell's inline markup in the reader's styles (accepted 2027-01-02, see [Task 17](tasks.md#task-17-ship-markdown-by-default)). Estimate declared columns × following lines before parsing and show a message above 65,536 cells below the headers as its escaped source. Preserve empty cells and escaped delimiters. Store column widths once and generate only visible padding. Do not allocate a rectangular padded matrix or rely on detecting text loss after formatting.

### Terminal safety on every path

Apply the existing safeguards from the first introduction of a new renderer, including standalone code highlighting. Use `terminal.EscapeText` for bodies and `terminal.EscapeField` for metadata. Keep the numeric-entity preflight to prevent transcript-generated styling. Call `safeMarkdownOutput` on complete styled text before caching, clipping or painting. Allow valid UTF-8 text, tabs, LF and complete numeric SGR sequences only. On failure discard that styled unit and show escaped source without a second Markdown pass.

Exercise decimal and hexadecimal references in prose, headings, cells, image labels, inline code and links. Include literal escapes, encoded SGR and OSC-52. Verify final rows and benign styling. Separate synthetic padding and decorations from selectable text. Preserve meaningful trailing spaces in code and remove only renderer-generated right padding.

## Performance and evidence

### Inputs and baselines

Preserve the existing seed, digest, scenarios and timing boundary of `TestFindReferenceFixture` and `TestFindLatency`. Adapt setup helpers to new layout APIs without dropping assertions. The [historical search protocol](../../done/vault-in-session-search/performance.md#task-6-complete-protocol--2026-10-02) and [results](../../done/codex-vault-viewer/verification.md#find-latency-and-ownership) cover an already-open viewer.

In Task 1, generate deterministic raw Claude and Codex JSONL in `reader_bench_test.go`. Freeze the bytes, per-platform digests and counts independently of viewer fields. Use 10,000 logical content lines per platform at 100×30. Count lines in the synthetic text, call and result payloads before JSON encoding or filtering. Exclude metadata, envelope lines and duplicate snapshots. Report decoded fields and display rows separately. Include repeated prompts, Unicode, tables, code, calls and edits. Add queued Claude prompts and Codex commentary, intervening events and eventless patches where supported. Feed the real decoders.

Record the actual pre-implementation revision, host, Go version, flags, keys **by synthetic role only**, terminal size and `GOMAXPROCS=2`. Match conditions across overlapping paths. Run the same compatible harness against the base revision, before changing the measured behavior. Keep both baseline and candidate measurements separate from the historical numbers in the review record. Never use private archives. Add new timing cases with their interactions.

### Interactive checks

Reuse `measureFindLatency` for 100 completed samples per class. Measure from root Update through scheduled work, correct state application and View. The existing `dispatchFindLatency` forwards only `findResultMsg`. Extend the driver for any additional result types and wait for the requested state, including asynchronous work. A loading indicator, unchanged old frame or queued command is insufficient. Retire commands before retained-heap checks. Exclude cosmetic timers, terminal repaint and OS clipboard acceptance from input latency.

| Check | Decision |
| --- | --- |
| Scroll, focus, tool cycle, filters, group expansion, prompt and edit jumps, outline open and filter, search navigation | Maximum ≤ 100 ms for each class. Measure first reveal separately from repeats. Verify expected content, focus and anchor. |
| Mouse selection after the mouse milestone | Same limit for visible selection updates. Verify endpoints and visible text. Test actual clipboard delivery separately. |
| Initial opening, width change and `m` | Record first usable plain view and completed rich layout separately. During pending reflow keep scroll, cancel and quit responsive within 100 ms. A held job must not prevent a usable plain first frame, hide a requested filtering change or restore a stale anchor. |
| Existing timed search resize and return | Keep the existing 100 ms checks. The separate full-reflow observations do not exempt these paths. |

Record median, p95, maximum and allocation observations. A missed interaction limit, stale swap, loss of accessible content or retained growth from obsolete frames blocks acceptance. Profile the responsible path and report all attempts under matching conditions. A slower complete enrichment with a usable responsive frame is a profiling signal.

### Layout and memory

Measure retained heap after workers retire across repeated resizes, mode switches and nested returns. Include multi-megabyte prose and the existing synthetic large edit. `BenchmarkReaderMarkdownLayout` currently measures independent layouts at 99 and 79 columns. It neither loads an archive nor drives a live resize. Keep it as the component comparison, add the 5,000-line companion to the existing 10,000-line fence and verify the benchmark actually consumes prepared rows. Check cumulative allocation separately from retained memory.

Also open one large fenced assistant response through the root model and resize that **same** open viewer from 100×30 to 80×30. Check first and last content, bypass selection, pan and cancellation. Compare the two input sizes for renewed quadratic allocation. Move the benchmark to the normal build with Task 17.

### Startup comparison

Before switching linkage, build and retain matched plain and tagged binaries from the same revision. After switching, compare the standard candidate against that recorded plain baseline and the tagged reference. The compatibility alias now builds the same binary as the standard target. Match CGO, FTS5, release flags and platform. Report any revision differences.

On Linux and macOS run three paired rounds of 30 fresh invocations per path in an isolated synthetic project. Alternate launch order. Record sizes, version output timing, initialization traces and wall time through installed Claude and owner-bound Codex PreToolUse hooks. Verify response and exit status. Separate direct probes from generated commands. Preserve project trust and use independent synthetic settings.

Compare like paths with the [recorded results](review-resolution.md#process-and-layout-measurements). The accepted Linux observation was about 9.5 ms for version output and 11.6–11.9 ms through generated hooks. It is not a macOS budget. Hold a release for review on hook failure, missed deadline or a materially greater measured overhead. Record missing platform evidence explicitly.

## Deferred work

- Mermaid source remains readable in a fenced block. Revisit diagram rendering separately with representative archived diagrams and a local terminal feasibility check.
- A persistent outline sidebar would compete for code and table width. Revisit if repeated overlay navigation proves disruptive on long sessions, starting with a narrow-screen comparison.
