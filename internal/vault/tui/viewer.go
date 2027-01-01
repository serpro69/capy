package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

// viewerActionKind enumerates what the viewer asks the app to do after an
// Update. The zero value is "nothing", so a viewerAction{} is a no-op.
type viewerActionKind int

const (
	viewerActionNone      viewerActionKind = iota
	viewerActionBack                       // leave the viewer (return to the previous mode)
	viewerActionOpenChild                  // open the child SESSION named by childUUID (root-routed)
)

// viewerAction signals the app what to do after a viewer Update. It is a struct
// rather than a bare enum because opening a child session must carry the uuid:
// the viewer owns no store handle (see viewerModel), so it cannot load the child
// itself and instead hands the root Model (app.go) the identity to resolve
// through dataStore (design § TUI — root-routed child open). viewerNone and
// viewerBack are the two payload-free values; openChildAction builds the third.
type viewerAction struct {
	kind      viewerActionKind
	childUUID string // viewerActionOpenChild only
}

// Logically constants (a struct cannot be a Go const) — never reassign them; the
// app dispatches on action.kind and the tests compare against these values.
var (
	viewerNone = viewerAction{}
	viewerBack = viewerAction{kind: viewerActionBack}
)

// openChildAction is the viewer's request to open the child session uuid.
func openChildAction(uuid string) viewerAction {
	return viewerAction{kind: viewerActionOpenChild, childUUID: uuid}
}

// viewerChromeRows is the number of rows the viewer reserves outside the
// scrolling viewport: one header line + one help line. A differing original
// project path adds one more row (see viewportHeight).
const viewerChromeRows = 2

// readerViewport is copied with the frame. Only the prepared layout owns text.
type readerViewport struct {
	Height, YOffset int
	total           int
}

func (v readerViewport) TotalLineCount() int { return v.total }

func (v readerViewport) maxOffset() int { return max(0, v.total-v.Height) }

func (v *readerViewport) SetYOffset(row int) {
	v.YOffset = min(max(0, row), v.maxOffset())
}

func (v *readerViewport) resize(height int) {
	v.Height = height
	v.SetYOffset(v.YOffset)
}

// ScrollPercent is how far the window is through its rows, in whole percent
// rounded down. It is 100 only on the last page, which is every page of rows
// the window holds.
func (v readerViewport) ScrollPercent() int {
	if bottom := v.maxOffset(); bottom > 0 {
		return v.YOffset * 100 / bottom
	}
	return 100
}

// viewerModel renders a session transcript and nested local detail frames. It owns no store handle: the app fetches the session +
// sidecars and hands them in via loadSession, and the viewer keeps the sidecar
// File set so it can open a subagent's transcript (search-jump or marker) without
// another DB round-trip.
//
// Subagents are markers-only (the chosen v1 fallback, design.md §Viewer Model):
// launch points render as visible markers; a subagent transcript is viewed
// standalone — opened by a search hit (exact, via subagent_id) or by selecting an
// openable marker — with esc/q returning to its immediate parent. No inline interleave.
type viewerModel struct {
	styles        Styles
	width, height int

	sess   vault.Session
	files  []vault.File
	subIDs []string // sorted subagent ids, for ParseTranscript's launch mapping
	// prefs is the root model's copy for this viewer (setPrefs). Each frame's
	// layout records the visibility it was built with.
	prefs readerPrefs

	// The embedded active frame and local return stack are the sole owners of
	// target, reading and search state. Root session frames remain in app.go.
	viewerTargetFrame
	parents   []viewerTargetFrame
	findEpoch uint64 // high-water mark across local frame switches
	ready     bool

	// overlay stands over the frame and takes every key (overlay.go). outline
	// and helpTop are its state while it is open.
	overlay overlayKind
	outline promptOutline
	helpTop int // first row of the help on screen
}

func newViewerModel(styles Styles, width, height int) viewerModel {
	return viewerModel{
		styles: styles,
		width:  width,
		height: height,
		viewerTargetFrame: viewerTargetFrame{
			focusedMarker: -1,
			vp:            readerViewport{Height: max(1, height-viewerChromeRows)},
			find:          findController{ctx: context.Background()},
		},
	}
}

