package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

// Only Update mutates a controller. Workers receive value requests referring to
// immutable corpus/projection data; snapshots share those caches, never input or
// mutable selection. Each local frame owns its controller and committed view.
type findViewState struct {
	query      string
	corpus     *findCorpus
	projection *findProjection
	// The owner projection survives temporary tool targets; only the currently
	// displayed detail is cached, bounding memory across repeated n/N cycles.
	ownerProjection *findProjection
	hits            []findHit
	selected        int
	plain           bool
	fuzzy           bool // accepted line: hits are its individual rune spans

	normal      renderedTranscript
	normalWidth int
}

type findSnapshot struct {
	frame         viewerTargetFrame
	parents       []viewerTargetFrame // immutable stack snapshot; edits detach it
	normalRestore bool
}

type findWorkID struct{ epoch, revision, layout uint64 }

type findRequest struct {
	id            findWorkID
	view          findViewState
	query         string
	scope         string
	platform      vault.Platform
	styles        Styles
	width         int
	prefs         readerPrefs
	reveal        reveal      // the frame's current one, replaced by any selected occurrence
	opened        *openGroups // the owner's opened groups
	anchor        findPosition
	fallback      findPosition
	keepSelection bool
	normal        bool
	restoreAnchor bool
	// follow marks a reflow: a normal request for the rows on screen, whose
	// result lands where the reader is when it applies (ensureLayout).
	follow bool
	// keepPlace re-prepares the plain view the reader is looking at. Its
	// result lands on the controller's place, which follows the reader until
	// then, and not on a position fixed when the request was queued.
	keepPlace     bool
	toolDetail    bool
	target        viewerTarget // fallback/restore presentation
	owner         viewerTarget // query/corpus scope
	wrapped       bool
	navigation    bool // selection is pending, not part of the applied frame yet
	picker        bool
	pickerResults *findPickerResults
}

// wants is the filter the request's rows are laid out under, before any
// selected occurrence replaces its reveal.
func (r findRequest) wants() visibility {
	return frameFilter(r.prefs, r.reveal, r.opened, r.toolDetail)
}

type findResultMsg struct {
	id        findWorkID
	view      findViewState
	offset    int
	keepPlace bool
	follow    bool
	err       error
	target    viewerTarget
	wrapped   bool
	picker    *findPickerResults
}

type findController struct {
	// Like Model.ctx, this is the program lifetime context: Bubble Tea's fixed
	// Update signature cannot thread it as a parameter into asynchronous commands.
	ctx      context.Context
	epoch    uint64
	revision uint64
	layout   uint64
	running  findWorkID
	cancel   context.CancelFunc
	pending  *findRequest // replaceable latest request, at most one
	latest   *findRequest // immutable desired presentation until application
	applied  findWorkID
	submit   uint64

	view     findViewState
	input    textinput.Model
	editing  bool
	picking  bool
	picker   findPicker
	snapshot *findSnapshot
	anchor   findPosition // fixed for an entire editing transaction
	// place is where a pending keepPlace request will land. It is taken when
	// the request is queued, replaced by the reader's own scrolling, and
	// untouched by a resize, whose clamping is no decision of the reader's.
	place *findPlace
	err   string
	// reflowFailed marks a reflow that returned an error. The rows on screen
	// stay, and it is not repeated until the width or the filter changes.
	reflowFailed bool
	wrapped      bool
}

func (f findController) id() findWorkID { return findWorkID{f.epoch, f.revision, f.layout} }

func (m viewerModel) resetFind() viewerModel {
	if m.find.cancel != nil {
		m.find.cancel()
	}
	m.findEpoch = max(m.findEpoch, m.find.epoch) + 1
	m.find = findController{ctx: m.find.ctx, epoch: m.findEpoch}
	return m
}

// suspendFind cancels the live worker and detaches its controller. Keep the
// last stable selection/target together; an unapplied navigation is cancelled.
// A clear already accepted by the user must still finish on resume.
func (m viewerModel) suspendFind() viewerModel {
	if m.find.editing {
		m = m.cancelFind()
	}
	saved := m.targetSnapshot()
	if m.find.cancel != nil {
		m.find.cancel()
	}
	m.viewerTargetFrame = saved.frame
	if saved.normalRestore {
		m.find.latest = &findRequest{normal: true, restoreAnchor: true, anchor: saved.frame.anchor}
	}
	return m
}

func (m viewerModel) findReadingAnchor() findPosition {
	if f := m.find.view; f.plain && f.projection != nil {
		return f.projection.positionForRow(f.corpus, m.vp.YOffset)
	}
	return m.active.anchorAt(m.vp.YOffset)
}

