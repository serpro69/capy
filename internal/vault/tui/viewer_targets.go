package tui

import (
	"fmt"

	"github.com/serpro69/capy/internal/vault"
)

type viewerTargetKind uint8

const (
	viewerTargetMain viewerTargetKind = iota + 1
	viewerTargetSidecar
	viewerTargetTool
)

// A tool inherits its containing transcript's source, including a sidecar's
// platform and archive path. The owning session never changes on local opens.
type viewerTranscriptSource struct {
	session  string
	subagent string
	platform vault.Platform
}

type viewerTarget struct {
	kind   viewerTargetKind
	source viewerTranscriptSource
	scope  string
	label  string
	// Tool provenance uses the original scope and message/field, never a
	// SourceLine lookup (several messages can share one physical JSONL line).
	ownerScope string
	origin     findPosition
	// A search-selected tool is a presentation of its immediate parent's scope.
	// It occupies one replaceable frame until a visible hit, clear, or back.
	searchSelected bool
}

// A frame owns one target's presentation and committed search. Parsed messages,
// rendered rows, corpus, projection and result slices are immutable and shared.
// Viewport offsets, marker focus and query/selection are values. clone detaches
// work/editor state; neither a suspended frame nor a transaction owns a worker.
type viewerTargetFrame struct {
	target        viewerTarget
	active        renderedTranscript
	vp            readerViewport
	focusedMarker int
	// reveal is what this frame shows against the preferences: one message, or
	// a global result's source group. It follows each applied layout: a
	// selected occurrence replaces it, a draft without one keeps it, and a
	// cleared search leaves its message revealed.
	reveal reveal
	// opened are the tool groups the reader opened in this frame (toggleGroup).
	// No reveal, search or tool mode changes them.
	opened *openGroups
	// pan holds the reader's horizontal offset for each wide region of the
	// rows on screen, by its position in active.wide. Nil until the reader
	// pans, and again once other rows are installed (withLayout). It is
	// replaced on every change, never written in place.
	pan []int
	// targets are the prompts and edits of the transcript the frame was opened
	// on (navigation.go). A tool detail uses none, whatever it holds: a detail
	// that a search opened shares the frame of its owner.
	targets *navIndex
	// goal is the target of the reader's last prompt or edit jump, which the
	// window shows as near its first row as the last page allows. It stands
	// until the reader scrolls or moves the focus, and every normal layout the
	// frame installs lands on it again (landOnGoal).
	goal      jumpTarget
	find      findController
	wrapWidth int
	anchor    findPosition // captured when suspended; vp owns the live offset
}

func (f viewerTargetFrame) clone() viewerTargetFrame {
	f.find = findController{
		ctx: f.find.ctx, epoch: f.find.epoch, revision: f.find.revision,
		layout: f.find.layout, applied: f.find.applied, view: f.find.view,
		err: f.find.err, wrapped: f.find.wrapped,
	}
	return f
}

func (m viewerModel) inDetail() bool {
	return m.target.kind == viewerTargetSidecar || m.target.kind == viewerTargetTool
}

func (m viewerModel) activePlatform() vault.Platform { return m.target.source.platform.OrClaude() }

// targetSnapshot is also the editor's transaction snapshot. It captures actual
// prepared width and any restoration in flight, not merely terminal dimensions.
func (m viewerModel) targetSnapshot() findSnapshot {
	f := m.viewerTargetFrame.clone()
	f.anchor = m.findReadingAnchor()
	if f.find.view.plain {
		f.wrapWidth = f.find.view.projection.width
	} else if m.find.latest != nil && m.find.latest.normal {
		f.wrapWidth = m.find.view.normalWidth
	}
	snapshot := findSnapshot{frame: f, parents: m.parents}
	// A pending restoration decides where the frame resumes. A keepPlace
	// request and a reflow have no position of their own: the reader's place
	// is the live one, and a reflow is queued again for whatever rows the
	// frame then has (ensureLayout).
	if desired := m.find.latest; desired != nil && (desired.normal || desired.restoreAnchor) && !desired.keepPlace && !desired.follow {
		snapshot.normalRestore, snapshot.frame.anchor = desired.normal, desired.anchor
	}
	return snapshot
}

func (m viewerModel) pushTarget(target viewerTarget, messages []vault.TranscriptMessage, line int, shown reveal) viewerModel {
	if m.find.editing {
		m = m.cancelFind()
	}
	saved := m.targetSnapshot()
	// A pending clear must survive suspension even if plain rows are still on
	// screen. Retain its desired restoration in the saved controller.
	if saved.normalRestore {
		r := findRequest{normal: true, restoreAnchor: true, anchor: saved.frame.anchor}
		saved.frame.find.latest = &r
	}
	// Force append to detach the slice from earlier Bubble Tea value models.
	m.parents = append(m.parents[:len(m.parents):len(m.parents)], saved.frame)
	m = m.resetFind()
	m.target = target
	rt := draftTranscript(m.activePlatform(), messages, m.styles, m.contentWidth(),
		frameFilter(m.prefs, shown, nil, target.kind == viewerTargetTool))
	return m.setActive(rt, rt.rowForJump(line))
}