// loadSession resets the viewer to a new session's main transcript. files are the
// session's sidecars (subagent transcripts among them). Call jumpTo afterwards to
// land on a specific line / subagent.
func (m viewerModel) loadSession(sess vault.Session, files []vault.File) viewerModel {
	m = m.resetFind()
	m.sess = sess
	m.files = files
	m.subIDs = sortedSubagentIDs(files)
	m.parents = nil
	m.target = viewerTarget{kind: viewerTargetMain, scope: sess.UUID,
		source: viewerTranscriptSource{session: sess.UUID, platform: m.platform()}}
	// The stored platform (migration 0006) selects the decoder for the main
	// transcript; sidecars stay Claude (openSubagent). OrClaude: a Session built
	// in memory without the field (tests) is a Claude session.
	//
	// The first frame is a draft, laid out under the reader's preferences.
	// The scheduler replaces its plain stand-ins with rendered Markdown once
	// the width is measured (ensureLayout).
	p := m.platform()
	rt := draftTranscript(p, vault.ParseTranscript(p, sess.RawJSONL, m.subIDs), m.styles, m.contentWidth(), visibility{prefs: m.prefs})
	m.ready = true
	return m.setActive(rt, 0)
}

// platform is the loaded session's platform with the in-memory zero value
// resolved to Claude (Platform.OrClaude) — the value every decode and render of
// the MAIN transcript dispatches on. Sidecar detail views use PlatformClaudeCode
// directly (see activePlatform).
func (m viewerModel) platform() vault.Platform { return m.sess.Platform.OrClaude() }

// setActive swaps the active transcript into the viewport at the given offset
// and clears any marker focus, reveal, opened group and jump target. Value receiver
// returning the model (the bubbletea value-model convention) — every
// viewerModel method passes/returns by value.
func (m viewerModel) setActive(rt renderedTranscript, yOffset int) viewerModel {
	m = m.resetFind()
	m.focusedMarker = -1
	m.reveal, m.opened = rt.shown.reveal, rt.shown.opened
	// The scope's jump targets are derived here, once, and no jump has been
	// made in it.
	m.targets, m.goal = indexTargets(rt.messages), jumpTarget{}
	return m.withLayout(rt, m.contentWidth(), yOffset)
}

// Install rows and bounds together. Plain find supplies its own transcript,
// whose structural and wrapped rows can differ from the normal presentation.
// The focus stays on its marker, wherever the new rows put it. When they hide
// it inside a closed group, the focus moves to that group's header, and it is
// dropped when they show neither. Markers are matched by canonical message or
// by group, so rt must lay out the scope of the rows it replaces: a caller
// that changes the scope resets the focus first (setActive) or brings the
// owner's rows along (showFindTarget). Wide regions start at their first cell
// again: an offset belongs to the rows it was chosen on. Normal rows land on
// the target of the reader's last jump while it stands (landOnGoal), whatever
// offset the caller worked out from the window they replace.
func (m viewerModel) withLayout(rt renderedTranscript, width, yOffset int) viewerModel {
	m.focusedMarker = rt.markerLike(m.active, m.focusedMarker)
	m.active, m.wrapWidth, m.pan = rt, width, nil
	m.vp = readerViewport{Height: m.viewportHeight(), total: len(rt.rows)}
	m.vp.SetYOffset(yOffset)
	return m.landOnGoal()
}

// normalViewport paints the current window without modifying the prepared
// rows shared with suspended frames. The focused marker is painted in its
// focused form, and every other row with what stands beside it (paintRow).
func (m viewerModel) normalViewport() string {
	focus := m.active.rowForMarker(m.focusedMarker)
	rows := make([]string, m.vp.Height)
	if len(m.active.rows) == 0 && len(m.active.messages) > 0 {
		rows[0] = m.emptyState()
	}
	for i, row := range m.windowRows() {
		if row == focus {
			rows[i] = fitRow(m.active.focusedRows[m.focusedMarker], m.width)
			continue
		}
		rows[i] = m.paintRow(row)
	}
	return strings.Join(rows, "\n")
}

