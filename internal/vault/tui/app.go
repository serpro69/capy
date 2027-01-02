package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
)

// mode is the active screen. The TUI is mode-based (one full-screen pane at a
// time) rather than the side-by-side list+viewer split sketched in design.md
// §Layout — a deliberate v1 simplification that satisfies the Task 6.8 flow
// (browse → view → search → jump) with less layout/focus machinery. The split
// layout is a deferred UX refinement (see the tasks.md follow-up).
type mode int

const (
	modeList mode = iota
	modeView
	modeSearch
	modeRaw
	modeDelete
)

// dataStore is the slice of *vault.VaultStore the TUI reads through. Defined at
// the consumer (Go convention) so tests can drive the app with an in-memory stub
// instead of an encrypted DB. Each method takes a context to mirror VaultStore's
// real signatures; the TUI supplies the program context (see Model.ctx).
type dataStore interface {
	ListSessions(ctx context.Context, opts vault.ListOptions) ([]vault.Session, error)
	GetSession(ctx context.Context, prefix string) (*vault.Session, error)
	GetFiles(ctx context.Context, sessionUUID string) ([]vault.File, error)
	Search(ctx context.Context, opts vault.SearchOptions) ([]vault.SearchResult, error)
	RenameSession(ctx context.Context, prefix string, opts vault.RenameOptions) (*vault.Session, error)
	SetSessionProject(ctx context.Context, prefix string, opts vault.ProjectOptions) (*vault.Session, error)
	PrepareDelete(context.Context, []string, vault.DeleteOptions) (*vault.DeletePlan, error)
	ApplyDelete(context.Context, *vault.DeletePlan) error
}

// editTarget distinguishes the two fields sharing the root editor lifecycle.
type editTarget int

const (
	editTitle editTarget = iota + 1
	editProject
)

// The editor's fixed texts share one reserved row: prompt, value area,
// two-space gap, hint. Every rune here is single-width, so rune counts are
// display widths (the same measurement truncate uses), which is what
// layoutSubmodels relies on to size the value area.
const (
	renamePrompt     = "name (empty clears): "
	projectPrompt    = "project (empty clears): "
	renameHint       = "enter save · esc cancel"
	renameSavingHint = "saving…"
)

// renameResultMsg carries either asynchronous metadata write back into Update.
// sess is the store's post-write session metadata, nil on error.
type renameResultMsg struct {
	target  editTarget
	sess    *vault.Session
	cleared bool
	err     error
}

// viewerFrame is one suspended level of a parent → child session chain: the
// parent's viewer as it was the moment its child marker was opened. It wraps the
// whole viewerModel rather than the (session, files, offset, focused marker)
// tuple the plan sketched: the value model already carries exactly that state
// plus the parent's rendered transcript and any open detail view, so a pop is a
// restoration of detached frames — no re-parse or lost detail/search state.
// The cost is holding each suspended level's render in memory for the depth of
// the chain, which is bounded by how many children the user drills into (Codex
// nests one or two levels). A pop resumes under a fresh execution epoch and
// re-wraps at the current width, preserving the saved logical reading anchor.
type viewerFrame struct {
	viewer viewerModel
}

// Options configures the initial screen, set from the launching CLI command.
type Options struct {
	Mode      string // "list" (default) | "search" | "view"
	Query     string // initial query for search mode
	SessionID string // session to open for view mode (partial UUID, 8+ chars)
	// List configures the session browser. Its project and platform also
	// scope live search. The zero value starts in roots mode without a cap.
	List vault.ListOptions
	// ResolveRememberDeletions reads the invocation project's policy on review.
	ResolveRememberDeletions func() (bool, error)
	// NoMouse leaves the mouse to the terminal: no wheel, click or drag
	// reaches the TUI.
	NoMouse bool
}

// captureMouse asks the terminal for mouse events by default. It stays off
// until a drag can select and copy text (Task 22 of
// docs/feat/wip/vault-tui-reading-experience): capture takes the terminal's
// own selection away, and wheel steps alone do not make up for that.
const captureMouse = false