func (m viewerModel) startFind() viewerModel {
	if !m.ready {
		return m
	}
	snapshot := m.targetSnapshot()
	if !m.find.view.plain {
		m.find.view.normal = m.active
		m.find.view.normalWidth = snapshot.frame.wrapWidth
		// First entry needs a normal-render restoration source too.
		snapshot.frame.find.view = m.find.view
	}
	anchor := m.findReadingAnchor()
	m.find.snapshot = &snapshot
	m.find.anchor = anchor
	m.find.editing = true
	m.find.picking, m.find.picker = false, findPicker{}
	m.find.input = newQueryInput("/ ", m.find.view.query)
	m = m.sizeFindInput()
	return m.queueFind(m.find.input.Value(), anchor, anchor, false, false)
}

// newQueryInput is the focused one-line editor of a query.
func newQueryInput(prompt, value string) textinput.Model {
	in := textinput.New()
	// The widget's Ctrl+V uses external clipboard utilities. Local search must
	// stay in-process; terminal-delivered (bracketed) paste is still ordinary input.
	in.KeyMap.Paste.SetEnabled(false)
	in.Prompt = prompt
	in.CharLimit = 256
	in.SetValue(value)
	in.CursorEnd()
	in.Focus()
	return in
}

func (m viewerModel) sizeFindInput() viewerModel {
	boundInputWidth(&m.find.input, m.width, ansi.StringWidth(m.findCounter()))
	return m
}

func (m viewerModel) queueFind(query string, anchor, fallback findPosition, keepSelection, normal bool) viewerModel {
	m.find.revision++
	m.find.submit = 0
	m.find.err, m.find.reflowFailed = "", false
	m.find.place = nil
	if m.find.cancel != nil {
		m.find.cancel()
	}
	owner := m.findOwnerTarget()
	target := m.target
	if query == "" && !normal && m.find.snapshot != nil {
		target = m.find.snapshot.frame.target
	}
	r := findRequest{
		id: m.find.id(), view: m.find.view, query: query, scope: owner.scope,
		platform: m.activePlatform(), styles: m.styles, width: m.contentWidth(),
		prefs: m.prefs, reveal: m.reveal, opened: m.opened,
		anchor: anchor, fallback: fallback, keepSelection: keepSelection, normal: normal,
		toolDetail: owner.kind == viewerTargetTool,
		target:     target, owner: owner,
		picker: m.find.picking, pickerResults: m.find.picker.results,
	}
	m.find.pending = &r
	m.find.latest = &r
	return m
}

// The scheduler does not clear running on cancellation. Its typed completion
// retires the slot before starting the latest pending request, even when stale.
// It first queues the reflow that stale normal rows need (ensureLayout).
func (m viewerModel) nextFindCommand() (viewerModel, tea.Cmd) {
	m = m.ensureLayout()
	if m.find.running != (findWorkID{}) || m.find.pending == nil {
		return m, nil
	}
	r := *m.find.pending
	m.find.pending = nil
	ctx, cancel := context.WithCancel(m.find.ctx)
	m.find.cancel = cancel
	m.find.running = r.id
	return m, func() tea.Msg {
		defer cancel()
		return runFindRequest(ctx, r)
	}
}

// A manually opened tool is its own scope, with separate summary and Body
// fields. Ordinary transcripts keep the usual no-duplication policy. Parsed
// messages and the published corpus remain immutable.
func buildFindScopeCorpus(ctx context.Context, scope string, messages []vault.TranscriptMessage, toolDetail bool) (*findCorpus, error) {
	if !toolDetail || len(messages) == 0 {
		return buildFindCorpus(ctx, scope, messages)
	}
	msg := messages[0]
	msg.Collapsed = true
	corpus, err := buildFindCorpus(ctx, scope, []vault.TranscriptMessage{msg})
	if err != nil {
		return nil, err
	}
	for i := range corpus.lines {
		corpus.lines[i].hidden = false
	}
	return corpus, nil
}