func (m viewerModel) setSize(width, height int) viewerModel {
	widthChanged := width != m.width
	measured := m.width <= 0 && width > 0
	m.width = width
	m.height = height
	m = m.sizeOutline()
	if m.searching() {
		m = m.sizeFindInput()
		if widthChanged {
			m = m.reissueFind(false)
		}
	} else if m.ready && measured {
		return m.redraft()
	}
	// The normal view keeps its rows through a width change, clipped to the
	// window, until the reflow the scheduler queues applies (ensureLayout).
	// Keep the exact reading offset on height changes. A pending find resize
	// has already captured its anchor from the previous window. A jump target
	// the last page clamped is reached as soon as the window can start on it.
	m.vp.resize(m.viewportHeight())
	return m.landOnGoal()
}

func (m viewerModel) Update(msg tea.Msg) (viewerModel, tea.Cmd, viewerAction) {
	m, cmd, action := m.update(msg)
	m, findCmd := m.nextFindCommand()
	return m, tea.Batch(cmd, findCmd), action
}

func (m viewerModel) update(msg tea.Msg) (viewerModel, tea.Cmd, viewerAction) {
	if result, ok := msg.(findResultMsg); ok {
		return m.applyFindResult(result, true), nil, viewerNone
	}
	if m.overlay != overlayNone {
		m, cmd := m.updateOverlay(msg)
		return m, cmd, viewerNone
	}
	if m.find.editing {
		var cmd tea.Cmd
		m, cmd = m.updateFindInput(msg)
		return m, cmd, viewerNone
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		// Preserve the former viewport's vertical wheel step if an event
		// arrives. This does not enable terminal mouse reporting.
		if mouse, ok := msg.(tea.MouseMsg); ok && mouse.Action == tea.MouseActionPress && !mouse.Shift {
			offset := m.vp.YOffset
			switch mouse.Button {
			case tea.MouseButtonWheelUp:
				m.vp.SetYOffset(offset - 3)
			case tea.MouseButtonWheelDown:
				m.vp.SetYOffset(offset + 3)
			}
			if m.vp.YOffset != offset {
				m = m.scrolled(offset)
			}
		}
		return m, nil, viewerNone
	}

	offset := m.vp.YOffset
	switch key.String() {
	case "/":
		return m.startFind(), nil, viewerNone
	case "ctrl+f":
		return m.startFindPicker(), nil, viewerNone
	case "esc":
		if m.find.view.plain || m.pendingFuzzySelection() {
			return m.clearFind(), nil, viewerNone
		}
		if m.inDetail() {
			return m.returnToParent(), nil, viewerNone
		}
		return m, nil, viewerBack
	case "q":
		m = m.invalidateFind()
		m = m.clearFindOwner()
		if m.inDetail() {
			return m.returnToParent(), nil, viewerNone
		}
		return m, nil, viewerBack
	case "j", "down":
		m.vp.SetYOffset(m.vp.YOffset + 1)
	case "k", "up":
		m.vp.SetYOffset(m.vp.YOffset - 1)
	case "g", "home":
		// The reader names an end of the transcript as their place, also
		// where the window is already there: the target of an earlier jump
		// is given up, so rows that arrive later land on that end.
		m.goal = jumpTarget{}
		m.vp.SetYOffset(0)
	case "G", "end":
		m.goal = jumpTarget{}
		m.vp.SetYOffset(m.vp.maxOffset())
	case "ctrl+d", "pgdown", " ":
		m.vp.SetYOffset(m.vp.YOffset + m.vp.Height/2)
	case "ctrl+u", "pgup", "b":
		m.vp.SetYOffset(m.vp.YOffset - m.vp.Height/2)
	case "h":
		m = m.panned(func(offset int) int { return offset - 1 })
	case "l":
		m = m.panned(func(offset int) int { return offset + 1 })
	case "0":
		m = m.panned(func(int) int { return 0 })
	case "n":
		if m.exactFindActive() {
			m = m.stepFind(1)
		} else {
			m = m.focusMarker(1)
		}
	case "N":
		if m.exactFindActive() {
			m = m.stepFind(-1)
		} else {
			m = m.focusMarker(-1)
		}
	case "]", "tab":
		m = m.focusMarker(1)
	case "[", "shift+tab":
		m = m.focusMarker(-1)
	case "{":
		return m.jump(jumpPrompt, -1), nil, viewerNone
	case "}":
		return m.jump(jumpPrompt, 1), nil, viewerNone
	case "(":
		return m.jump(jumpEdit, -1), nil, viewerNone
	case ")":
		return m.jump(jumpEdit, 1), nil, viewerNone
	case "o":
		return m.openOutline(), nil, viewerNone
	case "?":
		return m.openHelp(), nil, viewerNone
	case "enter":
		var action viewerAction
		m, action = m.openFocusedMarker()
		return m, nil, action
	}
	// Every case that reaches here scrolled this frame, moved its focus or
	// left it in place.
	if m.vp.YOffset != offset {
		m = m.scrolled(offset)
	}
	return m, nil, viewerNone
}

