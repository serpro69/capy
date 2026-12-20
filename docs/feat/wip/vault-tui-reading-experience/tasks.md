# Vault TUI reading experience tasks

> Design: [design.md](design.md) · [Issue #175](https://github.com/serpro69/capy/issues/175)
>
> Implementation: [implementation.md](implementation.md)
>
> Status: pending
>
> Created: 2026-12-20
>
> Not Doing: persistent preferences, archive or index changes, CLI export or MCP format changes, exact agent UI replication, external rendering or network services

[Review decisions](review-resolution.md) explain the revised ordering. Tasks 1–18 deliver the keyboard reader. The complete mouse increment can follow separately. Do not release intermediate capture states. Verify and document each shipped scope.

Paths without a repository prefix are under `internal/vault/tui/`. Each task includes the tests for its behavior. Extend `reader_bench_test.go` as each timed interaction lands. Capture the baseline described in [Performance and evidence](implementation.md#performance-and-evidence) before changing the measured path, or measure the recorded base revision separately. Dependencies describe required behavior. Shared files may still require coordination.

## Task 1. Paint marker focus on visible rows

- **Status:** pending
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** Task 4
- **Docs:** [Paint marker focus on visible rows](implementation.md#1-paint-marker-focus-on-visible-rows)

- [ ] 1.1 Change `render.go` and `viewer.go` to paint focus in the visible window and avoid recounting long bodies.
- [ ] 1.2 Check `marker_nav_test.go` for on-screen focus, wraparound and absence of whole-content replacement.
- [ ] 1.3 Freeze the raw companion generator and digests in `reader_bench_test.go` before adding viewer metadata. Add the focus baseline.

## Task 2. Scroll and restore prepared rows

- **Status:** pending
- **Depends on:** Task 1
- **Size:** M
- **Can run in parallel with:** Task 4
- **Docs:** [Scroll and restore prepared rows](implementation.md#2-scroll-and-restore-prepared-rows)

- [ ] 2.1 Use explicit normal layout bounds in `viewer.go`, `viewer_targets.go` and `viewer_find.go` for pages, markers, returns and bottom clamping.
- [ ] 2.2 Check raw, child, sidecar, plain find and same-width returns at a clamped final page.

## Task 3. Keep assistant prose and calls distinct

- **Status:** pending
- **Depends on:** —
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Keep assistant prose and calls distinct](implementation.md#3-keep-assistant-prose-and-calls-distinct)

- [ ] 3.1 Extend `internal/vault/transcript_inputs.go` and `internal/vault/transcript.go` with ordered part spans and linked detail identities. Preserve canonical search fields and existing child mappings.
- [ ] 3.2 Use source ownership in `viewer.go` and `app.go` for whole-message `c`. Separate distinct paragraphs with a blank line for rendering and copy. Preserve continuous constructs and omit injected call summaries.
- [ ] 3.3 Verify text → call → text, literal arrows, launches, duplicate call IDs, large inputs, detail copy and stable local-find offsets.
- [ ] 3.4 Record physical call lines at Codex `attachCall`. Check that a call on each side of a patch stays on its own side while scanner and export outputs remain identical.

## Task 4. Recognize all edit outcomes

- **Status:** pending
- **Depends on:** —
- **Size:** S
- **Can run in parallel with:** Task 1, Task 2
- **Docs:** [Recognize all edit outcomes](implementation.md#4-recognize-all-edit-outcomes)

- [ ] 4.1 Set the edit classification in both `internal/vault/transcript.go` and `internal/vault/transcript_changes.go` and use it for marker presentation.
- [ ] 4.2 Verify Claude diffs, successful eventless Codex diffs, ordinary failures, unavailable hunks and unconfirmed outcomes.

## Task 5. Hide system text and reveal local hits

- **Status:** pending
- **Depends on:** Task 2, Task 3
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Hide system text and reveal local hits](implementation.md#5-hide-system-text-and-reveal-local-hits)

- [ ] 5.1 Add the `s` preference and an ordered visibility projection in `viewer.go` and `visibility.go`. Keep the full canonical scope and restore the nearest visible anchor.
- [ ] 5.2 Bind plain search rows in `find_render.go` and `viewer_find.go` to canonical owners. Keep one transient reveal, preserve expansions and reject stale results.
- [ ] 5.3 Test hidden system hits, exact and fuzzy selection, cancel, clear, detail back, empty views, resize and raw return.

## Task 6. Open hidden global results

- **Status:** pending
- **Depends on:** Task 5
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Open hidden global results](implementation.md#6-open-hidden-global-results)

- [ ] 6.1 Use explicit search provenance in `app.go` and canonical group resolution in `viewer_targets.go`. Reveal available source context even for line zero.
- [ ] 6.2 Verify same-line anchors, a first-line result, sidecar and child return, omitted records and a normal opening with no reveal.

## Task 7. Read without commands

- **Status:** pending
- **Depends on:** Task 4, Task 5, Task 6
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Read without commands](implementation.md#7-read-without-commands)

- [ ] 7.1 Add hidden and full tool views to `visibility.go` and `viewer.go`. Keep existing collapse rules and prevent placeholder, result or header leakage.
- [ ] 7.2 Render complete prose in `render.go` when tools are hidden. Retain source order on interruption. Resolve matches to hidden parts of mixed messages.
- [ ] 7.3 Test both platforms with split fences and references, tool-only sessions, multiple elements on one line and visibility changes during navigation. Retain existing full-mode assertions.
- [ ] 7.4 Ship the `t` hint with the first hidden view. Check that no visible calls enter the Markdown renderer.

## Task 8. Expand a group

- **Status:** pending
- **Depends on:** Task 7
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Expand a group](implementation.md#8-expand-a-group)

- [ ] 8.1 Build runs in physical viewer order in `visibility.go`. Apply the design's exact name mapping, including other and result-only groups. Count linked input once.
- [ ] 8.2 Add grouped mode to `t` and an expandable, single-row header in `render.go` and `viewer.go`. Preserve individual detail markers and explicit expansion independently of reveals.
- [ ] 8.3 Test hidden → grouped → full cycling, two groups, unknown tools, hidden boundaries and search through a collapsed group.
- [ ] 8.4 Test `codex_changes_legacy_test.go` ordering through the TUI with edits shown and hidden. Verify two groups around the event and no command inference from shell text.

## Task 9. Filter edits independently

- **Status:** pending
- **Depends on:** Task 4, Task 5
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Filter edits independently](implementation.md#9-filter-edits-independently)

- [ ] 9.1 Add `d` with an immediate hint for edit visibility. Preserve detail access.
- [ ] 9.2 Exercise the eventless Codex success and each structured outcome under `d`, tool visibility and hidden search.

## Task 10. Style and filter progress and times

- **Status:** pending
- **Depends on:** Task 3, Task 5
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Style and filter progress and times](implementation.md#10-style-and-filter-progress-and-times)

- [ ] 10.1 Carry optional Codex commentary through `internal/vault/codex_types.go`, `internal/vault/codex_decoder.go` and `internal/vault/transcript_model.go`. Forward it with the existing recorded time in `internal/vault/transcript.go`.
- [ ] 10.2 Dim commentary and support `T` using the shared preferences. Omit unknown times and preserve ordinary prose for absent or unknown phases.
- [ ] 10.3 Test Claude snapshots, queued prompts, Codex phase variants, mixed messages and unchanged scanner/export goldens.
- [ ] 10.4 Wire `p` in `viewer.go` independently of tool activity. Check that hiding commentary never hides a visible call.

## Task 11. Reflow without blocking navigation

- **Status:** pending
- **Depends on:** Task 2, Task 5
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Reflow without blocking navigation](implementation.md#11-reflow-without-blocking-navigation)

- [ ] 11.1 Use `viewer_find.go` scheduling and immutable target snapshots for initial enrichment and width reflow. Keep a readable first frame and previous clipped rows.
- [ ] 11.2 Apply only current results in `viewer.go` at the live anchor. Exercise rapid resizes, stale results, search, return, quit and errors.

## Task 12. Reuse layouts when switching modes

- **Status:** pending
- **Depends on:** Task 11, Task 7
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Reuse layouts when switching modes](implementation.md#12-reuse-layouts-when-switching-modes)

- [ ] 12.1 Implement width, content, role, mode and style dependent layouts in `render.go` with immutable rows. Drop obsolete layouts and strip only generated right padding.
- [ ] 12.2 Wire `m` through `app.go` and `viewer.go`. Use the pending-layout path for mode changes and newly revealed Markdown.
- [ ] 12.3 Count actual layout calls across repeated toggles. Verify anchor restoration, cache release after nested returns and absence of stale content for a replaced source.

## Task 13. Pan intact code and tables

- **Status:** pending
- **Depends on:** Task 12
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Pan intact code and tables](implementation.md#13-pan-intact-code-and-tables)

- [ ] 13.1 Before Glamour wrapping, extract code and measure table widths as specified in the wide content policy. Retain intact rows and bypass expensive large-block rendering.
- [ ] 13.2 Pan all visible overflow regions independently in `viewer.go`. Check cell boundaries and reset.
- [ ] 13.3 Test a short page and a clamped bottom page with two wide regions, punctuated code, intact headers, last-cell sentinels and the large-fence benchmark.

## Task 14. Style the conversation

- **Status:** pending
- **Depends on:** Task 10, Task 12
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Style the conversation](implementation.md#14-style-the-conversation)

- [ ] 14.1 Style prompts, assistant continuations, progress, help and monochrome cues in `styles.go` and `render.go`. Apply the terminal palette to Markdown and highlighting.
- [ ] 14.2 Check the mockup at 100×30 and 40×9 with ANSI colors and no color. Keep borders and status text outside copy.

## Task 15. Jump by turn and edit

- **Status:** pending
- **Depends on:** Task 9
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Jump by turn and edit](implementation.md#15-jump-by-turn-and-edit)

- [ ] 15.1 Index canonical prompt and edit targets in `navigation.go`. Wire `{}` and `()` in `viewer.go`, preserving visible-marker keys and temporarily revealing a hidden edit.
- [ ] 15.2 Show current turn and scroll progress in the header. Keep separate reading and navigation targets when the viewport is clamped.
- [ ] 15.3 Test duplicate and queued prompts, preamble, no targets, last-page wrapping and return from a child. Include eventless Codex edits with `d` off.

## Task 16. Browse prompts and help

- **Status:** pending
- **Depends on:** Task 15
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Browse prompts and help](implementation.md#16-browse-prompts-and-help)

- [ ] 16.1 Implement `outline.go` using `find_fuzzy.go` and the picker window conventions. Match full prompts, keep chronological turn numbers, and handle accept or cancel.
- [ ] 16.2 Route input through `app.go`, including `o` and `?`. Add scrollable contextual help and a compact footer in `viewer.go`.
- [ ] 16.3 Test truncated and duplicate prompts, overlay resize, narrow and monochrome terminals, action keys during input and cancelling above an active find.

## Task 17. Ship Markdown by default

- **Status:** pending
- **Depends on:** Task 8, Task 13, Task 14, Task 16
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Ship Markdown by default](implementation.md#17-ship-markdown-by-default)

- [ ] 17.1 Convert `render_default.go` and `render_glamour.go` to the regular FTS5 build. Keep runtime plain fallback and both sets of renderer tests. Update `Makefile`, `go.mod` commentary and the CI linkage guard.
- [ ] 17.2 Verify a list plus issue #175's table, Mermaid source and heading in a normal release. Check fallback, role exclusions and terminal escaping.
- [ ] 17.3 Preserve control safety on every rendering path and carry the benchmark into the default build. Compare installed Claude and Codex hook startup and mixed-message display before changing defaults.

## Task 18. Verify the keyboard reader

- **Status:** pending
- **Depends on:** Task 17
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Verify the keyboard reader](implementation.md#18-verify-the-keyboard-reader)

- [ ] 18.1 Finish the raw fixture workloads and timed cases in `reader_bench_test.go`. Record keyboard results, allocation and startup comparisons and required suite results.
- [ ] 18.2 Update build and keyboard documentation. Confirm the keyboard-only increment can ship with native selection and no capture.

## Task 19. Route wheel events

- **Status:** pending
- **Depends on:** Task 16
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Route wheel events](implementation.md#19-route-wheel-events)

- [ ] 19.1 Wire `--no-mouse` through `cmd/capy/vault.go`, `runVaultTUI` and `app.go`. Exercise cell motion through the options seam, reserving default activation for Task 22.
- [ ] 19.2 Route wheel events to the active pane through existing scroll paths. Keep global results and the outline cursor inside their visible windows.
- [ ] 19.3 Verify list, search, show and raw behavior with capture enabled and disabled, including editor and modal isolation.

## Task 20. Activate mouse targets

- **Status:** pending
- **Depends on:** Task 8, Task 19
- **Size:** S
- **Can run in parallel with:** —
- **Docs:** [Activate mouse targets](implementation.md#20-activate-mouse-targets)

- [ ] 20.1 In `app.go` and `viewer.go`, translate visible coordinates into marker and outline identities. Reuse keyboard actions only on stationary release over the original target.
- [ ] 20.2 Test scrolled and unfocused targets, blocked clicks behind overlays, stale release after resize and a drag beginning on a marker.

## Task 21. Copy displayed selections

- **Status:** pending
- **Depends on:** Task 13, Task 14, Task 20
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Copy displayed selections](implementation.md#21-copy-displayed-selections)

- [ ] 21.1 Add absolute grapheme-aware selection in `selection.go`. Paint only the visible intersection in normal and find views. Exclude layout decorations and honor horizontal offsets.
- [ ] 21.2 Route a completed drag and `c` through `app.go` and `actions.go`. Send one OSC-52 request, report writer errors and retain the highlight through status updates.
- [ ] 21.3 Check exact displayed bytes, reverse and multiline drags, Unicode, escaped controls, no hidden text, cancellation, repeat copy and original Markdown without a selection.
- [ ] 21.4 Use `requestCopy` on both paths. Verify automatic and explicit requests are suppressed with terminal stdout and redirected stderr, including file and pipe cases.

## Task 22. Extend a drag beyond the viewport

- **Status:** pending
- **Depends on:** Task 18, Task 21
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Extend a drag beyond the viewport](implementation.md#22-extend-a-drag-beyond-the-viewport)

- [ ] 22.1 Add edge scrolling in `selection.go` and `app.go` with drag and layout identities. Stop on release, cancellation, re-entry or bounds.
- [ ] 22.2 Verify multiple pages in both directions, retained highlight during scroll, one copy on release and inert stale ticks after resize or a target switch.
- [ ] 22.3 Enable default capture with the complete interaction set and test the opt-out.

## Task 23. Verify terminal delivery and document controls

- **Status:** pending
- **Depends on:** Task 22
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Verify terminal delivery and document controls](implementation.md#23-verify-terminal-delivery-and-document-controls)

- [ ] 23.1 Record mouse and clipboard checks on both target platforms. Confirm no copy on stale release and no payload in redirected logs.
- [ ] 23.2 Run `$kk:document` on mouse, auto-copy, Shift+drag limitations and opt-out instructions. Check list, global search, raw and dialogs.

## Task 24. Release verification

- **Status:** pending
- **Depends on:** Task 23
- **Size:** M
- **Can run in parallel with:** —
- **Docs:** [Release verification](implementation.md#24-release-verification)

- [ ] 24.1 Run `$kk:test` with the [measurement protocol](implementation.md#performance-and-evidence), synthetic keys, focused FTS5 and race suites, repository build, vet, tests and quality checks. Record commands, all results and evidence limits.
- [ ] 24.2 Run `$kk:review-code Go` and `$kk:review-spec` against all three documents. Resolve material findings and record remaining issues durably with their next action.
- [ ] 24.3 After verification and review, move the completed feature to `docs/feat/done/` and repair references. Keep pending work open if evidence is missing.

## Dependency Graph

Each line lists all direct prerequisites to the left of the arrow. Tasks 1, 3 and 4 can start independently.

```text
              1 -> 2  Scroll and restore prepared rows
           2, 3 -> 5  Hide system text and reveal local hits
              5 -> 6  Open hidden global results
        4, 5, 6 -> 7  Read without commands
              7 -> 8  Expand a group
           4, 5 -> 9  Filter edits independently
           3, 5 -> 10  Style and filter progress and times
           2, 5 -> 11  Reflow without blocking navigation
          11, 7 -> 12  Reuse layouts when switching modes
             12 -> 13  Pan intact code and tables
         10, 12 -> 14  Style the conversation
              9 -> 15  Jump by turn and edit
             15 -> 16  Browse prompts and help
  8, 13, 14, 16 -> 17  Ship Markdown by default
             17 -> 18  Verify the keyboard reader
             16 -> 19  Route wheel events
          8, 19 -> 20  Activate mouse targets
     13, 14, 20 -> 21  Copy displayed selections
         18, 21 -> 22  Extend a drag beyond the viewport
             22 -> 23  Verify terminal delivery and document controls
             23 -> 24  Release verification
```