func runFindRequest(ctx context.Context, r findRequest) findResultMsg {
	result := findResultMsg{id: r.id, view: r.view, target: r.target, wrapped: r.wrapped, keepPlace: r.keepPlace, follow: r.follow}
	f := &result.view
	if err := ctx.Err(); err != nil {
		result.err = err
		return result
	}
	want := r.wants()
	if r.normal {
		// Normal rows are final here: Markdown is rendered where the reader
		// wants it, and a cancelled request stops between two elements. Rows of
		// another width serve none of the new ones. Rows of another filter or
		// rendering mode serve the elements they still suit.
		switch {
		case f.normalWidth != r.width:
			f.normal, result.err = layoutTranscript(ctx, nil, r.platform, f.normal.messages, r.styles, r.width, want, false)
			f.normalWidth = r.width
			// The plain rows a search left behind are of the earlier width
			// too. The next search lays its own out: only the corpus, which
			// has no width, is worth keeping.
			f.projection, f.ownerProjection = nil, nil
		case f.normal.shown != want || f.normal.drafts > 0:
			f.normal, result.err = layoutTranscript(ctx, &f.normal, f.normal.platform, f.normal.messages, r.styles, f.normal.width, want, false)
		}
		if result.err != nil {
			return result
		}
		f.query, f.hits, f.selected, f.plain = "", nil, -1, false
		f.fuzzy = false
		result.offset = f.normal.rowForAnchor(r.anchor)
		result.err = ctx.Err()
		return result
	}
	// A plain view shows the same rows in both rendering modes, so its
	// projections record none and outlive a change of it.
	want.prefs = want.prefs.filter()
	if r.picker && r.pickerResults != nil && r.pickerResults.corpus.scope == r.scope {
		// Picker caches belong to the picker until acceptance. The applied frame
		// may still present a previous scope while a normal clear is pending.
		f.corpus = r.pickerResults.corpus
	}
	if f.corpus == nil || f.corpus.scope != r.scope {
		f.corpus, result.err = buildFindScopeCorpus(ctx, r.scope, f.normal.messages, r.toolDetail)
		if result.err != nil {
			return result
		}
		f.projection, f.ownerProjection = nil, nil
	}
	if r.picker {
		result.picker, result.err = prepareFindPicker(ctx, f.corpus, f.normal.messages, r.query, r.width, r.styles, r.pickerResults)
		return result
	}
	if !(r.keepSelection && f.fuzzy) && (!f.plain || f.query != r.query || f.fuzzy) {
		f.fuzzy = false
		f.hits, result.err = findExact(ctx, f.corpus, r.query)
		if result.err != nil {
			return result
		}
	}
	f.query, f.plain = r.query, true
	if !r.keepSelection || f.selected >= len(f.hits) {
		f.selected = -1
		if len(f.hits) > 0 {
			f.selected = sort.Search(len(f.hits), func(i int) bool { return !f.corpus.position(f.hits[i]).before(r.anchor) })
			if f.selected == len(f.hits) {
				f.selected = 0
			}
		}
	}
	// The occurrence is selected before any row is looked up: it decides both
	// the target and what the rows must include. A collapsed message opens as
	// a detail. Any other hidden owner is revealed in place: a hidden call of
	// a mixed message alone, or a whole message. A selection on visible text
	// leaves nothing revealed, and a tool detail hides nothing.
	if f.selected >= 0 && f.selected < len(f.hits) {
		position := f.corpus.position(f.hits[f.selected])
		msg := f.normal.messages[position.message]
		detail := msg.Collapsed && !r.toolDetail
		want.reveal = reveal{}
		if !r.toolDetail {
			want.reveal = r.prefs.selectionReveal(f.normal.messages, position)
		}
		if !r.restoreAnchor {
			result.target = r.owner
			if detail {
				result.target = toolViewerTarget(r.owner, msg, position)
				result.target.searchSelected = true
			}
		}
	}
	if f.ownerProjection == nil || f.ownerProjection.width != r.width || f.ownerProjection.transcript.shown != want {
		f.ownerProjection, result.err = buildFindProjection(ctx, f.corpus, f.normal.messages, r.platform, r.styles, r.width, want)
		if result.err != nil {
			return result
		}
	}
	if result.target.searchSelected {
		message := result.target.origin.message
		if f.projection == nil || !f.projection.detail || f.projection.messageOffset != message || f.projection.width != r.width ||
			f.projection.transcript.shown.prefs.forDetail() != r.prefs.forDetail() {
			f.projection, result.err = buildFindTargetProjection(ctx, f.corpus, f.normal.messages, r.platform, r.styles, r.width, message, visibility{prefs: r.prefs})
			if result.err != nil {
				return result
			}
		}
	} else {
		f.projection = f.ownerProjection
	}
	result.offset = f.projection.rowForPosition(f.corpus, r.fallback)
	if !r.restoreAnchor && f.selected >= 0 && f.selected < len(f.hits) {
		result.offset = f.projection.rowForHit(f.hits[f.selected])
	}
	result.err = ctx.Err()
	return result
}