// Model is the root bubbletea model composing the list, viewer, and search
// sub-models and routing keys by mode.
type Model struct {
	// ctx is the program context from Run. Carrying it on the model is the
	// deliberate exception to "don't store a context in a struct": bubbletea owns
	// the Update/View signatures, so a context cannot be threaded as a parameter
	// through the keystroke-driven DB reads (openSession, search). The model's
	// lifetime is exactly the program context's lifetime — both are created in Run
	// and discarded when Run returns — so there is no ambiguity about which context
	// is active. It lets the async FTS query (searchModel.runSearch) and the
	// per-keystroke reads honor program cancellation (ctrl+c / tea.WithContext).
	ctx context.Context

	store  dataStore
	styles Styles

	mode     mode
	prevMode mode // where view mode returns to (list or search)

	list                     listModel
	viewer                   viewerModel
	search                   searchModel
	raw                      rawModel
	deletion                 deleteReview
	deleteOutput             *deletePreviewOutput
	deleteReportTag          string
	deleteSearchSeq          int
	deleteSeq                uint64
	deleteNeedsReload        bool
	resolveRememberDeletions func() (bool, error)
	quitAfterDelete          bool
	// Raw viewing suspends the current screen without changing its navigation chain.
	rawReturn mode
	rawSeq    int
	rawCancel context.CancelFunc

	// viewerStack holds the viewers a child-session open (viewerActionOpenChild)
	// stepped away from, innermost last: opening a child pushes the current
	// viewer and loads the child into m.viewer; esc/q pops back to the parent
	// exactly as it was (scroll offset, focused marker, detail state) instead of
	// returning to prevMode. Empty whenever the viewer was opened from list or
	// search, so those flows are unchanged (design § TUI — root-routed child
	// open). See viewerFrame for why a frame is the whole viewer.
	//
	// Suspended frames are not refreshed by handleRenameResult: an edit only
	// ever targets the session currently shown, and a chain cannot loop, so no
	// suspended frame can hold the edited session.
	viewerStack []viewerFrame
	findEpoch   uint64 // root-issued identity; never reused after reopening a session
	// prefs is the one preference set of this invocation. It follows the reader
	// across sessions, children and returns: every viewer gets a copy.
	prefs readerPrefs

	// clipOut is where the OSC-52 clipboard escape is written for the `c` key —
	// os.Stderr in production, checked independently of stdout by requestCopy.
	// Tests can inject an in-memory writer.
	clipOut io.Writer
	// copyRequest numbers the copy requests sent to clipOut. A write failure
	// that arrives late is reported only while its request is still the latest.
	copyRequest uint64
	// action is the deferred CLI intent (restore/resume) recorded when the user
	// presses r/R; Run returns it after the program exits so the CLI performs the
	// exec with a restored terminal. ActionNone until requested.
	action Action

	// The rename editor is root-model state (not per-mode) because every mode —
	// list/viewer (e), search (ctrl+e), and project editing (ctrl+g) — opens the same
	// single-line input over the current body. While renaming, keys route to the
	// editor before mode routing; while renamePending, all input is consumed so
	// a duplicate submit cannot fire a second write and Esc cannot close the
	// editor mid-flight (an error result must find the editor open, text intact).
	renameInput   textinput.Model
	renaming      bool
	renamePending bool
	renameUUID    string // full UUID of the edit target
	editTarget    editTarget
	originalPath  string // authoritative imported path shown by the project editor

	width, height int
	status        string // transient one-line status; reserves the bottom row when set
	statusErr     bool   // render status with the error style (red) vs. neutral info
	initCmd       tea.Cmd
	quitting      bool
}

// Run starts the interactive TUI against st, blocking until the user quits. The
// caller owns st's lifecycle (the TUI never opens or closes it). ctx (the
// command context) cancels the program on interrupt.
//
// It returns the deferred Action the user requested (restore/resume), or
// ActionNone when they simply quit. The CLI performs that action AFTER Run
// returns — by then bubbletea has torn down the alt-screen and restored the raw
// TTY, which the restore/exec surface requires (it writes files / hands the
// terminal to `claude --resume`).
func Run(ctx context.Context, st *vault.VaultStore, opts Options) (Action, error) {
	// Also cancel commands on terminal errors or Bubble Tea's own signal exit,
	// which need not cancel the caller's context or pass through our key handler.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m, err := newModel(ctx, st, opts)
	if err != nil {
		return Action{}, err
	}
	// A closed stdout pipe must return EPIPE to the renderer so Run can
	// report any committed deletion after tearing down the terminal.
	brokenPipe := make(chan os.Signal, 1)
	signal.Notify(brokenPipe, syscall.SIGPIPE)
	defer signal.Stop(brokenPipe)
	// Bubble Tea drops renderer errors. Leave an unusable terminal through
	// the normal quit path, which waits for any confirmed write to finish.
	failed := make(chan struct{})
	m.deleteOutput.failed = failed
	m.initCmd = tea.Batch(m.initCmd, func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-failed:
			return tea.Quit()
		}
	})
	final, err := tea.NewProgram(m, programOptions(ctx, m, opts, captureMouse)...).Run()
	err = errors.Join(err, m.deleteOutput.finishReports(os.Stderr))
	fm, ok := final.(Model)
	if !ok {
		return Action{}, err
	}
	if fm.quitAfterDelete && fm.statusErr {
		err = errors.Join(err, errors.New(fm.status))
	}
	if err != nil {
		return Action{}, err
	}
	return fm.action, nil
}

// programOptions are the options Run starts the program with. capture is
// captureMouse there and a parameter for the tests of mouse reporting. Cell
// motion reports the pointer only while a button is held. Bubble Tea turns
// reporting off again with the rest of its terminal teardown.
func programOptions(ctx context.Context, m Model, opts Options, capture bool) []tea.ProgramOption {
	options := []tea.ProgramOption{tea.WithAltScreen(), tea.WithContext(ctx), tea.WithFilter(waitForDelete), tea.WithOutput(m.deleteOutput)}
	if capture && !opts.NoMouse {
		options = append(options, tea.WithMouseCellMotion())
	}
	return options
}

func newModel(ctx context.Context, st dataStore, opts Options) (Model, error) {
	styles := DefaultStyles()

	sessions, err := st.ListSessions(ctx, opts.List)
	if err != nil {
		return Model{}, fmt.Errorf("loading sessions: %w", err)
	}

	ri := textinput.New()
	ri.Prompt = renamePrompt
	ri.CharLimit = 256

	list := newListModel(sessions, opts.List, styles, 0, 0)
	search := newSearchModel(ctx, st, styles, 0, 0)
	search.platform = opts.List.Platform
	search.project = opts.List.Project

	m := Model{
		ctx:                      ctx,
		store:                    st,
		resolveRememberDeletions: opts.ResolveRememberDeletions,
		deleteOutput:             &deletePreviewOutput{File: os.Stdout},
		styles:                   styles,
		mode:                     modeList,
		list:                     list,
		viewer:                   newViewerModel(styles, 0, 0),
		search:                   search,
		renameInput:              ri,
		clipOut:                  os.Stderr,
	}

	switch opts.Mode {
	case "search":
		m.mode = modeSearch
		m.prevMode = modeList
		var cmd tea.Cmd
		m.search, cmd = m.search.setQuery(opts.Query)
		m.initCmd = cmd
	case "view":
		// opts.SessionID is the operator's argument, so it keeps the store's
		// prefix lookup; in-TUI opens use full IDs through openSession.
		sess, err := m.store.GetSession(m.ctx, opts.SessionID)
		if err != nil {
			return Model{}, fmt.Errorf("opening session %s: %w", opts.SessionID, err)
		}
		loaded, err := m.showSession(sess, modeList, nil)
		if err != nil {
			return Model{}, err
		}
		m = loaded
	}
	return m, nil
}