func (m viewerModel) returnToParent() viewerModel {
	n := len(m.parents)
	if n == 0 {
		return m
	}
	saved := m.parents[n-1]
	// Copy the retained prefix so discarded targets do not stay in the backing
	// array, and previous value models retain their own stack.
	m.parents = append([]viewerTargetFrame(nil), m.parents[:n-1]...)
	m = m.resetFind()
	return m.restoreTarget(saved)
}

// restoreTarget resumes a detached frame under the caller's fresh execution
// epoch. Local back, child return and raw return share the same position and
// pending-clear contract. Set the viewer dimensions and preferences before
// calling: rows prepared under another width or other preferences are stale.
// Normal rows are laid out under the current filter at once, at the width
// they have, and the scheduler reflows them to a new one (ensureLayout).
func (m viewerModel) restoreTarget(saved viewerTargetFrame) viewerModel {
	epoch, ctx := m.find.epoch, m.find.ctx
	m.viewerTargetFrame = saved.clone()
	m.find.epoch, m.find.ctx = epoch, ctx
	m.find.applied = m.find.id()
	rewrapped := m.wrapWidth != m.contentWidth()
	var place *findPlace
	if m.find.view.plain && !rewrapped {
		// Take the saved place before the window is fitted to rows that may
		// be about to be replaced.
		live := m.findPlace()
		live.restored = true
		place = &live
	}
	// A window of another height starts on the frame's jump target if it now
	// can (landOnGoal), as a layout the frame installs does.
	m.vp.resize(m.viewportHeight())
	m = m.landOnGoal().retireShownReveal()
	if !m.find.view.plain {
		m = m.refilter()
	}
	if desired := saved.find.latest; desired != nil && desired.normal {
		m = m.queueFind("", saved.anchor, saved.anchor, true, true)
		m.find.latest.restoreAnchor = true
		return m
	}
	if m.find.view.plain {
		if !rewrapped && m.rowsFollowReader() {
			return m
		}
		m = m.queueFind(m.find.view.query, saved.anchor, saved.anchor, true, false)
		m.find.latest.restoreAnchor = true
		if place != nil {
			m = m.keepFindPlace(*place)
		}
	}
	return m
}

func (r renderedTranscript) rowForAnchor(anchor findPosition) int {
	if i := r.elementFor(anchor); i >= 0 {
		return r.elements[i].row
	}
	if anchor.message >= 0 && anchor.message < len(r.msgRowStart) {
		return r.msgRowStart[anchor.message]
	}
	return 0
}

// sourceGroup is the run of canonical messages recorded on one source line,
// which is all a global result names. chosen stands for the line wherever one
// message must: its SourceAnchor, or else its last message (sourceMessage).
// The zero value is empty.
type sourceGroup struct {
	first, limit int // canonical messages [first, limit)
	chosen       int
}

// sourceGroupAt returns the group recorded on exactly this line. A line whose
// record the viewer does not show has none. It still scrolls to an earlier
// group (rowForLine), which a result on that line neither reveals nor opens.
func sourceGroupAt(messages []vault.TranscriptMessage, line int) (sourceGroup, bool) {
	chosen := sourceMessage(messages, line)
	if chosen < 0 || messages[chosen].SourceLine != line {
		return sourceGroup{}, false
	}
	g := sourceGroup{first: chosen, limit: chosen + 1, chosen: chosen}
	for g.first > 0 && messages[g.first-1].SourceLine == line {
		g.first--
	}
	for g.limit < len(messages) && messages[g.limit].SourceLine == line {
		g.limit++
	}
	return g, true
}

// rowForJump is the row a source line opens on: the row that stands for the
// line (rowForLine), or the first row of the group a result revealed there, so
// that nothing it revealed lies above the window. A launch is displayed where
// its call was, which can be before the message it follows in the group.
func (r renderedTranscript) rowForJump(line int) int {
	shown := r.shown.reveal
	if !shown.active {
		return r.rowForLine(line)
	}
	row := r.msgRowStart[shown.message]
	for i := shown.message + 1; i <= shown.last() && i < len(r.msgRowStart); i++ {
		row = min(row, r.msgRowStart[i])
	}
	return row
}

// jumpTo preserves global FTS's transcript/SourceLine contract. The result's
// own source group is shown even when the preferences hide it, and a collapsed
// message that stands for the line opens as its detail. The root calls it on a
// freshly loaded session, whose first layout it resolves against: no search is
// active and no detail is open.
func (m viewerModel) jumpTo(subagentID string, line int) viewerModel {
	if subagentID != "" && m.subagentBytes(subagentID) == nil {
		return m
	}
	if subagentID != "" {
		m = m.openSidecar(subagentID, line, true)
	} else {
		g, _ := sourceGroupAt(m.active.messages, line)
		m.reveal = m.prefs.jumpReveal(m.active.messages, g)
		m = m.refilter()
		m.vp.SetYOffset(m.active.rowForJump(line))
	}
	return m.openSourceDetail(line)
}