// findPlace is where the reader is in an applied plain view: the source
// position of the top row, how many rows the top row lies below that
// position's own row (a separator has no source position, so it anchors to its
// message), and whether the selected occurrence is on screen. It maps into
// other rows of the same width only: a rewrap voids the row distance.
type findPlace struct {
	anchor findPosition
	delta  int
	follow bool
	// restored marks the place of a frame brought back by a cancelled draft
	// or a return, whose saved reading position outlives a later rewrap.
	restored bool
}

func (m viewerModel) findPlace() findPlace {
	f := m.find.view
	place := findPlace{anchor: f.projection.positionForRow(f.corpus, m.vp.YOffset)}
	// A structural row below the first row of its element, such as the
	// separator that closes it, is anchored to that element. The heading of
	// its message is no fixed point: another element heads the message once a
	// filter shows a call before it.
	t := f.projection.transcript
	if e, ok := t.elementAt(m.vp.YOffset); ok && m.vp.YOffset > e.row && f.projection.rows[m.vp.YOffset].line < 0 {
		place.anchor = e.position(t.messages)
		place.anchor.message += f.projection.messageOffset
	}
	place.delta = max(0, m.vp.YOffset-f.projection.rowForPosition(f.corpus, place.anchor))
	if row, ok := f.selectedRow(); ok {
		place.follow = row >= m.vp.YOffset && row < m.vp.YOffset+m.vp.Height
	}
	return place
}

// keepFindPlace makes the request just queued land on place.
func (m viewerModel) keepFindPlace(place findPlace) viewerModel {
	m.find.latest.restoreAnchor, m.find.latest.keepPlace = true, true
	m.find.place = &place
	return m
}

// selectedRow is the row of the selected occurrence in the shown projection.
func (f findViewState) selectedRow() (int, bool) {
	if f.selected < 0 || f.selected >= len(f.hits) || f.projection.lineRows[f.hits[f.selected].line] < 0 {
		return 0, false
	}
	return f.projection.rowForHit(f.hits[f.selected]), true
}

// row maps the place into another projection of the same corpus, width and
// target. The reading row comes first. The window then moves only as far as an
// occurrence that was on screen needs to stay there.
func (place findPlace) row(f findViewState, height int) int {
	row := f.projection.rowForPosition(f.corpus, place.anchor)
	local := place.anchor
	local.message -= f.projection.messageOffset
	// The distance was measured within one element, which can have fewer rows
	// now: a header loses its separator when its group opens. The first member
	// that stands for a header these rows do not have starts on its own first
	// row.
	t := f.projection.transcript
	if i := t.elementFor(local); i >= 0 && !t.elements[i].hidden && (t.elements[i].header || local.field != findGroup) {
		row = min(row+place.delta, t.end(i)-1)
	}
	if hit, ok := f.selectedRow(); ok && place.follow {
		row = max(min(row, hit), hit-height+1)
	}
	return row
}

func (m viewerModel) applyFindResult(result findResultMsg, apply bool) viewerModel {
	if result.id != m.find.running {
		return m // another controller's completion cannot retire this controller
	}
	m.find.running = findWorkID{}
	m.find.cancel = nil
	if !apply || result.id != m.find.id() {
		return m
	}
	if result.err != nil {
		switch {
		case errors.Is(result.err, context.Canceled):
		case result.follow:
			// The rows on screen stay. The error may quote the transcript, so
			// the reader is told only that the layout failed (layoutNote).
			m.find.reflowFailed = true
		default:
			m.find.err = "find error: " + result.err.Error()
		}
		return m
	}
	// A reflow serves one width and one filter. The scheduler has not yet
	// replaced a request that a resize or a choice overtook.
	if result.follow && (result.view.normalWidth != m.contentWidth() || result.view.normal.shown != m.wanted()) {
		return m
	}
	if result.picker != nil {
		// Publish only picker data. Its corpus can have different line identities
		// from the still-applied frame; selection installs the new corpus and
		// projection together, never a mixed old-row/new-corpus presentation.
		m.find.picker.results = result.picker
		m.find.picker = m.find.picker.window(m.height - 3)
		m.find.applied, m.find.latest = result.id, nil
		return m.sizeFindInput()
	}
	place := m.find.place
	if !result.keepPlace || result.target != m.target || !result.view.plain {
		place = nil
	}
	// A reflow lands where the reader is now, on the rows it replaces.
	reading := m.landing()
	if result.view.plain {
		// A search takes the reader to its own occurrences. The target of an
		// earlier jump is given up before the frame behind a detail is saved
		// with it.
		m.goal = jumpTarget{}
	}
	m = m.showFindTarget(result.target)
	if result.view.fuzzy {
		m = m.clearFindOwner()
	}
	m.find.view = result.view
	m.find.wrapped = result.wrapped
	m.find.applied = result.id
	m.find.latest, m.find.place = nil, nil
	m = m.showFindView(result.offset)
	if place != nil {
		// The window may have changed height since the request was queued.
		m.vp.SetYOffset(place.row(m.find.view, m.vp.Height))
	}
	// The target of a jump decides where normal rows land (withLayout): the
	// last page may have kept the window away from it.
	if result.follow && !m.goal.set() {
		m = m.land(reading)
	}
	// The applied rows decide the frame's reveal, a detail having none.
	m.reveal = m.active.shown.reveal
	if !result.view.plain {
		m = m.retireOpenedReveal()
	}
	if m.find.submit == result.id.revision {
		m = m.commitFind()
	}
	return m.sizeFindInput()
}