func (m Model) Init() tea.Cmd { return m.initCmd }

// bodyHeight is the height available to the active sub-model: one row is reserved
// for the status line whenever a status is set, and one for the rename editor
// while it is open, so the composed View never exceeds m.height (which would
// scroll the alt-screen and flicker every frame).
func (m Model) bodyHeight() int {
	h := m.height
	if m.status != "" {
		h--
	}
	if m.renaming {
		h--
		if m.editTarget == editProject {
			h-- // original path, separate from the editable override
		}
	}
	return max(1, h)
}

// layoutSubmodels (re)sizes every sub-model to the current width and bodyHeight.
// Routing both WindowSizeMsg and status changes through here keeps the reserved
// status row consistent across resizes.
func (m Model) layoutSubmodels() Model {
	h := m.bodyHeight()
	m.list = m.list.setSize(m.width, h)
	if m.mode != modeRaw {
		m.viewer = m.viewer.setSize(m.width, h)
	}
	m.raw = m.raw.setSize(m.width, h)
	m.search = m.search.setSize(m.width, h)
	if m.mode == modeDelete {
		m.deletion.resize(m.width, h)
	}
	m.renameInput.Prompt = renamePrompt
	if m.editTarget == editProject {
		m.renameInput.Prompt = projectPrompt
		if m.width > 0 && m.width < utf8.RuneCountInString(projectPrompt)+8 {
			m.renameInput.Prompt = "> "
		}
	}
	boundInputWidth(&m.renameInput, m.width, utf8.RuneCountInString(m.editorHint()))
	return m
}

// boundInputWidth sizes a single-line textinput's value area so the whole row
// — prompt, value, cursor, and a trailing hint of hintWidth cells (0 when
// nothing follows the input) — fits in rowWidth. Without a bound, a value wider
// than the terminal runs past the edge, where the renderer truncates the row
// and the cursor vanishes (the user types blind); with one, textinput scrolls
// the value horizontally under the cursor. textinput renders up to Width value
// cells plus one cursor cell, hence the extra cell reserved here. A rowWidth
// of 0 (terminal size not yet known) leaves the input unbounded.
//
// textinput recomputes its scroll window only when the cursor moves outside it
// (handleOverflow), never on a Width change — so after a resize a cursor
// sitting inside the old, wider window would keep rendering that window.
// Jumping to the end always re-bounds the window to the new Width; moving back
// then either keeps that bounded window or re-bounds from the left.
func boundInputWidth(in *textinput.Model, rowWidth, hintWidth int) {
	if rowWidth <= 0 {
		in.Width = 0
		return
	}
	gap := 0
	if hintWidth > 0 {
		gap = 2 // the two-space separator before a hint
	}
	in.Width = max(1, rowWidth-utf8.RuneCountInString(in.Prompt)-1-gap-hintWidth)
	pos := in.Position()
	in.CursorEnd()
	in.SetCursor(pos)
}

// withStatus shows a neutral (info) status; withError shows an error-styled one;
// clearStatus removes it. Each re-lays-out the sub-models so the reserved row
// appears/disappears. clearStatus is a no-op (and skips the relayout) when no
// status is set.
func (m Model) withStatus(s string) Model {
	m.deleteReportTag = ""
	m.status = s
	m.statusErr = false
	return m.layoutSubmodels()
}

func (m Model) withError(s string) Model {
	m.deleteReportTag = ""
	m.status = s
	m.statusErr = true
	return m.layoutSubmodels()
}