// scrolled follows the reader's own scroll or marker jump from a row: it
// steps over rows that are painted no longer (pastConcealed), rows still
// being prepared will land where the reader now is, and a reveal they left is
// retired. The target of an earlier prompt or edit jump is given up: the
// reader's place is the top row again.
func (m viewerModel) scrolled(from int) viewerModel {
	m.goal = jumpTarget{}
	m = m.pastConcealed(from)
	if m.find.place != nil {
		live := m.findPlace()
		m.find.place = &live
	}
	return m.retireLeftReveal()
}

// focusMarker moves the focused openable marker by delta (±1), scrolling to it
// only when it isn't already on screen. No-op when the active transcript has no
// openable markers.
//
// The reference point depends on whether the focused marker is still on screen
// (A4). If it is visible, ]/[ step sequentially from it (the classic cycle, with
// wraparound) — so repeatedly tapping ] walks marker-by-marker. If it has been
// scrolled out of view (or nothing is focused yet), the next/prev marker is
// resolved from the current viewport top instead, so navigation tracks where the
// user scrolled rather than replaying from a stale focusedMarker±1. The visible
// branch also sidesteps a clamped-offset trap: a marker in the last viewport
// height of the transcript can't sit at the top (the viewport clamps YOffset), so
// a YOffset-only "next" would re-select it forever — stepping from the marker
// index escapes that.
//
// Scrolling is conditional: when the newly-focused marker is already visible we
// leave the viewport where it is and only repaint the highlight, so walking ]/[
// through a screenful of markers doesn't jump the reading position. Only an
// off-screen target scrolls (to the top, via SetYOffset).
func (m viewerModel) focusMarker(delta int) viewerModel {
	n := len(m.active.markers)
	if n == 0 {
		return m
	}
	var next int
	if m.focusedMarkerVisible() {
		next = (m.focusedMarker + delta + n) % n
	} else {
		next = m.active.markerFromViewport(m.vp.YOffset, delta)
	}
	// Rows that await the reader are painted without what they have just
	// hidden (concealed): a marker among it takes no focus.
	hide := m.concealed()
	shown := func(pos int) bool { return !m.active.rowConcealed(hide, m.active.rowForMarker(pos)) }
	for range n {
		if shown(next) {
			break
		}
		next = (next + delta + n) % n
	}
	if !shown(next) {
		return m
	}
	// The reader chose another landmark than the target of their last prompt
	// or edit jump, whether or not the window moves for it.
	m.focusedMarker, m.goal = next, jumpTarget{}
	if !m.focusedMarkerVisible() {
		if row := m.active.rowForMarker(next); row >= 0 {
			m.vp.SetYOffset(row)
		}
	}
	return m
}

// focusedMarkerVisible reports whether the focused marker's start row currently
// falls within the viewport's visible rows. It decides which reference focusMarker
// uses (see there): visible → sequential step from the marker index; not visible
// (scrolled away, or nothing focused) → resolve from the viewport top.
func (m viewerModel) focusedMarkerVisible() bool {
	row := m.active.rowForMarker(m.focusedMarker)
	if row < 0 {
		return false
	}
	// Visible rows are the half-open interval [YOffset, YOffset+Height): a row equal
	// to YOffset+Height is the first row scrolled off the bottom.
	return row >= m.vp.YOffset && row < m.vp.YOffset+m.vp.Height
}