func (m viewerModel) showFindView(offset int) viewerModel {
	f := m.find.view
	if f.plain {
		return m.withLayout(f.projection.transcript, f.projection.width, offset)
	}
	return m.withLayout(f.normal, f.normalWidth, offset)
}

func (m viewerModel) invalidateFind() viewerModel {
	m.find.revision++
	m.find.pending = nil
	m.find.latest = nil
	m.find.place = nil
	m.find.reflowFailed = false
	m.find.submit = 0
	if m.find.cancel != nil {
		m.find.cancel()
	}
	return m
}

func (m viewerModel) cancelFind() viewerModel {
	snapshot := m.find.snapshot
	m = m.invalidateFind()
	m.find.editing, m.find.snapshot, m.find.err = false, nil, ""
	m.find.picking, m.find.picker = false, findPicker{}
	if snapshot == nil {
		return m
	}
	// Keep the live scheduler so its cancelled completion can retire. Restore
	// the complete pre-edit frame's target and presentation.
	controller := m.find
	m.viewerTargetFrame = snapshot.frame.clone()
	m.parents = snapshot.parents
	m.find = controller
	m.find.view = snapshot.frame.find.view
	m.find.wrapped = snapshot.frame.find.wrapped
	m.find.place = nil
	rewrapped := snapshot.frame.wrapWidth != m.contentWidth()
	normal := snapshot.normalRestore || !snapshot.frame.find.view.plain
	var place *findPlace
	if !rewrapped && !normal {
		// Take the saved place before the window is fitted to rows that may
		// be about to be replaced.
		saved := m.findPlace()
		saved.restored = true
		place = &saved
	}
	m.vp.resize(m.viewportHeight())
	m = m.landOnGoal()
	// The draft took every key, so no preference changed during it. The
	// snapshot itself can still predate one: its re-preparation was pending
	// when the draft began and the draft superseded it. Normal rows are back
	// at once, whatever their width: the scheduler reflows them where the
	// reader is (ensureLayout).
	if !snapshot.normalRestore && (!snapshot.frame.find.view.plain || !rewrapped && m.rowsFollowReader()) {
		m.find.applied = m.find.id()
		return m
	}
	m = m.queueFind(m.find.view.query, snapshot.frame.anchor, snapshot.frame.anchor, true, normal)
	// The occurrence counter and the reading position are independent after
	// manual scrolling. Cancel restores both, rather than jumping to selection.
	m.find.latest.restoreAnchor = true
	if place != nil {
		m = m.keepFindPlace(*place)
	}
	return m
}

func (m viewerModel) commitFind() viewerModel {
	if m.find.input.Value() == "" {
		anchor := m.find.anchor
		m.find.editing, m.find.snapshot = false, nil
		return m.clearFindAt(anchor, false)
	}
	m.find.editing, m.find.snapshot, m.find.submit = false, nil, 0
	m.find.input.Blur()
	return m
}

// clearFindAt clears the search at a canonical position: the selected
// occurrence, or else where the reader is.
func (m viewerModel) clearFindAt(anchor findPosition, selected bool) viewerModel {
	if m.target.searchSelected {
		m = m.clearFindOwner()
		m.target.searchSelected = false
		// This becomes an ordinary manually scoped detail. Normal rendering is
		// prepared off Update; the old corpus remains only for the pending view.
		m.find.view.normal = renderedTranscript{messages: m.active.messages}
		m.find.view.normalWidth = 0
		anchor.message = 0
		// The owner keeps its opened groups in its saved frame. A detail has
		// none, and the plain rows on screen are now the detail's own.
		m.opened = nil
		m.find.view.ownerProjection = m.find.view.projection
	}
	// A row of a message's leading element names the message alone. What the
	// reader saw there is that element: a call or a run of prose, which a
	// preference may hide and the reveal must then name.
	if i := m.active.elementFor(anchor); anchor.field == 0 && i >= 0 {
		anchor = m.active.elements[i].position(m.active.messages)
	}
	// The reader saw a selected occurrence. Any other anchor counts only on
	// rows of the current preferences: an empty view names no text, and rows
	// still being replaced after a preference change may show what the reader
	// has just hidden.
	seen := selected || m.active.showsPosition(anchor) && m.rowsFollowReader()
	return m.clearFindTo(anchor, seen)
}