// openSourceDetail opens the detail behind a global result whose line a
// collapsed message of the active frame stands for, as enter on its marker
// would: the marker row shows a summary, not the text the result matched. The
// frame is saved on that marker.
func (m viewerModel) openSourceDetail(line int) viewerModel {
	g, ok := sourceGroupAt(m.active.messages, line)
	if !ok {
		return m
	}
	if msg := m.active.messages[g.chosen]; msg.Role != vault.RoleTool || !msg.Collapsed {
		return m
	}
	m.focusedMarker = m.active.markerOf(g.chosen)
	// The frame is saved where the result landed, which for a revealed group
	// is its first row. Keep the marker the reader returns to in the window.
	if row := m.active.rowForMarker(m.focusedMarker); row >= m.vp.YOffset+m.vp.Height {
		m.vp.SetYOffset(row - m.vp.Height + 1)
	}
	return m.openInlineContent(g.chosen)
}

// openSubagent opens a sidecar as its marker does: at a line, revealing nothing.
func (m viewerModel) openSubagent(id string, line int) viewerModel {
	return m.openSidecar(id, line, false)
}

func (m viewerModel) openSidecar(id string, line int, jump bool) viewerModel {
	raw := m.subagentBytes(id)
	if raw == nil {
		return m
	}
	target := viewerTarget{
		kind: viewerTargetSidecar, scope: m.sess.UUID + "/" + vault.SubagentRelPath(id),
		source: viewerTranscriptSource{session: m.sess.UUID, subagent: id, platform: vault.PlatformClaudeCode},
	}
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil)
	var shown reveal
	if jump {
		g, _ := sourceGroupAt(messages, line)
		shown = m.prefs.jumpReveal(messages, g)
	}
	return m.pushTarget(target, messages, line, shown)
}

// Open by ordinal to keep exact provenance even for duplicate SourceLine/body
// values. The message copy retains the original Body, summary and diff flag.
func (m viewerModel) openInlineContent(message int) viewerModel {
	if message < 0 || message >= len(m.active.messages) {
		return m
	}
	msg := m.active.messages[message]
	target := toolViewerTarget(m.target, msg, findPosition{message: message, field: findBody})
	msg.Collapsed = false
	return m.pushTarget(target, []vault.TranscriptMessage{msg}, 0, reveal{})
}

func toolViewerTarget(owner viewerTarget, msg vault.TranscriptMessage, origin findPosition) viewerTarget {
	label := msg.ToolSummary
	if label == "" {
		label = "tool result"
	}
	return viewerTarget{
		kind: viewerTargetTool, source: owner.source,
		scope: fmt.Sprintf("%s/tool/%d", owner.scope, origin.message), label: label,
		ownerScope: owner.scope, origin: origin,
	}
}

func (m viewerModel) findOwnerTarget() viewerTarget {
	if m.target.searchSelected {
		return m.parents[len(m.parents)-1].target
	}
	return m.target
}

// Keep the live controller while exchanging presentation frames. Search-driven
// navigation saves the owner once; subsequent hidden hits replace that target.
func (m viewerModel) showFindTarget(target viewerTarget) viewerModel {
	switch {
	case target.searchSelected && !m.target.searchSelected:
		m.parents = append(m.parents[:len(m.parents):len(m.parents)], m.targetSnapshot().frame)
		m.focusedMarker = -1
	case !target.searchSelected && m.target.searchSelected:
		n := len(m.parents)
		// The owner's focus is a position in the owner's rows. Take them
		// along, so the rows about to replace them keep it on its marker.
		m.active, m.focusedMarker = m.parents[n-1].active, m.parents[n-1].focusedMarker
		m.parents = append([]viewerTargetFrame(nil), m.parents[:n-1]...)
	}
	m.target = target
	return m
}

// Clear the saved owner as well as the displayed result so back cannot revive
// the query. A pending normal rewrap is retained by the existing frame contract.
func (m viewerModel) clearFindOwner() viewerModel {
	if !m.target.searchSelected {
		return m
	}
	n := len(m.parents)
	owner := m
	owner.viewerTargetFrame = m.parents[n-1].clone()
	// The detail on screen is this message, so the reader saw it.
	owner = owner.clearFindTo(m.target.origin, true)
	saved := owner.targetSnapshot()
	if saved.normalRestore {
		saved.frame.find.latest = &findRequest{normal: true, restoreAnchor: true, anchor: saved.frame.anchor}
	}
	m.parents = append([]viewerTargetFrame(nil), m.parents...)
	m.parents[n-1] = saved.frame
	return m
}
