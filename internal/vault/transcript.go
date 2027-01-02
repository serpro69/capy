package vault

import (
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// transcript.go is the TUI viewer's consumer over the transcript model. Like
// render.go (`vault show`) it decodes a session with the platform's Decoder and
// renders faithfully and unsanitized (the viewer shows the user's own local
// archive verbatim); unlike render.go it records each message's source-line
// anchor, makes the collapse decision explicit (A1), carries reconstructed
// diffs (A3) and surfaces subagent launch points as separate marker messages so
// the TUI can scroll to a search hit (line_index) and open a subagent — or, for
// a platform that records the child's uuid, a child session — standalone.
//
// It lives in package vault, not internal/vault/tui, because the transcript
// model and the display policy helpers (excludedResultTools, prefixToolResult,
// …) are here and unexported; the tui package stays pure presentation
// (lipgloss + scrolling) over the TranscriptMessage slice this returns.

// Display roles for TUI styling. The message roles mirror render.go's display*
// constants (kept identical so a future merge is trivial); RoleSubagent is a
// launch-point marker, not a transcript message.
const (
	RoleUser      = displayUser      // "user"
	RoleAssistant = displayAssistant // "assistant"
	RoleTool      = displayTool      // "tool"
	RoleSystem    = displaySystem    // "system"
	RoleSubagent  = "subagent"       // launch-point marker
)

// collapseToolResultLines / collapseToolResultBytes bound inline tool results and
// executable inputs in the TUI viewer: a RoleTool body exceeding either is
// collapsed to a focusable, openable marker that expands on demand. Excluded-tool
// results (excludedResultTools — Read/NotebookRead) collapse regardless of size.
// Plain `vault show` is unaffected: it renders via render.go's displayMessages,
// not ParseTranscript.
//
// The values are rough "would a reader rather page past this?" heuristics — ~20
// lines is about a viewport, ~2000 bytes catches a verbose single-line blob.
// Constants for now; validate against real sessions before exposing as config.
const (
	collapseToolResultLines = 20
	collapseToolResultBytes = 2000
)

// TranscriptMessage is one renderable unit for the viewer. Body is the composed,
// unsanitized display text (may be multi-line). SourceLine is the 0-based line of
// the originating entry in this transcript's source JSONL — the canonical/first
// line for a deduplicated assistant snapshot, matching the FTS scanner's
// line_index, so a search hit scrolls to the same place. AgentID/ChildUUID/
// Openable are set only on RoleSubagent markers; Collapsed/ToolSummary only on
// RoleTool messages.
type TranscriptMessage struct {
	// Parts describes the original assistant body without changing its search
	// bytes. A launch with no assistant body carries its own physical line.
	Parts      []TranscriptPart `json:"-"`
	LaunchLine *int             `json:"-"`

	Role       string
	Body       string
	SourceLine int
	AgentID    string // RoleSubagent only: the mapped Claude subagent sidecar id ("" when unmatched)
	Openable   bool   // RoleSubagent only: AgentID resolves to an archived sidecar, or ChildUUID is set

	// ChildUUID is the spawned child SESSION's uuid when the platform records it
	// on the launch (Codex spawn_agent → Launch.ChildUUID). A marker with a
	// ChildUUID is Openable as a session, not a sidecar; the tui root model
	// resolves it through the store (design § TUI). Empty for Claude, whose
	// markers map onto sidecar ids by count (AgentID). Omitted from JSON when
	// empty so the Claude transcript goldens (golden_test.go) are unchanged.
	ChildUUID string `json:",omitempty"`

	// Heading optionally overrides the role-derived display heading. Tool
	// details retain RoleTool styling, Markdown bypass and navigation semantics.
	Heading string `json:",omitempty"`

	// SourceAnchor prefers this message for global source-line jumps when its
	// appended detail markers share the same SourceLine. Local navigation and
	// resize restoration continue to use message ordinals.
	SourceAnchor bool `json:",omitempty"`

	// Collapsed marks a RoleTool message the viewer renders as a focusable,
	// openable marker (expand-on-demand) rather than inline — an excluded-tool body
	// or one over the collapseToolResult* thresholds (A1). Recorded edit groups
	// and associated successful patch results also collapse regardless of size.
	// Body carries the complete result, input or edit detail; ToolSummary is the
	// compact call label ("Read /path", "exec · input") shown on the marker row.
	Collapsed   bool
	ToolSummary string

	// Edit classifies a RoleTool message as a file edit: a result whose diff was
	// reconstructed (A3), or a recorded edit group in any state, including one
	// with no hunks. The evidence is decoded, never a tool name, so an ordinary
	// patch output is not an edit. The marker shows ToolSummary's counts or
	// outcome instead of a line count. Producers set it only alongside
	// Collapsed; an opened detail keeps it. Kept out of JSON so the transcript
	// goldens are unchanged.
	Edit bool `json:"-"`

	// Diff marks an Edit whose Body carries rendered hunks. Groups may include
	// unavailable-data/status sections. The viewer colors it by line prefix on
	// expand (tui render.go renderDiffBody). Set only alongside Edit.
	Diff bool

	// Queued marks a RoleUser message recovered from a queued_command attachment
	// (A2) — a prompt the user submitted while the assistant was mid-turn. The
	// viewer annotates its header "· queued"; it is otherwise a normal user turn.
	Queued bool

	// Time is the recorded time of the entry the message stands for, zero when
	// the entry carries none. A marker appended for one call of an assistant
	// entry has none: the entry's time belongs to its message alone. Progress
	// marks an assistant message decoded as interim commentary
	// (Entry.Commentary), which the viewer subdues and can hide. Both are kept
	// out of JSON so the transcript goldens are unchanged.
	Time     time.Time `json:"-"`
	Progress bool      `json:"-"`
}

// SubagentRelPath returns the vault_files relative path that stores a subagent
// transcript, the inverse of import.go's subagentID(). The viewer uses it to
// fetch a subagent's bytes from the session's File set when opening it standalone.
func SubagentRelPath(id string) string {
	return "subagents/agent-" + id + ".jsonl"
}

// SubagentIDFromPath returns the agent id for a subagents/agent-<id>.jsonl path
// (ok=false for any other sidecar), so the tui package can enumerate a session's
// subagents without re-implementing the path convention.
func SubagentIDFromPath(rel string) (string, bool) {
	id := subagentID(rel)
	return id, id != ""
}

// ParseTranscript decodes a session (or Claude subagent sidecar) archived from
// platform p into ordered display messages for the TUI viewer. Task/Agent
// launches become RoleSubagent marker messages; when the number of markers
// WITHOUT a ChildUUID equals len(subagentIDs) those markers are mapped to the ids
// in order and become Openable (a best-effort launch-point→file mapping — Claude
// JSONL carries no verified tool_use↔agent-id link, so on any count mismatch
// markers stay visible but non-openable and search-jump, which is exact, remains
// the reliable path). A marker whose launch records the child session's uuid
// (Codex) is Openable through ChildUUID regardless of the count mapping. Pass
// nil subagentIDs for a subagent transcript (no nested markers expected).
//
// Malformed lines are skipped by the decoder (ADR-021), so the returned slice
// may be incomplete for a corrupt blob — the viewer shows what parsed rather than
// failing the whole session. An empty blob yields nil; so does a platform that
// cannot be decoded (logged — see decodeForDisplay).
func ParseTranscript(p Platform, raw []byte, subagentIDs []string) []TranscriptMessage {
	return transcriptMessages(decodeForDisplay(p, raw, "transcript"), subagentIDs)
}

// transcriptMessages is the TUI consumer over the transcript model: it walks the
// decoded entries in order and emits one TranscriptMessage per message, plus
// input and launch markers. This is where every VIEWER policy lives (the
// decoder is pre-policy — see transcript_model.go):
//
//   - A Human entry is a RoleUser message anchored to its LineIndex.
//   - A FileChange entry is one collapsed Edit group whatever its recorded
//     state (viewerFileChangeMessage).
//   - A ToolResult with a Diff is a collapsed Edit marker (ToolSummary carries
//     the "+a −b" stat, Body the unified diff) even when its Body is empty
//     (D18); otherwise an empty Body is skipped, an excludedResultTools result or
//     one over the collapse thresholds is a collapsed marker with the full Body,
//     and everything else is inline with the CallSummary prefix (viewerToolMessage).
//     Without a Diff a result is tool activity, even beside a recorded group.
//   - An Assistant message keeps one body in part order, with compact
//     placeholders for long executable inputs. Input and launch markers
//     follow the body in call order (D19).
//   - A System entry is shown unless SearchOnly (D7).
//   - The message that stands for an entry carries its recorded time, and an
//     assistant message its commentary phase (Time, Progress).
//
// Output for Claude sessions is byte-identical to the pre-model parser
// (golden_test.go, parity_canary_test.go). A nil transcript yields nil. An entry
// of unknown Kind is skipped with a warning — a decoder bug, never valid input.
func transcriptMessages(t *Transcript, subagentIDs []string) []TranscriptMessage {
	if t == nil {
		return nil
	}
	var msgs []TranscriptMessage
	var markerIdx []int // indices in msgs of RoleSubagent markers without a ChildUUID (count-based mapping)
	changeStates := make(map[string]FileChangeState)
	outputAliases := executableOutputAliases(t.Entries)
	for _, e := range t.Entries {
		if e.Kind == EntryFileChange && e.FileChange != nil && e.FileChange.ID != "" {
			changeStates[e.FileChange.ID] = e.FileChange.State
		}
	}
	for _, e := range t.Entries {
		switch e.Kind {
		case EntryFileChange:
			if e.FileChange != nil {
				msgs = append(msgs, viewerFileChangeMessage(e, t.Meta.CWD))
			}
		case EntryHuman:
			msgs = append(msgs, TranscriptMessage{Role: RoleUser, Body: e.Text, SourceLine: e.LineIndex, Queued: e.Queued, Time: e.Timestamp})

		case EntryToolResult:
			if alias := outputAliases[e.CallID]; alias != "" {
				e.CallSummary = alias // viewer-local copy; shared consumers keep the original
			}
			if e.FileChangeID != "" && e.ReportedSuccess && e.Body != "" && changeStates[e.FileChangeID] == FileChangeCompleted {
				msgs = append(msgs, TranscriptMessage{
					Role: RoleTool, Body: e.Body, SourceLine: e.LineIndex, Heading: "Tool result",
					Collapsed: true, ToolSummary: "apply_patch · output", Time: e.Timestamp,
				})
				continue
			}
			if m, ok := viewerToolMessage(e); ok {
				msgs = append(msgs, m)
			}

		case EntryAssistant:
			assistant, details := assistantBodyAndDetails(e)
			if assistant.Body != "" {
				msgs = append(msgs, assistant)
			}
			for _, detail := range details {
				detail.SourceLine = e.LineIndex
				if detail.Role == RoleSubagent && detail.ChildUUID == "" {
					markerIdx = append(markerIdx, len(msgs))
				}
				msgs = append(msgs, detail)
			}

		case EntrySystem:
			if e.SearchOnly {
				continue
			}
			msgs = append(msgs, TranscriptMessage{Role: RoleSystem, Body: e.Text, SourceLine: e.LineIndex, Time: e.Timestamp})

		default:
			// Fail loud, not silent: an unknown Kind (including the EntryUnknown
			// zero value) is a decoder bug, and dropping it without a trace would
			// hide it. Output is unaffected for valid input.
			slog.Warn("vault transcript: skipping transcript entry of unknown kind",
				"platform", t.Meta.Platform, "line", e.LineIndex, "kind", e.Kind)
		}
	}

	// Best-effort launch-point→sidecar mapping (Claude, D23): only when every
	// count-mapped marker pairs with an archived subagent (counts align) do we
	// make them openable. Otherwise the mapping is ambiguous, so they stay
	// visible-only and search-jump (exact) is the way in.
	if len(markerIdx) > 0 && len(markerIdx) == len(subagentIDs) {
		for k, mi := range markerIdx {
			msgs[mi].AgentID = subagentIDs[k]
			msgs[mi].Openable = true
		}
	}
	return msgs
}

// viewerToolMessage applies the viewer's tool-result policy to one ToolResult
// entry (ok=false when nothing is shown). The decision order is load-bearing for
// byte-identical Claude output: a Diff wins even over an empty Body (D18 — an
// Edit whose success body is empty but whose patch is not), then an empty Body
// is skipped, then the collapse decision — excluded tool, or over the size/line
// threshold — is made explicitly rather than baked into a display string, so a
// collapsed marker can expand to the full Body on demand (A1). An inline
// (non-collapsed) result keeps the summary-prefixed body, as `show` renders it.
func viewerToolMessage(e Entry) (TranscriptMessage, bool) {
	if e.Diff != nil {
		return TranscriptMessage{
			Role: RoleTool, Body: e.Diff.Text, SourceLine: e.LineIndex,
			Collapsed:   true,
			ToolSummary: fmt.Sprintf("%s (+%d −%d)", e.CallSummary, e.Diff.Added, e.Diff.Removed),
			Edit:        true,
			Diff:        true,
			Time:        e.Timestamp,
		}, true
	}
	if e.Body == "" {
		return TranscriptMessage{}, false
	}
	if excludedResultTools[e.CallName] || overCollapseThreshold(e.Body) {
		// Carry the full body for the open target; the marker shows the compact
		// summary + line count (see tui toolMarkerRow).
		return TranscriptMessage{
			Role: RoleTool, Body: e.Body, SourceLine: e.LineIndex,
			Collapsed: true, ToolSummary: e.CallSummary, Time: e.Timestamp,
		}, true
	}
	return TranscriptMessage{Role: RoleTool, Body: prefixToolResult(e.CallSummary, e.Body), SourceLine: e.LineIndex, Time: e.Timestamp}, true
}

// overCollapseThreshold reports whether a tool result or executable input is
// large enough to collapse in the viewer — by line count or byte size, so both a
// many-line log and a single huge line collapse.
func overCollapseThreshold(body string) bool {
	// Bound newline counting to small bodies; inputs can be megabytes long.
	return len(body) > collapseToolResultBytes || strings.Count(body, "\n")+1 > collapseToolResultLines
}