func (m Model) clearStatus() Model {
	if m.status == "" {
		return m
	}
	m.status = ""
	m.deleteReportTag = ""
	m.statusErr = false
	return m.layoutSubmodels()
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	out, ok := next.(Model)
	if !ok {
		return next, cmd
	}
	if out.mode == modeView && !out.quitting {
		var findCmd tea.Cmd
		out.viewer, findCmd = out.viewer.nextFindCommand()
		cmd = tea.Batch(cmd, findCmd)
	}
	return out, cmd
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.quitAfterDelete && m.quitting {
		return m, nil
	} // preserve the final outcome until tea.Quit arrives
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m.layoutSubmodels(), nil
	case tea.KeyMsg:
		if m.mode == modeDelete {
			return m.updateDelete(msg)
		}
		if msg.String() == "ctrl+c" {
			m.viewer = m.viewer.invalidateFind()
			if m.rawCancel != nil {
				m.rawCancel()
			}
			m.quitting = true
			return m, tea.Quit
		}
		// A transient status (copy confirmation, error) clears on the next keystroke
		// so it never lingers. The "c" copy key is exempt — it sets its own status
		// this same update; clearing first would just relayout twice — but only in
		// normal routing: while renaming, "c" just types into the editor.
		if msg.String() != "c" || m.renaming {
			m = m.clearStatus()
		}
		// The open rename editor consumes every key before mode routing, so a
		// mode's own bindings (including a search input that would otherwise eat
		// the keystroke) never fire while the user is editing a name.
		if m.renaming {
			return m.updateRename(msg)
		}
		// Local input and an overlay own every application shortcut, including
		// Ctrl+G's root-level project editor. Existing metadata modals retain priority.
		if m.mode == modeView && m.viewer.takesKeys() {
			var cmd tea.Cmd
			m.viewer, cmd, _ = m.viewer.Update(msg)
			return m, cmd
		}
		if msg.String() == "ctrl+g" {
			return m.startProjectEdit()
		}
		switch m.mode {
		case modeList:
			return m.updateList(msg)
		case modeView:
			return m.updateView(msg)
		case modeSearch:
			return m.updateSearch(msg)
		case modeRaw:
			return m.updateRaw(msg)
		}
	case tea.MouseMsg:
		return m.updateMouse(msg)
	case clipboardWriteFailedMsg:
		if msg.request != m.copyRequest {
			return m, nil // a newer copy request owns the status
		}
		return m.withError("clipboard write failed"), nil
	case findResultMsg:
		m.viewer = m.viewer.applyFindResult(msg, m.mode == modeView && !m.quitting)
		return m, nil
	case rawLoadedMsg:
		if m.mode != modeRaw || msg.seq != m.rawSeq || !m.raw.loading {
			return m, nil
		}
		m.rawCancel()
		m.rawCancel = nil
		m.raw.loading = false
		if msg.err != nil {
			m.raw.err = "opening raw transcript: " + msg.err.Error()
		} else {
			m.raw.vp = msg.vp
			m.raw.contentWidth = msg.contentWidth
		}
		m.raw = m.raw.setSize(m.width, m.bodyHeight())
		return m, nil
	case renameResultMsg:
		return m.handleRenameResult(msg)
	case deletePreparedMsg:
		return m.handleDeletePrepared(msg)
	case deleteAppliedMsg:
		return m.handleDeleteApplied(msg)
	case searchResultsMsg:
		refreshFailed := m.search.refreshReason != "" && msg.seq == m.search.seq && msg.err != nil
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		if refreshFailed {
			m = m.withError(m.search.status)
			if msg.seq == m.deleteSearchSeq {
				m.deleteReportTag = m.deleteOutput.report(msg.seq, m.status)
			}
		}
		return m, cmd
	case debounceMsg:
		// Search-owned messages always reach the search model regardless of the
		// active mode: the post-rename background rerun (handleRenameResult) and a
		// debounce tick that outlives leaving search mode must not be dropped by
		// mode routing.
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}

	// The remaining messages, such as a cursor blink, go to the active
	// sub-model.
	switch m.mode {
	case modeDelete:
		return m, nil
	case modeRaw:
		var cmd tea.Cmd
		m.raw.vp, cmd = m.raw.vp.Update(msg)
		return m, cmd
	case modeView:
		var cmd tea.Cmd
		m.viewer, cmd, _ = m.viewer.Update(msg)
		return m, cmd
	case modeSearch:
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	default:
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}
}