// clearFindTo returns the frame to its normal view at anchor. If the reader
// saw that text, on the rows of this frame or in the detail a search opened
// over it, it stays readable there even when the preferences hide it, until
// the reader leaves it (retireLeftReveal).
func (m viewerModel) clearFindTo(anchor findPosition, seen bool) viewerModel {
	m = m.invalidateFind()
	m.find.editing, m.find.snapshot, m.find.err = false, nil, ""
	m.find.view.query, m.find.view.hits, m.find.view.selected = "", nil, -1
	m.find.view.fuzzy = false
	m.reveal = reveal{}
	if seen {
		m.reveal = m.revealAt(m.find.view.normal.messages, anchor)
	}
	// Normal rows of another width or filter are prepared first, and land on
	// the anchor. Rows that differ in the rendering mode alone return at once:
	// the scheduler lays the other mode out where the reader is by then
	// (ensureLayout), so a mode chosen during the search cannot bring the
	// reader back here later.
	normal := m.find.view.normal.shown
	if m.find.view.normalWidth != m.contentWidth() || normal != m.wanted().inModeOf(normal) {
		return m.queueFind("", anchor, anchor, false, true)
	}
	m.find.view.plain = false
	m.find.applied = m.find.id()
	return m.showFindView(m.find.view.normal.rowForAnchor(anchor))
}

// leaveFind ends a search, and search work still being prepared, without
// waiting for anything: the frame's normal rows are on screen again on the
// same key, as they are. Rows of another width are clipped to the window and
// rows of another filter are laid out under the current one by the caller
// (refilter), on Update, until the reflow the scheduler queues replaces them
// where the reader then is (ensureLayout). A prompt or edit jump leaves a
// search this way, so that its target, and not an anchor a worker holds,
// decides where the reader is.
func (m viewerModel) leaveFind() viewerModel {
	m = m.invalidateFind()
	m.find.editing, m.find.snapshot, m.find.err = false, nil, ""
	m.find.view.query, m.find.view.hits, m.find.view.selected = "", nil, -1
	m.find.view.fuzzy = false
	m.find.applied = m.find.id()
	if !m.find.view.plain {
		return m
	}
	m.find.view.plain = false
	return m.withLayout(m.find.view.normal, m.find.view.normalWidth, m.vp.YOffset)
}

func (m viewerModel) clearFind() viewerModel {
	f := m.find.view
	if f.selected >= 0 && f.selected < len(f.hits) {
		return m.clearFindAt(f.corpus.position(f.hits[f.selected]), true)
	}
	return m.clearFindAt(m.findReadingAnchor(), false)
}

func (m viewerModel) updateFindInput(msg tea.Msg) (viewerModel, tea.Cmd) {
	if m.find.picking {
		return m.updateFindPicker(msg)
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "esc":
			return m.cancelFind(), nil
		case "enter":
			if m.find.err != "" {
				m = m.queueFind(m.find.input.Value(), m.find.anchor, m.findReadingAnchor(), false, false)
			}
			if m.find.applied == m.find.id() {
				return m.commitFind(), nil
			}
			m.find.submit = m.find.revision
			return m, nil
		}
	}
	before := m.find.input.Value()
	var cmd tea.Cmd
	m.find.input, cmd = m.find.input.Update(msg)
	if query := m.find.input.Value(); query != before {
		fallback := m.findReadingAnchor()
		if query == "" {
			fallback = m.find.anchor
		}
		m = m.queueFind(query, m.find.anchor, fallback, false, false)
	}
	return m, cmd
}