// openFocusedMarker opens the focused marker. Two targets are viewer-local and
// open standalone, scrolled to their top: a Claude subagent sidecar (AgentID —
// its bytes are already in m.files) and a collapsed tool_result's inline body
// (A1). The third — a marker carrying a ChildUUID, i.e. a Codex sub-agent that
// is its own archived SESSION — needs a store read the viewer cannot perform,
// so it returns an openChildAction for the root Model to resolve (design § TUI)
// and leaves the viewer untouched. A group header opens or closes its group in
// place and keeps the focus. No-op (viewerNone) when no marker is focused.
func (m viewerModel) openFocusedMarker() (viewerModel, viewerAction) {
	if m.focusedMarker < 0 || m.focusedMarker >= len(m.active.markers) || m.rowsAwaitReader() {
		return m, viewerNone
	}
	mi := m.active.markers[m.focusedMarker]
	if g, ok := markerGroup(mi); ok {
		// A group opens and closes in place, under its header. The target of
		// an earlier jump is given up, or the rows the toggle lays out would
		// land on it and could take the header out of the window.
		m.goal = jumpTarget{}
		return m.toggleGroup(m.active.groups[g].key), viewerNone
	}
	msg := m.active.messages[mi]
	switch {
	case msg.Role == vault.RoleSubagent:
		if !msg.Openable {
			return m, viewerNone
		}
		if msg.ChildUUID != "" {
			return m, openChildAction(msg.ChildUUID)
		}
		if msg.AgentID == "" {
			return m, viewerNone
		}
		return m.openSubagent(msg.AgentID, 0), viewerNone
	case msg.Role == vault.RoleTool && msg.Collapsed:
		return m.openInlineContent(mi), viewerNone
	}
	return m, viewerNone
}

func (m viewerModel) View() string {
	if !m.ready {
		return "no session loaded"
	}
	switch m.overlay {
	case overlayOutline:
		return m.outlineView()
	case overlayHelp:
		return m.helpView()
	}
	if m.findShown() {
		return m.findView()
	}
	rows := []string{m.header()}
	if m.hasOriginalPath() {
		rows = append(rows, fitRow(m.styles.StatusBar.Render("Original path: "+displayPath(m.sess.ProjectPath)), m.width))
	}
	return strings.Join(append(rows, m.normalViewport(), m.helpLine()), "\n")
}

func (m viewerModel) hasOriginalPath() bool {
	return m.sess.EffectiveProject() != m.sess.ProjectPath
}

func (m viewerModel) viewportHeight() int {
	rows := viewerChromeRows
	if m.hasOriginalPath() {
		rows++
	}
	return max(1, m.height-rows)
}

// currentMessage resolves the canonical source of the top display element. A
// group header is synthetic and has none.
func (m viewerModel) currentMessage() (vault.TranscriptMessage, bool) {
	e, ok := m.active.elementAt(m.vp.YOffset)
	if !m.ready || !ok || e.header {
		return vault.TranscriptMessage{}, false
	}
	return m.active.messages[e.message], true
}

// groupOnTop reports whether the top row belongs to the header of a tool
// group, which has no text of its own to copy, and whether that group is open.
func (m viewerModel) groupOnTop() (open, ok bool) {
	e, ok := m.active.elementAt(m.vp.YOffset)
	if !m.ready || !ok || !e.header {
		return false, false
	}
	return m.active.groups[e.group-1].open, true
}

func (m viewerModel) copyText() (string, bool) {
	msg, ok := m.currentMessage()
	if !ok || len(msg.Parts) == 0 {
		return msg.Body, ok
	}
	e, _ := m.active.elementAt(m.vp.YOffset)
	part := msg.Parts[e.first]
	if part.Call {
		if part.Detail != 0 {
			return m.active.messages[e.message+part.Detail].Body, true
		}
		return part.CallText(msg.Body), true
	}
	// Prose the reader hid is not copied with the run a search revealed.
	if shown := m.active.shown; !shown.prefs.showsProse(msg) && !shown.reveal.covers(e.message) {
		return assistantProse(msg.Body, msg.Parts[e.first:e.limit]), true
	}
	return assistantProse(msg.Body, msg.Parts), true
}