func (m Model) updateList(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.list.filtering {
		return m.updateListFilter(msg)
	}
	switch msg.String() {
	case "m", "a", "A":
		var cmd tea.Cmd
		m.list, cmd = m.list.mark(msg.String())
		return m, cmd
	case "x":
		return m.beginDelete()
	case "v":
		sess, ok := m.list.selected()
		if !ok {
			return m, nil
		}
		store := m.store
		return m.startRaw(sess.UUID+" · archived JSONL", func(ctx context.Context) ([]byte, error) {
			loaded, err := getSession(ctx, store, sess.UUID)
			if err != nil {
				return nil, err
			}
			return loaded.RawJSONL, nil
		})
	case "q":
		m.quitting = true
		return m, tea.Quit
	case "/":
		m.mode = modeSearch
		m.prevMode = modeList
		return m, nil
	case "f":
		// Opening the filter refreshes the list's snapshot once; keystrokes then
		// filter that snapshot in memory. A failed refresh keeps the current
		// items (never blank the browser) and says so in the status line.
		next, cmd, err := m.reloadSessions()
		if err != nil {
			next = m.withError("refreshing sessions failed: " + err.Error())
		}
		m = next
		m.list = m.list.startFilter()
		return m, cmd
	case "e":
		sess, ok := m.list.selected()
		if !ok {
			return m, nil
		}
		return m.startRename(sess.UUID, sess.EffectiveTitle())
	case "r", "R":
		sess, ok := m.list.selected()
		if !ok {
			return m, nil
		}
		return m.requestAction(actionFor(msg.String()), sess.UUID)
	case listChildrenKey, "S":
		return m.toggleChildren(msg.String())
	case "enter":
		sess, ok := m.list.selected()
		if !ok {
			return m, nil
		}
		loaded, err := m.openSession(sess.UUID, modeList, nil)
		if err != nil {
			return m.withError(err.Error()), nil
		}
		return loaded, nil
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// Publish both the new mode and its return mode only after the new read succeeds.
func (m Model) toggleChildren(key string) (tea.Model, tea.Cmd) {
	rootID := m.list.selectedRootUUID()
	candidate := m
	opts := &candidate.list.listOptions
	switch {
	case key == listChildrenKey:
		opts.IncludeChildren = !opts.IncludeChildren
		opts.ChildrenOnly = false
	case opts.ChildrenOnly:
		opts.ChildrenOnly = false
		opts.IncludeChildren = candidate.list.returnToAll
	default:
		candidate.list.returnToAll = opts.IncludeChildren
		opts.ChildrenOnly, opts.IncludeChildren = true, false
	}
	next, cmd, err := candidate.reloadSessions()
	if err != nil {
		return m.withError("refreshing sessions failed: " + err.Error()), nil
	}
	if rootID != "" {
		next.list = next.list.selectSession(rootID)
	}
	return next, cmd
}

// updateListFilter handles keys while the list's session-filter input is active.
// esc clears the filter (restoring all sessions); enter applies it and returns to
// navigation; arrow keys move the (filtered) selection; any other key edits the
// input (including "e" — the rename binding applies in navigation state only) and
// re-filters on a value change.
func (m Model) updateListFilter(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.list = m.list.stopFilter()
		return m.applySessionFilter("")
	case "enter":
		m.list = m.list.stopFilter()
		return m.applySessionFilter(m.list.filterValue())
	case "up", "down", "ctrl+p", "ctrl+n":
		// Let the highlight move through the filtered results without leaving the
		// input, mirroring the search panel's feel.
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}
	before := m.list.filterValue()
	var cmd tea.Cmd
	m.list, cmd = m.list.updateFilterInput(msg)
	if m.list.filterValue() != before {
		var draw tea.Cmd
		m.list, draw = m.list.redraw()
		return m, tea.Batch(cmd, draw)
	}
	return m, cmd
}

// applySessionFilter narrows the list's cached snapshot to the sessions
// matching needle across effective title, effective project, and UUID
// (filterSessions — the same Unicode-folding matcher as `vault list --name`).
// Purely in memory: the snapshot is refreshed by reloadSessions when the
// filter opens and after a rename, not per keystroke.
func (m Model) applySessionFilter(needle string) (tea.Model, tea.Cmd) {
	m = m.clearStatus()
	m.list.applied = needle
	return m.acceptSessions(m.list.all)
}

// reloadSessions re-reads the session list from the store into the list's
// snapshot and reapplies the active filter. It is the only path that refreshes
// the snapshot, called at the three moments it must be authoritative: when the
// filter opens, after a rename, and when the children toggle flips. The read
// honors the list's current children setting (listModel.listOptions). On error
// the current items are left in place and the error is returned for the caller
// to surface.
func (m Model) reloadSessions() (Model, tea.Cmd, error) {
	sessions, err := m.store.ListSessions(m.ctx, m.list.listOptions)
	if err != nil {
		return m, nil, err
	}
	m.deleteNeedsReload = false
	m, cmd := m.acceptSessions(sessions)
	return m, cmd, nil
}

func (m Model) acceptSessions(sessions []vault.Session) (Model, tea.Cmd) {
	before := len(m.list.marks)
	var cmd tea.Cmd
	m.list, cmd = m.list.setSessions(sessions)
	if notice := withDroppedMarks("", before-len(m.list.marks)); notice != "" {
		m = m.withStatus(notice)
	}
	return m, cmd
}

// startRename opens the rename editor over the current body, prefilled with the
// target session's effective title so the user edits rather than retypes it.
// Submitting an emptied input writes a clear tombstone (see updateRename).
func (m Model) startRename(uuid, effectiveTitle string) (tea.Model, tea.Cmd) {
	m.editTarget = editTitle
	m.renameInput.CharLimit = 256
	return m.startEditor(uuid, effectiveTitle)
}

// startProjectEdit re-reads the selected session, since cached results cannot
// establish whether an effective project is an override or an imported path.
// The root routes ctrl+g here even while the list finder is focused.
func (m Model) startProjectEdit() (tea.Model, tea.Cmd) {
	var uuid string
	switch m.mode {
	case modeList:
		if sess, ok := m.list.selected(); ok {
			uuid = sess.UUID
		}
	case modeSearch:
		if hit, ok := m.search.selected(); ok {
			uuid = hit.SessionUUID
		}
	case modeView:
		if m.viewer.ready {
			uuid = m.viewer.sess.UUID
		}
	}
	if uuid == "" {
		return m, nil
	}
	sess, err := getSession(m.ctx, m.store, uuid)
	if err != nil {
		return m.withError("opening project editor: " + err.Error()), nil
	}
	if sess == nil {
		return m.withError("opening project editor: store returned no session"), nil
	}
	value := ""
	if sess.ProjectOverride != nil && sess.ProjectOverride.CustomProject != nil {
		value = *sess.ProjectOverride.CustomProject
	}
	m.editTarget = editProject
	m.originalPath = sess.ProjectPath
	// The store validates after trimming/redaction. An input-widget limit would
	// silently discard text before that normalization can accept or reject it.
	m.renameInput.CharLimit = 0
	return m.startEditor(sess.UUID, value)
}

func (m Model) startEditor(uuid, value string) (tea.Model, tea.Cmd) {
	m.renaming = true
	m.renameUUID = uuid
	m.renameInput.SetValue(value)
	m.renameInput.CursorEnd()
	m.renameInput.Focus()
	return m.layoutSubmodels(), nil
}

// closeRename tears down the editor state (cancel and success paths; an error
// keeps the editor open instead) and reclaims the reserved row.
func (m Model) closeRename() Model {
	m.renaming = false
	m.renamePending = false
	m.renameUUID = ""
	m.editTarget = 0
	m.originalPath = ""
	m.renameInput.Blur()
	return m.layoutSubmodels()
}

// updateRename handles keys while the rename editor is open. While a write is
// pending every key is consumed and ignored: Enter must not double-submit, and
// Esc must not close the editor mid-flight — an error result has to find the
// editor open with its text intact. The write is a local SQLite upsert, so the
// pending window is short; ctrl+c (handled before this routing) still quits.
func (m Model) updateRename(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.renamePending {
		return m, nil
	}
	switch msg.String() {
	case "esc":
		return m.closeRename(), nil
	case "enter":
		var opts vault.RenameOptions
		if v := m.renameInput.Value(); strings.TrimSpace(v) == "" {
			opts.Clear = true
		} else {
			// The raw value is passed through: NormalizeSessionName (trim, secret
			// redaction, validation) or NormalizeSessionProject is owned by
			// the store, shared with the CLI.
			opts.Name = v
		}
		m.renamePending = true
		return m, m.runRename(m.renameUUID, opts)
	}
	var cmd tea.Cmd
	m.renameInput, cmd = m.renameInput.Update(msg)
	return m, cmd
}

// runRename executes the store write off the Update goroutine (the same
// bubbletea command convention as searchModel.runSearch). uuid is the full
// session ID the editor was opened for, so the write resolves it exactly: a
// session deleted meanwhile is reported missing rather than falling back to a
// longer ID it prefixes.
func (m Model) runRename(uuid string, opts vault.RenameOptions) tea.Cmd {
	store, ctx, target := m.store, m.ctx, m.editTarget
	return func() tea.Msg {
		var sess *vault.Session
		var err error
		if target == editProject {
			sess, err = store.SetSessionProject(ctx, uuid, vault.ProjectOptions{Name: opts.Name, Clear: opts.Clear, ExactID: true})
		} else {
			opts.ExactID = true
			sess, err = store.RenameSession(ctx, uuid, opts)
		}
		return renameResultMsg{target: target, sess: sess, cleared: opts.Clear, err: err}
	}
}

// handleRenameResult closes the editor and refreshes presentation state on
// success, or keeps the editor open (text intact) with an error status on
// failure. Refresh is authoritative, not a local mutation (design §TUI
// Interaction), and covers every cached surface so a rename is immediately
// reflected everywhere (Success Criterion 1): the list re-queries and reapplies
// its active filter (the renamed item may legitimately disappear from a
// non-matching filter), an active search query reruns in the background, and an
// open viewer refreshes its session metadata without reparsing the transcript.
func (m Model) handleRenameResult(msg renameResultMsg) (tea.Model, tea.Cmd) {
	m.renamePending = false
	operation := "rename"
	if msg.target == editProject {
		operation = "project"
	}
	if msg.err != nil {
		return m.withError(operation + " error: " + msg.err.Error()), nil
	}
	if msg.sess == nil {
		// The store contract is session-or-error; a nil session without an error
		// is a store bug. Fail loud in the status line rather than panic inside
		// Update, and keep the editor open so the user can retry or cancel.
		return m.withError(operation + " error: store returned no session"), nil
	}
	m = m.closeRename()

	title := msg.sess.EffectiveTitle()
	status := fmt.Sprintf("renamed %s to %q", shortID(msg.sess.UUID), title)
	if msg.cleared {
		status = fmt.Sprintf("cleared custom name for %s — title is now %q", shortID(msg.sess.UUID), title)
	}

	if msg.target == editProject {
		status = fmt.Sprintf("project for %s saved as %q", shortID(msg.sess.UUID), msg.sess.EffectiveProject())
		if msg.cleared {
			status = fmt.Sprintf("cleared custom project for %s — project is now %q", shortID(msg.sess.UUID), msg.sess.EffectiveProject())
		}
	}

	// The viewer needs only the returned session, so refresh it before the list
	// re-read: a failing re-read must not leave a committed rename stale in the
	// header the user is looking at.
	m.viewer = m.viewer.setSessionMeta(*msg.sess)

	// Invalidate old results even when the independent list refresh fails.
	var searchCmd tea.Cmd
	m.search, searchCmd = m.search.refresh("saved, refresh failed")
	before := len(m.list.marks)
	m, listCmd, err := m.reloadSessions()
	if err != nil {
		prefix := "rename succeeded, but refreshing sessions failed: "
		if msg.target == editProject {
			prefix = "project saved, refresh failed: "
		}
		return m.withError(prefix + err.Error()), searchCmd
	}
	m.list = m.list.selectSession(msg.sess.UUID)

	return m.withStatus(withDroppedMarks(status, before-len(m.list.marks))), tea.Batch(listCmd, searchCmd)
}

// requestAction records a deferred restore/resume intent for the given session
// and quits so the CLI can perform it with a restored terminal. A blank uuid (no
// selection) is a no-op.
func (m Model) requestAction(kind ActionKind, uuid string) (tea.Model, tea.Cmd) {
	if uuid == "" {
		return m, nil
	}
	m.action = Action{Kind: kind, SessionUUID: uuid}
	m.viewer = m.viewer.invalidateFind()
	m.quitting = true
	return m, tea.Quit
}

// actionFor maps the r/R keys to their action kind (r = restore, R = resume).
func actionFor(k string) ActionKind {
	if k == "R" {
		return ActionResume
	}
	return ActionRestore
}

func (m Model) updateView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// The app owns the destructive/exec and clipboard keys (the viewer binds none
	// of them) so they reach the action/clipboard machinery rather than the
	// scrolling viewport. They act on the open session / visible message.
	switch msg.String() {
	case "v":
		return m.startViewerRaw()
	case "r", "R":
		return m.requestAction(actionFor(msg.String()), m.viewer.sess.UUID)
	case "e":
		// Renames the session owning the viewer, even from a subagent/inline
		// detail view — a detail is still part of the same archived session.
		return m.startRename(m.viewer.sess.UUID, m.viewer.sess.EffectiveTitle())
	case "s":
		m.prefs.system = !m.prefs.system
		m.viewer = m.viewer.setPrefs(m.prefs)
		return m, nil
	case "t":
		m.prefs.tools = m.prefs.tools.next()
		m.viewer = m.viewer.setPrefs(m.prefs)
		return m, nil
	case "d":
		m.prefs.hideEdits = !m.prefs.hideEdits
		m.viewer = m.viewer.setPrefs(m.prefs)
		return m, nil
	case "p":
		m.prefs.hideProgress = !m.prefs.hideProgress
		m.viewer = m.viewer.setPrefs(m.prefs)
		return m, nil
	case "T":
		m.prefs.hideTimes = !m.prefs.hideTimes
		m.viewer = m.viewer.setPrefs(m.prefs)
		return m, nil
	case "m":
		m.prefs.plainText = !m.prefs.plainText
		m.viewer = m.viewer.setPrefs(m.prefs)
		return m, nil
	case "c":
		// The view is empty once quitting, whatever the viewer would paint.
		if m.quitting || !m.viewer.showsTranscript() {
			return m.withStatus("no transcript row is visible to copy"), nil
		}
		if open, ok := m.viewer.groupOnTop(); ok {
			hint := "]/[ and enter expand it"
			if open {
				hint = "its rows are below it"
			}
			return m.withStatus("a tool group has no text to copy · " + hint), nil
		}
		text, ok := m.viewer.copyText()
		if !ok {
			return m.withStatus("nothing to copy"), nil
		}
		return m.requestCopy(text)
	}

	var (
		cmd    tea.Cmd
		action viewerAction
	)
	m.viewer, cmd, action = m.viewer.Update(msg)
	switch action.kind {
	case viewerActionBack:
		return m.popViewer(), cmd
	case viewerActionOpenChild:
		return m.openChild(action.childUUID), cmd
	}
	return m, cmd
}

