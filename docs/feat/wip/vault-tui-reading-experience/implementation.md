# Implementation plan for the vault conversation reader

[Design](design.md) · [Tasks and dependencies](tasks.md) · [Issue #175](https://github.com/serpro69/capy/issues/175)

[Review decisions and measurements](review-resolution.md) cover the two pre-implementation reviews. Baseline inspected at `8a0c910`. Paths below are relative to `internal/vault/tui/` unless they start at the repository root. New filenames are suggestions. Start each slice with a failing behavioral test, then make its whole interaction work through the root model. Keep the existing CLI and storage tests as independent controls.

## Starting points

- `internal/vault/transcript_model.go` defines decoded entries. The Claude and Codex decoders feed scanner, exports and viewer separately. `internal/vault/transcript.go` builds viewer messages. `transcript_inputs.go` currently mixes call summaries with prose. `transcript_changes.go` preserves recorded change outcomes. Keep display decisions downstream of decoding.
- `app.go` owns the store, modes, metadata editors, child sessions, clipboard and action dispatch. `viewer.go` owns the active reader. `viewer_targets.go` stacks local sidecar and tool frames. `raw.go` suspends the reader. Preserve exact session checks and deferred restore/resume.
- `find_text.go` indexes original fields. `find_render.go` tracks wrapped byte ranges. `viewer_find.go` schedules one running and one replaceable pending request. Immutable snapshots cross worker boundaries. Only Update may publish results. Preserve scope epochs, query and layout revisions, cancellation and the distinction between selection and reading position.
- Keep a complete ordered slice of canonical messages per scope. Add viewer-only metadata and references into message fields where needed. Reuse decoded text and call identifiers. Avoid copying large bodies, storing raw JSON a second time or scraping strings beginning with arrows. A filtered row index always refers back to canonical ordinals.

## 1. Paint marker focus on visible rows

In `render.go` and `viewer.go`, replace normal marker repaint through `focusedContent` and whole-transcript `SetContent` with slicing the prepared layout, then painting focus on the visible row. Today even one focus movement copies and joins all rows. The pinned [Bubbles viewport](https://github.com/charmbracelet/bubbles/blob/v1.0.0/viewport/viewport.go#L124-L133) splits the replacement and measures every line. Follow `findViewport` for the visible loop.

Keep current scrolling and viewport content installation on load during this cut. Precompute marker counts once. Render an immutable base plus a screen-sized focus overlay.

**Step → verify:** Exercise marker movement on and off screen, including the last page. Instrument content installation in the focus test and assert zero full replacements after load.

## 2. Scroll and restore prepared rows

Use one authoritative total row count and vertical offset per active presentation. Normal scrolling, page steps, percentage, clamping, marker visibility and bottom jumps must consult the prepared layout even if the viewport no longer contains every line. Audit direct viewport calls in `viewer_targets.go` and normal restoration in `viewer_find.go`. Leave raw mode independent. Retain immutable base rows and frame snapshots, modifying only screen-sized scratch rows.

**Step → verify:** Move focus on and off screen, scroll past focus and return from child, sidecar, find and raw. Check exact same-width offsets including a clamped last page, and no full render or whole-content installation on ordinary focus. Exercise `marker_nav_test.go`, `viewer_targets_test.go` and existing find return cases.

## 3. Keep assistant prose and calls distinct

At `assistantBodyAndDetails` in `internal/vault/transcript_inputs.go`, record ordered part descriptors while composing the existing body. Keep part kind, source span, structured call name and links to any appended input or launch detail. Resolve detail links by occurrence during composition, including when call IDs are empty or repeated. Preserve existing sidecar-count matching. Leave canonical summary/body fields intact for search and legacy parity. Render linked details once in call order. Keep ordinary messages without part metadata usable.

The Codex attachment window can span edit events. Capture each call's physical line at `attachCall` in `internal/vault/codex_decoder.go`, including custom, function and web-search calls. A viewer-only field on the call (presence distinct from zero) travels with the part. Keep assistant grouping, scanner fields, serialized goldens and CLI export order intact. Flatten for the viewer by stable physical position using entry anchors for prose, results and changes, call positions for invocations and linked markers, and original part order for ties. Use a separate ordered display index. In plain find, lay out from that same index with a reverse map to the canonical hit fields. Keep local search ordering and occurrence counts stable even where the physical display differs. In particular, resolving a match in call B must scroll to B after the intervening edit. Reserve the entry's source line for FTS resolution. Canonical scope, message, field and offsets still identify local search hits. Do not binary-search the physically reordered display by canonical ordinal. Keep global FTS provenance on its existing source lines. Claude retains decoded snapshot order.

Use descriptors for whole-message `c` in `app.go` and `viewer.go`. Reconstruct assistant prose from text parts in order using a blank line between distinct prose parts for rendering and copy. Keep a single newline across parts of one continuous Markdown construct such as a fence. Decide continuity using the whole prose document and source spans, never by rendering fragments in isolation. Use the same join for plain and styled message copy. Preserve internal line endings and canonical search fields. A command row copies the decoded command content available on that row, and a detail copies its full body. Avoid treating a literal arrow in prose as a command. Scope original Markdown to decoded fields. The archive itself is available through raw view.

**Step → verify:** A text → call → text fixture retains order and both prose pieces on copy. Check launch-only, tool-only, short multiline exec summaries, long inputs, duplicate IDs and same-line details. Include the legacy call A → edit → call B fixture with a custom call and the same arrangement with a function call. Confirm local search field offsets and exports have not shifted.

## 4. Recognize all edit outcomes

In `internal/vault/transcript.go` classify every `viewerToolMessage` result with `Entry.Diff` as an edit, including Codex successful eventless patches. In `transcript_changes.go` do the same for every recorded change state. Retain `Diff` for rendering hunks. Keep payload-only failure output as activity unless a recorded change exists. Associated success output stays ordinary activity.

**Step → verify:** Exercise the existing `apply_patch_success` and failure fixtures from `codex_consumers_test.go`, Claude Edit/Write and all recorded outcomes. Assert exactly one outcome marker per recorded event.

## 5. Hide system text and reveal local hits

Introduce a viewer-local visibility projection, first exercised by `s`. Keep the canonical scope and `findPosition` stable. Build ordered visible ranges, source-to-visible lookup and focusable marker order from selected elements. Capture top owner plus row delta and focus before a change. Use the [design fallback](design.md#layout-and-rendering) when the anchor disappears. Handle zero rows. Never infer identity by a source-line round trip.

Keep `buildFindCorpus` over the complete canonical messages. In `find_render.go` reuse width-specific plain rows, selecting visible ranges plus the hit's owner before mapping hits to screen positions. Maintain forward and reverse mapping for masked ranges, including summaries and detail bodies. In `viewer_find.go` bind the visibility revision to pending layout work. Replace one transient reveal at a time. Preserve manual expansion independently. Do not drop a hidden hit because its normal row is absent.

Preserve existing draft cancellation, exact/fuzzy replacement, one replaceable search-selected detail and owner behavior. On clear, keep the selected hidden element in normal presentation. Retire it when superseded by explicit navigation, when it fully leaves the reading viewport or when the category becomes visible. Re-anchor before removing it. A resize or status line alone must not dismiss it. Keep printable shortcuts in editors. In committed find retain plain presentation until clear. Recompute from current preferences when a saved parent resumes.

**Step → verify:** Navigate a hidden system hit through exact and fuzzy search. Check cancellation, reveal replacement, clear and stale worker rejection.

## 6. Open hidden global results

For global jumps, resolve `jumpTo` against canonical source groups before applying filters. Preserve `SourceAnchor` and last-same-line fallback. Temporarily expose the represented group if the line alone cannot distinguish prose from a hidden call. Distinguish an actual search hit at line zero from a normal open, which must show no automatic reveal. Reuse the selected main or sidecar source. In `app.go`, carry an explicit jump request through `showSession` instead of relying on `line > 0`. When the selected record is a collapsed body, open it with its owning frame. When no displayable record corresponds, keep the nearest-source fallback. No new FTS query.

**Step → verify:** Open a hidden global result in a main session or sidecar. Cover line zero, duplicate line anchors, ordinary list opening and a decoder-omitted record.

## 7. Read without commands

Show a compact `t tools off` or `t tools full` hint immediately, even before the full help overlay. Use ordered descriptors to hide calls, results, associated input placeholders and successful patch output. Keep launches and edits independent. For hidden tools render the prose from Task 3 once. Keep visible calls out of Markdown even in the existing tagged build. For visible interleavings use literal ordered text when rich rendering cannot preserve structure across the interruption. A trailing call can follow an intact rendered message. Map a matching byte range in a mixed field back to its specific call or prose. Fuzzy hits spanning multiple parts of the same line reveal all contributing spans for that occurrence. Full mode retains the existing collapse policy. Provide hidden and full views first, inserting grouped between them in Task 8.

**Step → verify:** Default to zero tools on both platforms even for a tools-only transcript. Test first and repeated toggles, reference links and fenced blocks split by calls, no duplicate headers, visible subagents, hidden result hits, search-opened details, raw return and copying. Verify a mixed assistant message never flows command summaries into a paragraph. Existing tests specifically exercising tool presentation should select full mode explicitly and retain their original assertions.

## 8. Expand a group

Build runs in Task 3 physical display order before filtering in the visibility projection. Use first and last member identities as the local group key. Count calls from descriptors, with structured read, search and command breakdown using the [exact name mapping](design.md#visibility-and-grouping). Include other calls, use singular and plural labels, and drop the breakdown before clipping the total. Keep input details and results in source order without recounting calls. Provide an expandable fallback for output-only runs. Paint a single-line escaped header and toggle it through the same marker dispatch as keyboard Enter. Preserve focus on the header. Group rows are synthetic and absent from find and message copy. Retain individual marker behavior inside expanded groups.

**Step → verify:** Cycle `t` through all three states. Test unmatched results, a call with multiple details, hidden progress between groups, two independently expanded groups and temporary reveal without a lasting expansion, mixed known and unknown names, exec running a search and call A → hidden edit → call B. Verify two groups and unchanged raw/FTS anchors.

## 9. Filter edits independently

Route `d` to the independent edit class in `visibility.go` and `viewer.go`. Keep open details readable. A filter never reclassifies an outcome or changes group boundaries.

**Step → verify:** Cross all available tool modes with edits on and off, including successful eventless Codex and failed structured edits. Verify search can still reach each hidden detail. Repeat with grouped mode in Task 17.

## 10. Style and filter progress and times

In `internal/vault/codex_types.go` read the optional assistant phase. Carry explicit commentary through `codexSlot` and final assistant emission in `codex_decoder.go` to `Entry` in `transcript_model.go`. Preserve behavior for absent, unknown and malformed optional values. Keep Claude snapshot merging unchanged. Forward `Entry.Timestamp` and progress metadata to viewer messages in `transcript.go`. Keep presentation metadata out of serialized compatibility fixtures and test it directly. Preserve original golden outputs for scanner and exports.

Render subdued progress and local times, with `T` controlling timestamp visibility. Use a recorded owning entry time once. Never synthesize a missing timestamp. Use root application preferences. Apply `p` to explicit commentary prose only, including in mixed entries. Keep calls accessible when progress is hidden. Update the compact hints.

**Step → verify:** Open Codex commentary, final and missing-phase messages plus Claude queued messages. Check times, omission, dimming, mixed prose and calls, and `p` and `T` across a child round trip. Scanner, export and golden parity remain intact.

## 11. Reflow without blocking navigation

Adopt the worker ownership pattern of `runFindRequest` in `viewer_find.go` for normal layout work in `viewer.go` and `viewer_targets.go`. Reuse the one running and one latest pending slot. Supply immutable input and preferences. Cancel superseded jobs, checking cancellation between messages and during long scans. Include frame epoch, source revision, preference revision and effective width in application checks. Never queue a second normal worker behind every resize. Entering find or leaving a target retires stale normal work. When exiting find, build the latest desired normal layout, even if a previous reflow was pending when find opened.

On opening, build the initial plain view in a cancellable command with a loading frame if needed. On completion install the escaped plain layout first and start enrichment at the first usable measured width. Do not eagerly style at the provisional 80 columns. For width or mode changes keep old rows clipped to the new bounds, with a pending indicator. Keep scroll, back and quit responsive. A deferred result resolves the **current** element, row delta and visible focus at application time. A user scroll during construction wins over the original snapshot. Do not publish partial results. Preserve the previous usable layout or escaped source on failure with a visible diagnostic.

**Step → verify:** Hold a worker while navigating, resizing twice, entering and clearing search, opening a child and returning. Deliver stale completions out of order. Prove the latest layout wins without a reading jump, blocked input or retained obsolete frames.

## 12. Reuse layouts when switching modes

Exercise both modes in the existing tagged build before changing release linkage. Plain builds remain usable throughout. Wire `m` in `viewer.go` outside text entry. Store the rendering preference once in `app.go`. Pass a value snapshot to the active viewer and apply current settings on return from suspended frames. Cache immutable message layouts at the current width and mode with exact row counts, ranges and owned text. A same-width visibility change reuses unchanged rows. Discard invalid width, style or body variants. A same-mode hide can retain its source layout for reuse, bounded by one current variant per owner. Keep any cache mutation on the model side and pass immutable inputs to find workers. Layout changes invalidate stale worker results. Height-only changes retain the offset when content width is unchanged. Preserve the original decoded text for copy. Verify cache hits by counting layout work on unchanged messages. Reuse Task 11 scheduling for `m` and uncached rich work on reveals. Never wait on Glamour inside Update. Trim only renderer-added right padding before retention, conserving resets, table spacing and meaningful source spaces. Discard all layouts when the source is replaced, even if its UUID is unchanged.

**Step → verify:** Exercise the heading, table and code sample from issue #175, then toggle plain and back. Test escaped controls, unavailable styling, zero width, renderer failure, parent restoration and no color. Confirm clipboard source survives formatting.

## 13. Pan intact code and tables

Implement the [wide content policy](#wide-content-policy) upstream of wrapping in `render_glamour.go`. Keep overflow text and region identity in `render.go`. In `viewer.go` maintain one cell offset per overflowing region. Each `h` or `l` moves all regions intersecting the viewport by one cell, independently clamped against each region's widest row. Reset visible regions on `0` and invalidate offsets on layout replacement. Clip between graphemes, balancing styling. Exclude overflow indicators from selection. Keep raw mode separate.

**Step → verify:** At 40 columns exercise a space-separated code line, a punctuated line and a five-column table with labelled headers and final sentinel. Place two different overflow widths around normal prose on a single short page and again on a clamped last page. Reach both ends, verify independent bounds, reset and unchanged prose. Verify large-fence bypass by instrumenting the rich renderer.

## 14. Style the conversation

Use `styles.go`, `render.go` and `render_glamour.go` for the [approved layout](design.md#what-the-reader-sees). Derive heading, timestamp, progress, inline code and syntax-token colors from the terminal's ANSI 16 palette. Avoid hard-coded background assumptions. Retain weight, spacing, role and focus cues without color. Keep user borders separate from owned text. Use available width after chrome. Avoid repeated assistant headings. Keep commands and diagnostics literal.

**Step → verify:** Compare a fixed conversation with the design at 100×30 and 40×9, in light, dark and colorless terminals. Check prompt boundaries, queued status, adjacent responses, compact progress, footer priority and intact syntax.

## 15. Jump by turn and edit

Derive prompt and edit targets from canonical messages once per scope. In `viewer.go` and a small `navigation.go`, resolve `{}` and `()` from the logical target or reading row. Wrap in source order, including when the last page clamps several targets to one offset. Manual scrolling re-establishes the reading anchor. Use the temporary reveal for hidden edit jumps. Keep `[]` limited to visible openable markers. Add turn and visible scroll progress to `header`, keeping original metadata accessible. A jump out of committed find should land in normal presentation via its existing clear path. Exclude prompt and edit jumps in tool-only details.

**Step → verify:** Exercise preamble, promptless, queued, consecutive and identical prompts, hidden failures, off-screen focus, bottom clamping and return from child sessions. Confirm help or navigation keys typed in an editor never navigate. Include a jump to and from an eventless Codex fallback diff with `d` off. Verify call A → edit → call B when grouping is enabled.

## 16. Browse prompts and help

Add `outline.go` alongside `find_picker.go`. Reuse `matchFindFuzzy` with its folded query and size bound over full prompt text. Keep original turn numbers and ordering. Flatten and escape previews, truncate by display cells and reuse picker window logic. Start on the current turn or first prompt. Show clear empty and no-match states. Keep a snapshot for Esc, including active search. Enter uses Task 15's jump. The overlay owns its input and consumes underlying actions. Keep Ctrl+C behavior.

Add scrollable contextual `?` help and compact settings in `viewer.go` and `styles.go`. Retain only essential hints at narrow widths. Use root routing in `app.go` to honor existing confirmation dialogs, editors and search before viewer actions.

**Step → verify:** Find a term beyond a truncated preview, jump to the second identical prompt, cancel over a committed match, resize a scrolled picker, and exercise help in monochrome and short windows.

## 17. Ship Markdown by default

After the startup comparison in [Performance and evidence](#performance-and-evidence), remove the mutually exclusive render build constraints in `render_default.go` and `render_glamour.go`. Keep escaped plain wrapping for the `m` switch, unsupported roles, unavailable width and renderer failure. Use the existing pinned Glamour with a compact in-memory style. Preserve width-bound renderer reuse and synchronization. Escape bodies through `terminal.EscapeText` before rendering and single-line fields through `terminal.EscapeField`. Restrict emitted controls to application styling. Keep the tagged build's numeric-entity preflight and final `safeMarkdownOutput` check on all new paths, including custom code highlighting. Admit valid UTF-8 text, tabs, LF and complete numeric SGR sequences only. On any other control or incomplete sequence discard all styled output for that unit and escape its original source. Validate before caching, clipping or painting. Test decimal and hexadecimal entities in prose, headings, table cells, image labels, inline code, links and literal escapes, including encoded SGR and OSC-52. Never emit a transcript-supplied clipboard or terminal command. Keep code and diff details literal.

Update `go.mod` commentary, `Makefile` and `.github/workflows/ci.yml`. Make `build-glamour` a compatibility alias for the regular build. Replace the guard excluding Glamour with coverage for both rendering modes in the default FTS5 build. Keep race and vet coverage. Confirm `.github/workflows/release.yml` already uses the standard tags. Convert the tagged renderer tests and `reader_markdown_bench_test.go` to always run. Keep historical feature documents intact.

**Step → verify:** Check the issue's heading, fenced Mermaid source and table plus a list in a normal release. Verify plain fallback, role exclusions, escaped controls, all three `t` states, and a complete `m` round trip without reflowing commands as prose. The earlier tagged-only tasks leave normal builds plain until this switch.

## 18. Verify the keyboard reader

Run the [measurement protocol](#performance-and-evidence) and repository checks below on the keyboard reader before tagging a release. Verify new shortcuts, the three tool modes and search across edits, mixed messages and sidecars. Document keyboard behavior and release linkage in `README.md`, `docs/reference/vault.md`, `docs/architecture.md` and `AGENTS.md`. The keyboard reader may ship independently. Keep mouse reporting off until the full mouse increment passes. If shipping independently, complete the same applicable review and verification steps as the final task for this scope.

**Step → verify:** Record fixture digests, performance decisions, hook observations and platform evidence, including missing measurements. Confirm no unimplemented mouse support is advertised.

## 19. Route wheel events

Pass `--no-mouse` from the vault command in `cmd/capy/vault.go` through `runVaultTUI` to `tui.Options`. With the flag set, omit application mouse reporting. During development exercise the complete captured path through the program options seam in tests. Only enable reporting by default once Task 22 passes. Use [Bubble Tea cell motion](https://pkg.go.dev/github.com/charmbracelet/bubbletea@v1.3.10#WithMouseCellMotion) in `app.go`. Keep the existing terminal teardown for deferred actions.

Route wheel events to the topmost scrollable screen. Use list, global results, raw, viewer, picker and help scrolling without sending printable keys into editors. Keep selected results in the visible window. Block underlying clicks during rename, project and deletion dialogs.

**Step → verify:** Exercise wheel events on each screen, including a scrolled result and a modal. Verify the opt-out on all three entry points.

## 20. Activate mouse targets

Derive hit coordinates from the same header, viewport, footer and overlay dimensions as View. A press and release over the same target without intervening drag invokes its normal keyboard action once. Ignore stale coordinates. No mouse gesture triggers restore, resume or deletion.

**Step → verify:** Run each launch path with and without the flag, wheel through views, click an unfocused marker and a scrolled outline entry. Test press-drag-release over a marker, a resize between events and clicks behind a modal.

## 21. Copy displayed selections

In `selection.go`, hold an anchor and extent as absolute layout row and grapheme boundaries tied to the active frame and layout revision. Derive cells from the same escaped, clipped display runs used for painting. Keep content and decorations separate so a literal bracket or border in code survives. Exclude injected find brackets and ANSI styles. For each selected row use only its displayed slice, respecting horizontal clipping. Preserve displayed row breaks. Support reverse drags. Keep selection separate from exact and fuzzy selection and disable underlying drag dispatch while a picker or editor owns input.

Share the selection extraction path between nonempty left-button release and `c`. Route both through `Model.requestCopy` so terminal eligibility of stderr is checked independently of stdout. A missing or redirected destination produces a readable status with no OSC-52 write to either stream. Never auto-copy a raw message or an empty selection. Use one application-generated base64 OSC-52 request per action via `actions.go`. Surface write errors without logging payloads. A successful write is a request, never a verified clipboard update. Keep the highlight through copy status and scrolling. Do not reflow the selected content just to show status. Clear selection on layout replacement or new click, ignore releases from prior revisions.

**Step → verify:** Decode the captured clipboard sequence from a test writer. Compare selected text against actual clipped rows and whole-message copy against decoded source. Include mixed direction drags, wide and combining characters, ANSI styling, control escapes, diff and find views, empty clicks, repeated `c` and a failing writer. Exercise both copy paths with a PTY on stdout and stderr redirected to a file or pipe. Verify zero clipboard bytes and an unavailable status in each case.

## 22. Extend a drag beyond the viewport

Use a short repeating Bubble Tea command only while dragging at the top or bottom edge. Clamp scroll to the layout and extend the endpoint into each newly visible row. Tag ticks with drag identity and layout revision. Stop on re-entry, release, boundary, cancellation, target change or teardown. Stale ticks must never restart a drag or request a copy.

**Step → verify:** Drive deterministic tick messages across several screens in both directions. Scroll with an existing selection. Release once and assert one copy with all intervening displayed rows. After cancel, resize or child navigation, inject an old tick and release and assert no motion or write. Enable mouse capture by default in `app.go` only with passing wheel, click, drag and terminal destination checks. Verify `--no-mouse` leaves terminal selection alone.

## 23. Verify terminal delivery and document controls

Exercise a real terminal with synthetic Claude and Codex archives, a narrow pane, mouse drag beyond an edge, disabled capture and a terminal without clipboard support. A pseudo-terminal can verify emitted sequences but cannot confirm OS clipboard delivery. Record commands, outcomes, missing evidence and the performance table alongside the feature before closing. Do not include archived text or keys.

Update `README.md`, `docs/reference/vault.md`, `docs/architecture.md` and stale build instructions in `AGENTS.md`. Explain preferences, help, copy behavior, mouse opt-out, terminal limitations, temporary reveals and the unchanged raw view. Review the release workflow and remove stale claims of opt-in Markdown. Document terminal-dependent Shift+drag and capture effects outside transcripts.

**Step → verify:** Exercise terminal and redirected outputs, literal controls and the complete keyboard-only path on both release platforms.

## 24. Release verification

Follow [CONTRIBUTING](../../../../CONTRIBUTING.md) with both synthetic keys and isolated credentials. Use the required captured execution route. Run focused FTS5 tests for the vault, TUI and CLI plus race coverage, `make build`, `make vet`, `make test`, `make test-race` and the opt-in latency protocol with `CAPY_FIND_BENCH=1`. Run `make bench-quality` and compare with the baseline per repository policy for search changes. Treat retrieval metrics and UI timings separately. Confirm the standard release build and compatibility target. Check Linux and macOS CI evidence or label outstanding platform gaps explicitly. Expand testing where changes affect shared decoder output, concurrency or terminal teardown.

**Step → verify:** Recheck changed paths since the keyboard milestone. Complete independent code and spec reviews and durably record or resolve findings before moving the documents.

## Wide content policy

Use the Markdown document's block structure and original byte ranges **before** word wrapping. Capture fenced and indented code plus table rows from the same whole-document parse, including container context and escaped pipes. Keep the surrounding Markdown document intact, with reference definitions and list context. The current whole-string Glamour entry point provides no protected-row contract. Before changing linkage, prove a block-aware path with the pinned parser on a nested list containing a fence and a reference defined after it. If the public rendering path cannot preserve a protected block, use the literal message fallback below rather than reparsing the rendered ANSI string. Render protected blocks out of band using typed row slots in the layout. Avoid a user-forgeable magic string. Where a nested construct cannot be isolated faithfully, prefer the complete escaped literal message with pan over losing text. Never pass an oversized fence through the ordinary Glamour document path, even as a discarded first attempt.

- Code has one logical row per source line, spaces and punctuation included. Highlight bounded blocks without document wrapping. Use a linear source pass. Before highlighting, if a block exceeds 64 KiB or 1,024 lines, emit escaped literal rows directly. These are conservative initial limits for this design, not upstream limits. Check both boundaries, very long single lines and unclosed fences. The [observed allocation cost](review-resolution.md#process-and-layout-measurements) justifies a bypass independent of syntax highlighting.
- For tables compute each column's maximum escaped display-cell width across headers and body, allowing for the actual padding and separators. Sum those widths and compare against the effective available width after indentation, borders and gutters. If too wide, generate aligned, unwrapped literal rows from the source cells, including every header. Store column widths once and generate padding for visible cells only, avoiding a matrix of padded strings. Preserve escaped delimiters, Unicode width and empty cells. Do this before Glamour can truncate or wrap columns. For fitting tables render from measured cells with explicit separators. Use the same measured rows even if the stock renderer would fit or wrap differently. No after-the-fact search for missing substrings.
- Share the output safety check across whole-document and protected rows. Validate raw styled text before clipping. Track presentation padding separately and omit it from retained payloads. Keep meaningful trailing code spaces and alignment between cells.

## Performance and evidence

Use `find_bench_test.go` as the methodological baseline. The [historical search protocol](../../done/vault-in-session-search/performance.md#task-6-complete-protocol--2026-10-02) times an already-open model. [Earlier measured runs](../../done/codex-vault-viewer/verification.md#find-latency-and-ownership) establish search behavior only. They do not establish that cached layouts meet this design's target.

1. Preserve `TestFindReferenceFixture`, its seed, digest and `TestFindLatency` cases unchanged. Generate deterministic synthetic **raw Claude and Codex JSONL** in Task 1. Freeze the bytes, per-platform digests, record counts and expected content-line counts independently of any future viewer structs. Build a 10,000-content-line workload at 100×30 per platform with Markdown tables, long code, repeated prompts, Unicode, queued prompts where supported, Codex phases, calls separated by edits and eventless patches. Feed the real decoders. Count source content lines before visibility, separately reporting resulting rows. Use the existing fixture for existing paths and these fixed inputs for new interactions. Add timed cases as their interactions land.
2. Compare the pre-feature checkout and candidate where paths overlap, using the same host, Go version, FTS5, synthetic keys, terminal dimensions and `GOMAXPROCS=2`. Record historical Glamour and plain baseline variants separately if measured. New actions have an absolute target. Do not infer speedup from unrelated historical medians.
3. Reuse `measureFindLatency` and the root Update → scheduled work → applied result → View boundary. Keep 100 completed samples per class, median, p95, maximum and allocation observations. Assert the correct target/content or range first. **Maximum ≤ 100 ms per class** for scroll, focus, tool cycle, independent visibility toggles, group expansion, turn/edit jumps, outline open/filter, find navigation and selection updates. Include first reveal from a fresh open state and repeated toggles as distinct classes. Include asynchronous work through the applied state. Exclude terminal repaint and external clipboard delivery.
4. Report separately cold opening through first usable view, width change, switching Markdown, retained heap after repeated open/back and reflow, and release binary size. Include the existing large synthetic input/edit benchmark and multi-megabyte prose. Check old layouts become collectible after workers retire. Record time to first readable plain frame and time to enriched frame separately. A cold operation is unacceptable if it keeps the UI from responding to scroll, cancel or quit within the common 100 ms budget once the active screen is available. Check with a held worker, plus a real timed run. Block release on a missed input budget, a stale swap, an unusable first frame awaiting enrichment, or retained growth from obsolete layouts. A slow rich layout alone calls for profiling, with the plain frame remaining usable. Compare the single 10,000-line fenced assistant response at initial width and after resize using `BenchmarkReaderMarkdownLayout`. Record cumulative allocation separately from retained memory, confirm the bypass ran, and check 5,000 versus 10,000 lines for renewed quadratic copying. Keep the existing timed search resize and restoration cases.
5. Before switching defaults and again before releasing, compare equivalent standard and rich builds on Linux and macOS. Alternate three rounds of 30 fresh invocations per path in an isolated synthetic project. Record binary sizes, `--version`, initialization traces and wall time through valid Claude PreToolUse and installed owner-bound Codex PreToolUse hooks. Include command dispatch, validate output and status and keep hook transport, setup and project trust unchanged. Record direct invocations separately from installed paths. The accepted Linux delta is about 10 ms. If a hook fails, misses a deadline or materially exceeds the expected overhead, hold the linkage switch or release for review. Missing platform data limits the claim.
6. Record all attempts and environment limits. If a gate fails, profile the responsible path and verify the fix under the same conditions. Reconsider virtualization only if measured layout cost warrants it. Avoid target changes or retries chosen for favorable results.

## Deferred work

- Mermaid source remains readable in a fenced block. Revisit diagram rendering separately with representative archived diagrams and a local terminal feasibility check.
- A persistent outline sidebar would compete for code and table width. Revisit if repeated overlay navigation proves disruptive on long sessions, starting with a narrow-screen comparison.