// setSessionMeta refreshes the loaded session's metadata (title/project state)
// after an edit without touching the parsed transcript or sidecars: sess comes
// from a metadata-only store read, so the archived raw bytes already held by
// the viewer are retained. No-op when the viewer is empty or shows a different
// session.
func (m viewerModel) setSessionMeta(sess vault.Session) viewerModel {
	if !m.ready || m.sess.UUID != sess.UUID {
		return m
	}
	sess.RawJSONL = m.sess.RawJSONL
	m.sess = sess
	// handleRenameResult lays out the status and header together. Clamping
	// here would lose a row when the status replaces the original path.
	return m
}

// title names the transcript or the detail on screen.
func (m viewerModel) title() string {
	title := oneLine(m.sess.EffectiveTitle())
	if title == "" {
		title = "(untitled)"
	}
	if id := m.target.source.subagent; id != "" {
		title = fmt.Sprintf("%s › subagent %s", title, shortID(id))
	}
	if m.target.kind == viewerTargetTool {
		title = fmt.Sprintf("%s › %s", title, oneLine(m.target.label))
	}
	return title
}

// How many cells of the title the header keeps: headerTitleRoom before it
// gives up optional metadata, and headerTitleFloor before it gives up the
// platform and the reader's place.
const (
	headerTitleRoom  = 24
	headerTitleFloor = 8
)

// header is the row above the transcript: the title, where the viewer is and,
// at the right edge of the content width, the reader's place (position). A
// row that cannot hold all of it shortens the title and drops optional
// metadata first: the session ID, then the parent of a child session, then
// the project, each while the title would have less than its room. The title
// then shrinks to its floor before the platform goes, which no row of the
// conversation names, and last the reader's place. A note on rows that are
// being laid out again stays throughout (layoutNote).
func (m viewerModel) header() string {
	title := m.title()
	// The location segment names the platform, and for a child session (a Codex
	// sub-agent rollout with parent_uuid set) its parent — "Codex · child of
	// 019dc606f552" (design § TUI) — so the user always knows which level of a
	// parent → child chain the viewer is showing. Each item is dropped at the
	// level of narrowness its number says.
	const (
		dropID = iota + 1
		dropParent
		dropProject
		dropPlatform
		dropPosition
	)
	note := m.layoutNote()
	location := func(level int) string {
		var items []string
		if note != "" {
			items = append(items, note)
		}
		if level < dropID {
			items = append(items, shortID(m.sess.UUID))
		}
		if level < dropPlatform {
			items = append(items, m.platform().DisplayName())
		}
		if level < dropParent && m.sess.ParentUUID != "" {
			items = append(items, "child of "+shortID(m.sess.ParentUUID))
		}
		if level < dropProject {
			items = append(items, displaySessionProject(m.sess))
		}
		return strings.Join(items, " · ")
	}
	// Widths are display cells (lipgloss.Width), not bytes: the separators and
	// a title can be multibyte or wide.
	width := m.contentWidth()
	position := m.position()
	room := func(level int) int {
		left := width
		if loc := location(level); loc != "" {
			left -= lipgloss.Width(loc) + 2
		}
		if level < dropPosition {
			left -= lipgloss.Width(position) + 2
		}
		return left
	}
	// needs is how many cells the title must keep for a level to serve.
	needs := func(level int) int {
		if level < dropProject {
			return min(lipgloss.Width(title), headerTitleRoom)
		}
		return min(lipgloss.Width(title), headerTitleFloor)
	}
	level := 0
	for level < dropPosition && room(level) < needs(level) {
		level++
	}
	row := m.styles.Title.Render(ansi.Truncate(title, max(1, room(level)), "…"))
	if loc := location(level); loc != "" {
		row += "  " + m.styles.StatusBar.Render(loc)
	}
	if level < dropPosition {
		row += strings.Repeat(" ", max(2, width-lipgloss.Width(row)-lipgloss.Width(position))) + m.styles.StatusBar.Render(position)
	}
	return fitRow(row, m.width)
}

// footerHint is one hint of the footer. The hint with the highest rank is the
// first to go where the row cannot hold them all.
type footerHint struct {
	text string
	rank int
}