// openChild is the root-routed half of opening a Codex child session from its
// parent's launch marker (design § TUI): the viewer emitted the child's uuid
// (viewerModel.openFocusedMarker), and the root Model — the only holder of the
// store and the context — loads it. The current viewer is pushed onto
// viewerStack so esc/q returns to the parent exactly where it was (popViewer),
// and the mode stays modeView with prevMode untouched, so the eventual exit
// from the whole chain still lands where the parent was opened from.
//
// A child that is not archived (the parent was imported but the child rollout
// was not — it may never have been written to disk, or was imported on another
// machine) is a transient status line, not an error dialog: the viewer stays
// on the parent and nothing is pushed. Any other store failure is reported in
// the error style, likewise without mutating the viewer.
func (m Model) openChild(uuid string) Model {
	sess, err := getSession(m.ctx, m.store, uuid)
	if errors.Is(err, vault.ErrSessionNotFound) {
		return m.withStatus(fmt.Sprintf("child session %s not archived", shortID(uuid)))
	}
	if err != nil {
		return m.withError(fmt.Sprintf("opening child session %s: %v", shortID(uuid), err))
	}
	files, err := m.store.GetFiles(m.ctx, sess.UUID)
	if err != nil {
		return m.withError(fmt.Sprintf("loading child session files: %v", err))
	}
	m = m.suspendViewer()
	m.viewerStack = append(m.viewerStack[:len(m.viewerStack):len(m.viewerStack)], viewerFrame{viewer: m.viewer})
	m.viewer = m.viewer.loadSession(*sess, files)
	m = m.assignFindEpoch()
	return m
}