func (m viewerModel) stepFind(delta int) viewerModel {
	view := m.find.view
	if m.find.applied != m.find.id() {
		switch desired := m.find.latest; {
		case desired != nil && desired.navigation:
			view = desired.view // repeated keys advance the latest requested hit
		case desired != nil && desired.keepPlace && view.plain && desired.query == view.query:
			// Only the rows of the committed view are being prepared again.
			// Its occurrences stand, so the step supersedes that request.
		default:
			return m
		}
	}
	n := len(view.hits)
	if n == 0 {
		return m
	}
	next := view.selected + delta
	selected := (next + n) % n
	anchor := view.corpus.position(view.hits[selected])
	m = m.queueFind(view.query, anchor, anchor, true, false)
	// Selection belongs to the prepared target. Keep the applied view coherent
	// if slash/cancel snapshots it before this navigation command completes.
	m.find.latest.view = view
	m.find.latest.view.selected = selected
	m.find.latest.wrapped = next < 0 || next >= n
	m.find.latest.navigation = true
	return m
}

// Acceptance replaces exact navigation immediately, even while its target is
// being prepared. The previously applied query cannot turn fuzzy rune spans
// into occurrences when n/N arrives before that completion.
func (m viewerModel) exactFindActive() bool {
	return m.find.view.query != "" && !m.pendingFuzzySelection()
}

func (m viewerModel) pendingFuzzySelection() bool {
	desired := m.find.latest
	return desired != nil && desired.navigation && desired.view.fuzzy
}

// reissueFind prepares the desired presentation again under a new layout
// identity, so a result for the previous width or preferences cannot apply. A
// committed view then follows its selected occurrence. With keepReading, for a
// change that leaves the rows on screen at their width, it keeps the reader's
// place instead (findPlace). A width change voids a pending place: a restored
// frame then resumes from its reading position alone, and a committed view
// follows its occurrence like any resize.
func (m viewerModel) reissueFind(keepReading bool) viewerModel {
	m.find.layout++
	if m.find.picking {
		m.find.picker = m.find.picker.window(m.height - 3)
		return m.queueFind(m.find.input.Value(), m.find.anchor, m.find.anchor, false, false).sizeFindInput()
	}
	anchor := m.findReadingAnchor()
	query := m.find.view.query
	if m.find.editing {
		query = m.find.input.Value()
		anchor = m.find.anchor
	}
	submit := m.find.submit != 0
	keep := m.find.view.plain && query == m.find.view.query
	normal := !m.find.view.plain && !m.find.editing
	sameWidth := m.find.view.plain && m.find.view.projection.width == m.contentWidth()
	place := m.find.place
	restoreAnchor := false
	switch {
	case place != nil && !sameWidth:
		if place.restored {
			restoreAnchor, anchor = true, place.anchor
		}
		place = nil
	case place == nil && keepReading && sameWidth && !m.find.editing:
		live := m.findPlace()
		place = &live
	}
	navigation := m.find.latest != nil && m.find.latest.navigation
	requested := m.find.latest
	if desired := m.find.latest; desired != nil && (desired.normal || desired.restoreAnchor) && !desired.keepPlace {
		// A restore can still be preparing while a different presentation is
		// visible. Resizing follows the requested target, never that old view.
		query, anchor = desired.query, desired.anchor
		normal, restoreAnchor, keep = desired.normal, desired.restoreAnchor, true
		place = nil
	}
	if navigation {
		// An accepted picker row may still be preparing over normal rendering
		// or an older exact query. Resize carries the entire requested operation,
		// not just its hits; otherwise it can clear or rescan that selection.
		query, anchor = requested.query, requested.anchor
		normal, restoreAnchor, keep = false, false, true
		place = nil
	}
	if place != nil {
		anchor = place.anchor
	}
	m = m.queueFind(query, anchor, anchor, keep, normal)
	m.find.latest.restoreAnchor = restoreAnchor
	if place != nil {
		m = m.keepFindPlace(*place)
	}
	if navigation {
		// Width changes supersede prepared rows, not the requested occurrence.
		m.find.latest.view = requested.view
		m.find.latest.wrapped = requested.wrapped
		m.find.latest.navigation = true
	}
	if submit {
		m.find.submit = m.find.revision
	}
	return m.sizeFindInput()
}

func (m viewerModel) findCounter() string {
	if m.find.err != "" {
		return m.find.err
	}
	if m.find.pending != nil || m.find.running != (findWorkID{}) && m.find.applied != m.find.id() {
		return "finding…"
	}
	f := m.find.view
	if m.find.picking {
		p := m.find.picker
		if p.results == nil || len(p.results.hits) == 0 {
			return "no matches"
		}
		return fmt.Sprintf("%d/%d", p.cursor+1, len(p.results.hits))
	}
	if f.fuzzy {
		return "fuzzy selection · plain text"
	}
	if f.query == "" {
		return "find · plain text"
	}
	if len(f.hits) == 0 {
		return "no matches"
	}
	count := fmt.Sprintf("%d/%d", f.selected+1, len(f.hits))
	if m.find.wrapped {
		count += " · wrapped"
	}
	return count
}