// helpLine is the footer of the normal view: the state of each toggle that
// changes the rows on screen, a few actions and the key that lists the rest
// (helpSections). A narrow row gives up the actions first, then the toggles
// from the last to the first, and keeps the help key.
func (m viewerModel) helpLine() string {
	const (
		rankHelp = iota
		rankReturn
		rankPan
		rankToggle
		rankAction = rankToggle + 10
	)
	var hints []footerHint
	add := func(rank int, text string) { hints = append(hints, footerHint{text: text, rank: rank}) }
	// The toggles come first, so each ranks by how many stand before it.
	toggle := func(shown bool, text string) {
		if shown {
			add(rankToggle+len(hints), text)
		}
	}
	// An opened tool detail shows its message under every preference and holds
	// no prose, so no toggle but the one of the times changes it.
	tool := m.target.kind == viewerTargetTool
	toggle(m.active.hasTools && !tool, "t tools "+m.prefs.tools.label())
	toggle(m.active.hasEdits && !tool, "d edits "+onOff(!m.prefs.hideEdits))
	toggle(m.active.hasProgress, "p progress "+onOff(!m.prefs.hideProgress))
	toggle(m.active.hasSystem, "s system "+onOff(m.prefs.system))
	// The mode the reader asked for, also while its rows are being laid out.
	toggle(canRenderMarkdown && !tool, "m "+m.prefs.modeLabel())
	// Only where the window shows a region it cannot hold.
	if m.overflows() {
		add(rankPan, "h/l pan · 0 reset")
	}
	if m.inDetail() {
		add(rankReturn, "esc/q return to "+m.parentLabel())
	}
	add(rankAction, "/ find")
	if !tool && len(m.targets.of(jumpPrompt)) > 0 {
		add(rankAction+1, "o prompts")
	}
	if len(m.active.markers) > 0 {
		add(rankAction+2, "]/[ marker · enter open")
	}
	if !m.inDetail() {
		add(rankAction+3, "q back")
	}
	add(rankHelp, "? help")

	join := func() string {
		texts := make([]string, len(hints))
		for i, h := range hints {
			texts[i] = h.text
		}
		return strings.Join(texts, "   ")
	}
	for m.width > 0 && len(hints) > 1 && ansi.StringWidth(join()) > m.width {
		last := 0
		for i, h := range hints {
			if h.rank > hints[last].rank {
				last = i
			}
		}
		hints = append(hints[:last], hints[last+1:]...)
	}
	return fitRow(m.styles.Help.Render(join()), m.width)
}

// parentLabel names what a detail returns to.
func (m viewerModel) parentLabel() string {
	if n := len(m.parents); n > 0 && m.parents[n-1].target.kind == viewerTargetSidecar {
		return "subagent"
	}
	return "session"
}

// onOff names the state of a toggle.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// contentWidth is the wrap width for body text (a small right margin avoids the
// terminal's last column). It falls back to a sane default before the first
// WindowSizeMsg arrives: launching straight into view mode (`vault show <id>
// --tui`) renders the transcript in newModel while m.width is still 0, and
// wrapping a whole transcript to 1 column would allocate enormously; the real
// width re-wraps it on the first resize.
func (m viewerModel) contentWidth() int {
	if m.width <= 0 {
		return 80
	}
	return max(1, m.width-1)
}

// subagentBytes returns the raw content of the session's subagent transcript with
// the given id, or nil when it is not among the archived sidecars.
func (m viewerModel) subagentBytes(id string) []byte {
	want := vault.SubagentRelPath(id)
	for _, f := range m.files {
		if f.RelativePath == want {
			return f.RawContent
		}
	}
	return nil
}

// sortedSubagentIDs returns the session's subagent ids in sorted order, the order
// ParseTranscript maps to launch points (see its doc for the mapping caveat).
// Sorting here is explicit rather than relying on GetFiles' ORDER BY, so the
// marker mapping stays deterministic even if that query's ordering changes.
func sortedSubagentIDs(files []vault.File) []string {
	var ids []string
	for _, f := range files {
		if id, ok := vault.SubagentIDFromPath(f.RelativePath); ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