// popViewer handles the viewer's back action: with a suspended parent on
// viewerStack it restores that frame; with an empty stack it leaves the viewer
// for prevMode exactly as before child sessions existed, so opens from list and
// search are unchanged.
//
// Retire the departing controller before restoring a detached parent. Resume
// preserves the exact offset at the same width and the logical reading anchor
// after rewrapping, independently of the committed occurrence selection.
func (m Model) popViewer() Model {
	m.viewer = m.viewer.resetFind()
	m.findEpoch = max(m.findEpoch, m.viewer.find.epoch)
	if n := len(m.viewerStack); n > 0 {
		frame := m.viewerStack[n-1]
		m.viewerStack = append([]viewerFrame(nil), m.viewerStack[:n-1]...)
		m.viewer = frame.viewer
		return m.resumeViewer()
	}
	// Leaving the chain releases its corpus, projections and local return stack.
	m.viewer = newViewerModel(m.styles, m.width, m.bodyHeight())
	m.viewer.prefs = m.prefs
	m.mode = m.prevMode
	return m
}

func (m Model) suspendViewer() Model {
	// Local detail opens also issue epochs. Retain that high-water mark before
	// replacing the viewer so a resumed parent cannot collide with a child job.
	m.findEpoch = max(m.findEpoch, m.viewer.findEpoch, m.viewer.find.epoch)
	m.viewer = m.viewer.suspendFind()
	return m
}

func (m Model) resumeViewer() Model {
	m = m.assignFindEpoch()
	saved := m.viewer.viewerTargetFrame
	selectedRow := -1
	sizeChanged := m.viewer.width != m.width || m.viewer.height != m.bodyHeight()
	m.viewer.width, m.viewer.height = m.width, m.bodyHeight()
	// A parent suspended before a preference changed still holds the old one.
	m.viewer.prefs = m.prefs
	// A resize may have updated desired dimensions before its rows applied.
	if sizeChanged || saved.wrapWidth != m.viewer.contentWidth() {
		f := saved.find.view
		if f.plain && f.projection != nil && f.selected >= 0 && f.selected < len(f.hits) {
			row := f.projection.rowForHit(f.hits[f.selected])
			visible := row >= saved.vp.YOffset && row < saved.vp.YOffset+saved.vp.Height
			rewrapped := saved.wrapWidth != m.viewer.contentWidth()
			shrankPast := row >= saved.vp.YOffset+m.viewer.viewportHeight()
			// Follow a visible selection only when the saved offset would lose
			// it. Otherwise, and if the reader had scrolled away, keep their
			// reading offset.
			if visible && (rewrapped || shrankPast) {
				saved.anchor = f.corpus.position(f.hits[f.selected])
				selectedRow = row
			}
		}
	}
	m.viewer = m.viewer.restoreTarget(saved)
	if selectedRow >= 0 && saved.wrapWidth == m.viewer.contentWidth() {
		// Clamp using the resumed height, not the larger suspended viewport.
		m.viewer.vp.SetYOffset(selectedRow)
	}
	return m
}

