# Implementation plan for the vault conversation reader

[Design](design.md) · [Tasks and dependencies](tasks.md) · [Issue #175](https://github.com/serpro69/capy/issues/175)

Baseline inspected at `8a0c910`. Paths below are relative to `internal/vault/tui/` unless they start at the repository root. New filenames are suggestions. Start each slice with a failing behavioral test, then make its whole interaction work through the root model. Keep the existing CLI and storage tests as independent controls.

## Starting points

- `internal/vault/transcript_model.go` defines decoded entries. The Claude and Codex decoders feed scanner, exports and viewer separately. `internal/vault/transcript.go` builds viewer messages. `transcript_inputs.go` currently mixes call summaries with prose. `transcript_changes.go` preserves recorded change outcomes. Keep display decisions downstream of decoding.
- `app.go` owns the store, modes, metadata editors, child sessions, clipboard and action dispatch. `viewer.go` owns the active reader. `viewer_targets.go` stacks local sidecar and tool frames. `raw.go` suspends the reader. Preserve exact session checks and deferred restore/resume.
- `find_text.go` indexes original fields. `find_render.go` tracks wrapped byte ranges. `viewer_find.go` schedules one running and one replaceable pending request. Immutable snapshots cross worker boundaries. Only Update may publish results. Preserve scope epochs, query and layout revisions, cancellation and the distinction between selection and reading position.
- Keep a complete ordered slice of canonical messages per scope. Add viewer-only metadata and references into message fields where needed. Reuse decoded text and call identifiers. Avoid copying large bodies, storing raw JSON a second time or scraping strings beginning with arrows. A filtered row index always refers back to canonical ordinals.

## 1. Paint visible rows

In `render.go` and `viewer.go`, replace normal marker repaint through `focusedContent` and whole-transcript `SetContent` with slicing the prepared layout, then painting focus on the visible row. Today even one focus movement copies and joins all rows. The pinned [Bubbles viewport](https://github.com/charmbracelet/bubbles/blob/v1.0.0/viewport/viewport.go#L124-L133) splits the replacement and measures every line. Follow `findViewport` for the visible loop.

Use one authoritative total row count and vertical offset per active presentation. Normal scrolling, page steps, percentage, clamping, marker visibility and bottom jumps must consult the prepared layout even if the viewport no longer contains every line. Audit direct viewport calls in `viewer_targets.go` and normal restoration in `viewer_find.go`. Leave raw mode independent. Retain immutable base rows and frame snapshots, modifying only screen-sized scratch rows. Precompute expensive marker counts once.

**Step → verify:** Move focus on and off screen, scroll past focus and return from child, sidecar, find and raw. Check exact same-width offsets including a clamped last page, and no full render or whole-content installation on ordinary focus. Exercise `marker_nav_test.go`, `viewer_targets_test.go` and existing find return cases.

## 2. Ship Markdown by default

Remove the mutually exclusive render build constraints in `render_default.go` and `render_glamour.go`. Keep escaped plain wrapping for the upcoming `m` switch, unsupported roles, unavailable width and renderer failure. Use the existing pinned Glamour with a compact in-memory style. Preserve width-bound renderer reuse and synchronization. Escape bodies through `terminal.EscapeText` before rendering and single-line fields through `terminal.EscapeField`. Restrict emitted controls to application styling. Test encoded control characters in Markdown links and literal terminal escapes. Never emit a transcript-supplied clipboard or terminal command. Keep code and diff details literal.

Update `go.mod` commentary, `Makefile` and `.github/workflows/ci.yml`. Make `build-glamour` a compatibility alias for the regular build. Replace the guard excluding Glamour with coverage for both rendering modes in the default FTS5 build. Keep race and vet coverage. Confirm `.github/workflows/release.yml` already uses the standard tags. Convert the two tagged renderer test files to always run. Keep historical feature documents intact.

**Step → verify:** Check the issue's heading, fenced Mermaid source and table plus a list in a normal release. Verify plain fallback, role exclusions and escaped controls.

## 3. Switch rendering modes

Wire `m` in `viewer.go` outside text entry. Store the rendering preference once in `app.go`. Pass a value snapshot to the active viewer and apply current settings on return from suspended frames. Cache immutable message layouts at the current width and mode with exact row counts, ranges and owned text. A same-layout visibility change reuses unchanged rows. Discard invalid width, style or body variants. Keep any cache mutation on the model side and pass immutable inputs to find workers. Layout changes invalidate stale worker results. Height-only changes retain the offset when content width is unchanged. Use `styles.go` for prompt borders, compact assistant continuations and monochrome cues. Preserve the original decoded text for copy. Verify cache hits by counting layout work on unchanged messages. Discard all layouts when the source is replaced, even if its UUID is unchanged.

**Step → verify:** Exercise the same reference answer, then toggle plain and back. Test escaped controls, unavailable styling, zero width, renderer failure, parent restoration and no color. Confirm clipboard source survives formatting.

## 4. Pan wide content

In `render_glamour.go` and `render.go`, preserve full row text before terminal clipping. The pinned [table renderer](https://github.com/charmbracelet/glamour/blob/v0.9.1/ansi/table.go#L36-L60) can wrap cells internally. A successfully fitted table needs no panning. Check narrow tables with identifiable rightmost content. Where formatted output loses cells, retain the complete escaped source for the affected region as the fallback. Keep code lines intact for horizontal access. Do not split arbitrary Markdown fragments for independent rendering.

Track contiguous overflowing row ranges within an owner. In `viewer.go`, choose the first visible overflow range, clamp pan to its widest row and cut by terminal cells without bisecting a grapheme or ANSI sequence. Leave adjacent prose at column zero. Reset on `0` or a new layout. Reuse the same clipping calculation for selection. Preserve raw view's separate pan controls.

**Step → verify:** Reach a sentinel in the final cell of a wide table and at the end of a long code line. Check adjacent prose, narrow widths, wide glyphs and reset.

## 5. Display progress and recorded times

In `internal/vault/codex_types.go` read the optional assistant phase. Carry explicit commentary through `codexSlot` and final assistant emission in `codex_decoder.go` to `Entry` in `transcript_model.go`. Preserve behavior for absent, unknown and malformed optional values. Keep Claude snapshot merging unchanged. Forward `Entry.Timestamp` and progress metadata to viewer messages in `transcript.go`. Keep presentation metadata out of serialized compatibility fixtures and test it directly. Preserve original golden outputs for scanner and exports.

Render subdued progress and local times, with `T` controlling timestamp visibility. Use a recorded owning entry time once. Never synthesize a missing timestamp. Reuse the application preference path from Task 3.

**Step → verify:** Open Codex commentary, final and missing-phase messages plus Claude queued messages. Check times, omission, dimming, mixed prose and calls, and `T` across a child round trip. Scanner, export and golden parity remain intact.

## 6. Keep assistant prose and calls distinct

At `assistantBodyAndDetails` in `internal/vault/transcript_inputs.go`, record ordered part descriptors while composing the existing body. Keep part kind, source span, structured call name and links to any appended input or launch detail. Resolve detail links by occurrence during composition, including when call IDs are empty or repeated. Preserve existing sidecar-count matching. Leave canonical summary/body fields intact for search and legacy parity. Render linked details once in call order. Keep ordinary messages without part metadata usable.

Use descriptors for whole-message `c` in `app.go` and `viewer.go`. Reconstruct assistant prose from text parts in order with the existing newline convention. A command row copies the decoded command content available on that row, and a detail copies its full body. Avoid treating a literal arrow in prose as a command. Scope original Markdown to decoded fields. The archive itself is available through raw view.

**Step → verify:** A text → call → text fixture retains order and both prose pieces on copy. Check launch-only, tool-only, short multiline exec summaries, long inputs, duplicate IDs and same-line details. Confirm local search field offsets and exports have not shifted.

## 7. Hide system text and reveal search hits

Introduce a viewer-local visibility projection, first exercised by `s`. Keep the canonical scope and `findPosition` stable. Build ordered visible ranges, source-to-visible lookup and focusable marker order from selected elements. Capture top owner plus row delta and focus before a change. Use the [design fallback](design.md#layout-and-rendering) when the anchor disappears. Handle zero rows. Never infer identity by a source-line round trip.

Keep `buildFindCorpus` over the complete canonical messages. In `find_render.go` reuse width-specific plain rows, selecting visible ranges plus the hit's owner before mapping hits to screen positions. Maintain forward and reverse mapping for masked ranges, including summaries and detail bodies. In `viewer_find.go` bind the visibility revision to pending layout work. Replace one transient reveal at a time. Preserve manual expansion independently. Do not drop a hidden hit because its normal row is absent.

Preserve existing draft cancellation, exact/fuzzy replacement, one replaceable search-selected detail and owner behavior. On clear, keep the selected hidden element in normal presentation. Retire it when superseded by explicit navigation, when it fully leaves the reading viewport or when the category becomes visible. Re-anchor before removing it. A resize or status line alone must not dismiss it. Keep printable shortcuts in editors. In committed find retain plain presentation until clear. Recompute from current preferences when a saved parent resumes.

**Step → verify:** Navigate a hidden system hit through exact and fuzzy search. Check cancellation, reveal replacement, clear and stale worker rejection.

## 8. Open hidden global results

For global jumps, resolve `jumpTo` against canonical source groups before applying filters. Preserve `SourceAnchor` and last-same-line fallback. Temporarily expose the represented group if the line alone cannot distinguish prose from a hidden call. Distinguish an actual search hit at line zero from a normal open, which must show no automatic reveal. Reuse the selected main or sidecar source. In `app.go`, carry an explicit jump request through `showSession` instead of relying on `line > 0`. When the selected record is a collapsed body, open it with its owning frame. When no displayable record corresponds, keep the nearest-source fallback. No new FTS query.

**Step → verify:** Open a hidden global result in a main session or sidecar. Cover line zero, duplicate line anchors, ordinary list opening and a decoder-omitted record.

## 9. Filter progress and edits independently

Classify the existing Claude diff branch in `internal/vault/transcript.go` and all Codex `viewerFileChangeMessage` outcomes in `transcript_changes.go` as edit elements. Keep `Diff` for hunk styling. Associated success output stays ordinary tool activity. Wire `p` and `d` into the same projection. Suppress only the commentary prose on mixed entries. Open details bypass parent filtering.

**Step → verify:** Run a matrix of toggles over mixed progress and calls, unavailable hunks, failed, declined, unconfirmed and completed patches. Verify search can still reach each detail and an edit toggle never changes tool visibility.

## 10. Read without commands

Use ordered descriptors to hide calls, results, associated input placeholders and successful patch output. Keep launches and edits independent. For hidden tools render joined prose once. For visible interleavings use literal ordered text when rich rendering cannot preserve structure across the interruption. A trailing call can follow an intact rendered message. Map a matching byte range in a mixed field back to its specific call or prose. Fuzzy hits spanning multiple parts of the same line reveal all contributing spans for that occurrence. Full mode retains the existing collapse policy. Provide hidden and full views first, inserting grouped between them in Task 11.

**Step → verify:** Default to zero tools on both platforms even for a tools-only transcript. Test first and repeated toggles, reference links and fenced blocks split by calls, no duplicate headers, visible subagents, hidden result hits, search-opened details, raw return and copying. Existing tests specifically exercising tool presentation should select full mode explicitly and retain their original assertions.

## 11. Expand a group

Build runs before filtering in the visibility projection. Use first and last member identities as the local group key. Count calls from descriptors, with structured read, search and command breakdown where known. Keep input details and results in source order without recounting calls. Provide an expandable fallback for output-only runs. Paint a single-line escaped header and toggle it through the same marker dispatch as keyboard Enter. Preserve focus on the header. Group rows are synthetic and absent from find and message copy. Retain individual marker behavior inside expanded groups.

**Step → verify:** Cycle `t` through all three states. Test unmatched results, a call with multiple details, hidden progress between groups, two independently expanded groups and temporary reveal without a lasting expansion.

## 12. Jump by turn and edit

Derive prompt and edit targets from canonical messages once per scope. In `viewer.go` and a small `navigation.go`, resolve `{}` and `()` from the logical target or reading row. Wrap in source order, including when the last page clamps several targets to one offset. Manual scrolling re-establishes the reading anchor. Use the temporary reveal for hidden edit jumps. Keep `[]` limited to visible openable markers. Add turn and visible scroll progress to `header`, keeping original metadata accessible. A jump out of committed find should land in normal presentation via its existing clear path. Exclude prompt and edit jumps in tool-only details.

**Step → verify:** Exercise preamble, promptless, queued, consecutive and identical prompts, hidden failures, off-screen focus, bottom clamping and return from child sessions. Confirm help or navigation keys typed in an editor never navigate.

## 13. Browse prompts and help

Add `outline.go` alongside `find_picker.go`. Reuse `matchFindFuzzy` with its folded query and size bound over full prompt text. Keep original turn numbers and ordering. Flatten and escape previews, truncate by display cells and reuse picker window logic. Start on the current turn or first prompt. Show clear empty and no-match states. Keep a snapshot for Esc, including active search. Enter uses Task 12's jump. The overlay owns its input and consumes underlying actions. Keep Ctrl+C behavior.

Add scrollable contextual `?` help and compact settings in `viewer.go` and `styles.go`. Retain only essential hints at narrow widths. Use root routing in `app.go` to honor existing confirmation dialogs, editors and search before viewer actions.

**Step → verify:** Find a term beyond a truncated preview, jump to the second identical prompt, cancel over a committed match, resize a scrolled picker, and exercise help in monochrome and short windows.

## 14. Route wheel events

Pass `--no-mouse` from the vault command in `cmd/capy/vault.go` through `runVaultTUI` to `tui.Options`. With the flag set, omit application mouse reporting. Otherwise enable [Bubble Tea cell motion](https://pkg.go.dev/github.com/charmbracelet/bubbletea@v1.3.10#WithMouseCellMotion) at startup in `app.go`. Keep the existing terminal teardown for deferred actions.

Route wheel events to the topmost scrollable screen. Use list, global results, raw, viewer, picker and help scrolling without sending printable keys into editors. Keep selected results in the visible window. Block underlying clicks during rename, project and deletion dialogs.

**Step → verify:** Exercise wheel events on each screen, including a scrolled result and a modal. Verify the opt-out on all three entry points.

## 15. Activate mouse targets

Derive hit coordinates from the same header, viewport, footer and overlay dimensions as View. A press and release over the same target without intervening drag invokes its normal keyboard action once. Ignore stale coordinates. No mouse gesture triggers restore, resume or deletion.

**Step → verify:** Run each launch path with and without the flag, wheel through views, click an unfocused marker and a scrolled outline entry. Test press-drag-release over a marker, a resize between events and clicks behind a modal.

## 16. Copy displayed selections

In `selection.go`, hold an anchor and extent as absolute layout row and grapheme boundaries tied to the active frame and layout revision. Derive cells from the same escaped, clipped display runs used for painting. Keep content and decorations separate so a literal bracket or border in code survives. Exclude injected find brackets and ANSI styles. For each selected row use only its displayed slice, respecting horizontal clipping. Preserve displayed row breaks. Support reverse drags. Keep selection separate from exact and fuzzy selection and disable underlying drag dispatch while a picker or editor owns input.

Share the selection extraction path between nonempty left-button release and `c`. Use one application-generated base64 OSC-52 request per action via `actions.go`. Surface write errors without logging payloads. A successful write is a request, never a verified clipboard update. Keep the highlight through copy status and scrolling. Do not reflow the selected content just to show status. Clear selection on layout replacement or new click, ignore releases from prior revisions.

**Step → verify:** Decode the captured clipboard sequence from a test writer. Compare selected text against actual clipped rows and whole-message copy against decoded source. Include mixed direction drags, wide and combining characters, ANSI styling, control escapes, diff and find views, empty clicks, repeated `c` and a failing writer.

## 17. Extend a drag beyond the viewport

Use a short repeating Bubble Tea command only while dragging at the top or bottom edge. Clamp scroll to the layout and extend the endpoint into each newly visible row. Tag ticks with drag identity and layout revision. Stop on re-entry, release, boundary, cancellation, target change or teardown. Stale ticks must never restart a drag or request a copy.

**Step → verify:** Drive deterministic tick messages across several screens in both directions. Scroll with an existing selection. Release once and assert one copy with all intervening displayed rows. After cancel, resize or child navigation, inject an old tick and release and assert no motion or write.

## Performance and evidence

Use `find_bench_test.go` as the methodological baseline. The [historical search protocol](../../done/vault-in-session-search/performance.md#task-6-complete-protocol--2026-10-02) times an already-open model. [Earlier measured runs](../../done/codex-vault-viewer/verification.md#find-latency-and-ownership) establish search behavior only. They do not establish that cached layouts meet this design's target.

1. Preserve `TestFindReferenceFixture`, its seed, digest and `TestFindLatency` cases. Add a deterministic companion of 10,000 content lines at 100×30 with both prose and tools, Markdown tables, code, repeated prompts, explicit phases, Unicode and edits. Record the generator, counts and digest. Create `reader_bench_test.go` in Task 1 and add timed cases with each feature. Use the original for existing paths and the companion for new interactions. Avoid private sessions.
2. Compare the pre-feature checkout and candidate where paths overlap, using the same host, Go version, FTS5, synthetic keys, terminal dimensions and `GOMAXPROCS=2`. Record historical Glamour and plain baseline variants separately if measured. New actions have an absolute target. Do not infer speedup from unrelated historical medians.
3. Reuse `measureFindLatency` and the root Update → scheduled work → applied result → View boundary. Keep 100 completed samples per class, median, p95, maximum and allocation observations. Assert the correct target/content or range first. **Maximum ≤ 100 ms per class** for scroll, focus, tool cycle, independent visibility toggles, group expansion, turn/edit jumps, outline open/filter, find navigation and selection updates. Include first reveal from a fresh open state and repeated toggles as distinct classes. Include asynchronous work through the applied state. Exclude terminal repaint and external clipboard delivery.
4. Report separately cold opening through first usable view, width change, switching Markdown, retained heap after repeated open/back and reflow, and release binary size. Include the existing large synthetic input/edit benchmark and multi-megabyte prose. Check old layouts become collectible after workers retire. No new arbitrary threshold for cold opening or full reflow. Keep the existing timed search resize and restoration cases.
5. Record all attempts and environment limits. If a gate fails, profile the responsible path and verify the fix under the same conditions. Reconsider virtualization only if measured layout cost warrants it. Avoid target changes or retries chosen for favorable results.

## 18. Release verification

Follow [CONTRIBUTING](../../../../CONTRIBUTING.md) with both synthetic keys and isolated credentials. Use the required captured execution route. Run focused FTS5 tests for the vault, TUI and CLI plus race coverage, `make build`, `make vet`, `make test`, `make test-race` and the opt-in latency protocol with `CAPY_FIND_BENCH=1`. Run `make bench-quality` and compare with the baseline per repository policy for search changes. Treat retrieval metrics and UI timings separately. Confirm the standard release build and compatibility target. Check Linux and macOS CI evidence or label outstanding platform gaps explicitly. Expand testing where changes affect shared decoder output, concurrency or terminal teardown.

Exercise a real terminal with synthetic Claude and Codex archives, a narrow pane, mouse drag beyond an edge, disabled capture and a terminal without clipboard support. A pseudo-terminal can verify emitted sequences but cannot confirm OS clipboard delivery. Record commands, outcomes, missing evidence and the performance table alongside the feature before closing. Do not include archived text or keys.

Update `README.md`, `docs/reference/vault.md`, `docs/architecture.md` and stale build instructions in `AGENTS.md`. Explain preferences, help, copy behavior, mouse opt-out, terminal limitations, temporary reveals and the unchanged raw view. Review the release workflow and remove stale claims of opt-in Markdown. Resolve or durably track findings. Move this feature to done only after implementation and verification.

## Deferred work

- Mermaid source remains readable in a fenced block. Revisit diagram rendering separately with representative archived diagrams and a local terminal feasibility check.
- A persistent outline sidebar would compete for code and table width. Revisit if repeated overlay navigation proves disruptive on long sessions, starting with a narrow-screen comparison.