func (m viewerModel) findFooter() string {
	counter := m.findCounter()
	value := "/ " + m.find.view.query
	if m.find.editing {
		value = m.find.input.View()
	}
	return inputRow(value, counter, m.width)
}

// inputRow is a query and its counter on one row. A row that cannot hold both
// keeps the counter.
func inputRow(value, counter string, width int) string {
	width = max(1, width)
	countWidth := ansi.StringWidth(counter)
	if countWidth+4 >= width {
		return ansi.Truncate(counter, width, "")
	}
	return ansi.Truncate(value, width-countWidth-2, "") + "  " + counter
}

func (m viewerModel) findViewport() string {
	f := m.find.view
	hits, selected := f.hits, f.selected
	if m.find.applied != m.find.id() {
		hits, selected = nil, -1 // never paint an obsolete query's highlights
	}
	rows := make([]string, m.vp.Height)
	// A committed view whose transcript shows no row says why, as the normal
	// view does. A draft takes the keys it would name as text.
	if len(f.projection.rows) == 0 && len(m.canonicalMessages()) > 0 && !m.find.editing {
		rows[0] = m.emptyState()
	}
	for i, ri := range m.windowRows() {
		if ri >= len(f.projection.rows) {
			break
		}
		if f.fuzzy {
			rows[i] = f.projection.highlightFuzzyRow(f.corpus, ri, hits, m.styles)
		} else {
			rows[i] = f.projection.highlightRow(f.corpus, ri, hits, selected, m.styles)
		}
		if heading, ok := m.timelessHeading(ri); ok {
			rows[i] = heading
		}
		if m.focusedMarker >= 0 && m.active.rowForMarker(m.focusedMarker) == ri {
			// An open group header carries the other glyph. A row has one.
			rows[i] = strings.Replace(strings.Replace(rows[i], "▸", "▶", 1), "▾", "▼", 1)
		}
		rows[i] = ansi.Truncate(rows[i], max(1, m.width), "")
	}
	return strings.Join(rows, "\n")
}

// findShown reports whether the find presentation owns the screen: a draft, a
// committed plain view or a find error.
func (m viewerModel) findShown() bool {
	return m.find.editing || m.find.view.plain || m.find.err != ""
}

// showsTranscript reports whether the terminal shows at least one transcript
// row, so that a copy never acts on a row the reader cannot see. findView
// gives its header and footer the screen below three rows. The normal view
// always emits its header, a row and the help line, and the renderer keeps the
// bottom of a frame that does not fit, so its row survives from two rows up.
func (m viewerModel) showsTranscript() bool {
	rows := 2
	if m.findShown() {
		rows = 3
	}
	return m.ready && m.height >= rows && !m.rowsAwaitReader()
}

// rowsAwaitReader reports rows that were prepared under other preferences,
// opened groups or another reveal than the frame's current ones. For a plain
// find view the worker is preparing their replacement, and until it arrives
// they may show what the reader has just hidden: nothing on them is copied or
// opened. The normal view does not wait, because applyChoices replaces its
// rows on the key that changes them. The check covers it all the same.
func (m viewerModel) rowsAwaitReader() bool {
	return !m.rowsFollowReader()
}

func (m viewerModel) findView() string {
	if m.find.picking {
		return m.findPickerView()
	}
	height := max(1, m.height)
	footer := m.findFooter()
	if height == 1 {
		return footer
	}
	label := "find · plain text · esc clear · ? help · n/N next/previous · q back"
	if m.find.view.fuzzy {
		label = "find · plain text · esc clear · ? help · n/N markers · ctrl+f fuzzy · q back"
	}
	if m.find.editing {
		label = "find · plain text · enter commit · esc cancel"
	}
	header := ansi.Truncate(label, max(1, m.width), "")
	if height == 2 {
		return header + "\n" + footer
	}
	var body string
	if m.find.view.plain && m.find.view.projection != nil {
		body = m.findViewport()
	} else {
		body = m.normalViewport()
	}
	// Search gives the footer priority at small sizes. It deliberately omits
	// the optional original-project metadata row while input owns the screen.
	rows := strings.Split(body, "\n")
	rows = rows[:min(len(rows), height-2)]
	for i := range rows {
		rows[i] = ansi.Truncate(rows[i], max(1, m.width), "")
	}
	return header + "\n" + strings.Join(rows, "\n") + "\n" + footer
}