func (m Model) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		// Search is entered from the list or the CLI. prevMode belongs to the
		// viewer and becomes modeSearch after opening a hit.
		m.mode = modeList
		return m, nil
	case "ctrl+e":
		// ctrl+e, not bare e: the search query input is always focused, so a
		// printable rename key would make that letter untypeable in queries
		// (design.md §TUI Interaction). This shadows textinput's default ctrl+e
		// line-end binding; `end` still moves the cursor to the end.
		r, ok := m.search.selected()
		if !ok {
			return m, nil
		}
		return m.startRename(r.SessionUUID, r.Title)
	case "enter":
		r, ok := m.search.selected()
		if !ok {
			return m, nil
		}
		loaded, err := m.openSession(r.SessionUUID, modeSearch, &searchJump{subagent: r.SubagentID, line: r.LineIndex})
		if err != nil {
			return m.withError(err.Error()), nil
		}
		return loaded, nil
	}
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	return m, cmd
}

// errSessionGone reports that a session the TUI selected by its full ID no
// longer exists. It wraps vault.ErrSessionNotFound so callers that treat a
// missing session specially (openChild) keep doing so.
var errSessionGone = fmt.Errorf("the selected session no longer exists: %w", vault.ErrSessionNotFound)

// getSession loads the session whose ID is exactly uuid. Every TUI lookup
// holds a full ID from the list, a search hit or a launch marker. The store
// resolves an exact ID first and otherwise falls back to a prefix, so a
// different returned ID means the selected session is gone (deleted elsewhere)
// and only a longer ID it prefixes remains: report it missing rather than show
// or edit that other session.
func getSession(ctx context.Context, store dataStore, uuid string) (*vault.Session, error) {
	sess, err := store.GetSession(ctx, uuid)
	if err != nil {
		return nil, err
	}
	if sess != nil && sess.UUID != uuid {
		return nil, errSessionGone
	}
	return sess, nil
}

// searchJump is the place a global search result names inside its session: a
// sidecar, or the main transcript when subagent is empty, and a source line.
// An ordinary opening has none, which is what tells it from a result on line
// zero.
type searchJump struct {
	subagent string
	line     int
}

// openSession loads the session with exactly this full ID (from the list or a
// search hit) into the viewer and switches to view mode. After loading it
// follows jump so a search hit lands on its match; pass nil to open at the
// top. returnTo is the mode the viewer's back key returns to. Value receiver
// returning the model (the bubbletea value-model convention — consistent with
// Update/View); on error the model is returned unchanged (mutations happen
// only after both lookups succeed).
func (m Model) openSession(sessionID string, returnTo mode, jump *searchJump) (Model, error) {
	sess, err := getSession(m.ctx, m.store, sessionID)
	if err != nil {
		return m, fmt.Errorf("opening session %s: %w", sessionID, err)
	}
	return m.showSession(sess, returnTo, jump)
}

// showSession loads an already resolved session's files into the viewer and
// switches to view mode (see openSession).
func (m Model) showSession(sess *vault.Session, returnTo mode, jump *searchJump) (Model, error) {
	files, err := m.store.GetFiles(m.ctx, sess.UUID)
	if err != nil {
		return m, fmt.Errorf("loading session files: %w", err)
	}
	m.viewer = m.viewer.loadSession(*sess, files)
	m = m.assignFindEpoch()
	if jump != nil {
		m.viewer = m.viewer.jumpTo(jump.subagent, jump.line)
	}
	// A fresh open from list or search starts a new chain: any parents suspended
	// by a previous child drill-down must not resurface behind this session.
	m.viewerStack = nil
	m.prevMode = returnTo
	m.mode = modeView
	return m, nil
}

func (m Model) assignFindEpoch() Model {
	m.findEpoch = max(m.findEpoch, m.viewer.findEpoch, m.viewer.find.epoch) + 1
	m.viewer.find.epoch, m.viewer.find.ctx = m.findEpoch, m.ctx
	return m
}

func (m Model) View() string {
	if m.quitting {
		return ""
	}
	var body string
	switch m.mode {
	case modeDelete:
		body = m.deletion.view()
	case modeRaw:
		body = m.raw.View()
	case modeView:
		body = m.viewer.View()
	case modeSearch:
		body = m.search.View()
	default:
		body = m.list.View()
	}
	rows := []string{body}
	if m.renaming {
		if m.editTarget == editProject {
			rows = append(rows, fitRow(m.styles.Help.Render("original path: "+oneLine(m.originalPath)), m.width))
		}
		rows = append(rows, m.renameLine())
	}
	if m.status != "" && (m.height > 1 || m.deleteReportTag != "") {
		// Status otherwise occupies one reserved row; bound display cells as well as runes
		// so wide Unicode labels cannot wrap after a successful metadata edit.
		style := m.styles.StatusBar
		if m.statusErr {
			style = m.styles.ErrorMsg
		}
		line := fitRow(style.Render(truncate(oneLine(m.status), max(1, m.width))), m.width)
		if m.deleteReportTag != "" {
			// A clipped status still needs the full report on exit.
			if strings.Contains(ansi.Strip(line), oneLine(m.status)) {
				line = m.deleteReportTag + line
			}
			if m.height <= 1 {
				return line
			}
		}
		rows = append(rows, line)
	}
	return strings.Join(rows, "\n")
}

// editorHint keeps the shared editor help within the available row.
func (m Model) editorHint() string {
	// Keep a usable value area in a narrow project editor; the full prompt and
	// help return when the terminal grows. The input itself is never truncated.
	if m.editTarget == editProject && m.width > 0 && m.width < utf8.RuneCountInString(projectPrompt)+utf8.RuneCountInString(renameHint)+8 {
		return ""
	}
	if m.renamePending {
		return renameSavingHint
	}
	return renameHint
}

// renameLine renders the shared editor above any validation-error status row.
func (m Model) renameLine() string {
	line := m.renameInput.View()
	if hint := m.editorHint(); hint != "" {
		line += "  " + m.styles.Help.Render(hint)
	}
	return fitRow(line, m.width)
}
