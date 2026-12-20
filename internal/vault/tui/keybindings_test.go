package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// twoProjectApp builds a list-mode app over two sessions in distinct projects so
// the project filter has something to narrow.
func twoProjectApp(t *testing.T) (Model, *stubStore) {
	t.Helper()
	st := &stubStore{
		sessions: []vault.Session{
			{UUID: "aaaa1111", Title: "alpha work", ProjectPath: "/home/u/alpha"},
			{UUID: "bbbb2222", Title: "beta work", ProjectPath: "/home/u/beta"},
		},
		files: map[string][]vault.File{},
	}
	m, err := newModel(context.Background(), st, Options{})
	require.NoError(t, err)
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return tm.(Model), st
}

func typeRunes(t *testing.T, m Model, s string) Model {
	t.Helper()
	for _, r := range s {
		next, _ := m.Update(keyMsg(string(r)))
		m = next.(Model)
	}
	return m
}

func TestApp_FilterNarrowsByProject(t *testing.T) {
	m, st := twoProjectApp(t)
	require.Len(t, m.list.list.Items(), 2)

	// f opens the session-filter input.
	next, _ := m.Update(keyMsg("f"))
	m = next.(Model)
	require.True(t, m.list.filtering)

	// Opening the filter refreshed the snapshot once (an unfiltered read); typing
	// narrows that snapshot in memory without another store round-trip.
	calls := st.listCalls
	m = typeRunes(t, m, "alph")
	assert.Equal(t, "alph", m.list.filterValue())
	assert.Equal(t, calls, st.listCalls, "keystrokes filter the cached snapshot, not the store")
	assert.Equal(t, vault.ListOptions{}, st.lastListOpts,
		"the snapshot is an unfiltered read; matching happens in the TUI (ContainsFold across title/project/uuid)")
	require.Len(t, m.list.list.Items(), 1, "only the alpha session survives the filter")
	sel, ok := m.list.selected()
	require.True(t, ok)
	assert.Equal(t, "aaaa1111", sel.UUID)

	// enter applies the filter and returns to navigation (items stay narrowed).
	next, _ = m.Update(keyMsg("enter"))
	m = next.(Model)
	assert.False(t, m.list.filtering)
	assert.Len(t, m.list.list.Items(), 1)
	assert.Equal(t, "alph", m.list.applied)
}

func TestApp_FilterMatchesTitleUUIDAndFoldsCase(t *testing.T) {
	st := &stubStore{
		sessions: []vault.Session{
			{UUID: "aaaa1111", Title: "Café planning", ProjectPath: "/home/u/alpha"},
			{UUID: "bbbb2222", Title: "beta work", ProjectPath: "/home/u/beta"},
		},
		files: map[string][]vault.File{},
	}
	custom := "Rename Review"
	st.sessions[1].Name = &vault.SessionName{CustomTitle: &custom, RenamedAtNS: 1, MachineID: "stub"}

	m, err := newModel(context.Background(), st, Options{})
	require.NoError(t, err)
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = tm.(Model)

	// Unicode case folding over the effective title (non-ASCII, mixed case).
	next, _ := m.Update(keyMsg("f"))
	m = next.(Model)
	m = typeRunes(t, m, "café")
	require.Len(t, m.list.list.Items(), 1)
	sel, ok := m.list.selected()
	require.True(t, ok)
	assert.Equal(t, "aaaa1111", sel.UUID)

	// The custom name (effective title), not the imported title, is matched.
	next, _ = m.Update(keyMsg("esc"))
	m = next.(Model)
	next, _ = m.Update(keyMsg("f"))
	m = next.(Model)
	m = typeRunes(t, m, "rename rev")
	require.Len(t, m.list.list.Items(), 1)
	sel, ok = m.list.selected()
	require.True(t, ok)
	assert.Equal(t, "bbbb2222", sel.UUID)

	// UUID substrings match too.
	next, _ = m.Update(keyMsg("esc"))
	m = next.(Model)
	next, _ = m.Update(keyMsg("f"))
	m = next.(Model)
	m = typeRunes(t, m, "AAAA11")
	require.Len(t, m.list.list.Items(), 1)
	sel, ok = m.list.selected()
	require.True(t, ok)
	assert.Equal(t, "aaaa1111", sel.UUID)
}

func TestApp_FilterOpenSnapshotsVault(t *testing.T) {
	m, st := twoProjectApp(t)
	calls := st.listCalls

	// f refreshes the snapshot exactly once.
	next, _ := m.Update(keyMsg("f"))
	m = next.(Model)
	require.Equal(t, calls+1, st.listCalls)

	// A session archived after the filter opened is not in the snapshot, and
	// typing does not go back to the store to find it.
	st.sessions = append(st.sessions, vault.Session{UUID: "cccc3333", Title: "gamma work", ProjectPath: "/home/u/gamma"})
	m = typeRunes(t, m, "gamma")
	assert.Empty(t, m.list.list.Items(), "keystrokes filter the snapshot taken when the filter opened")
	assert.Equal(t, calls+1, st.listCalls)

	// Reopening the filter takes a fresh snapshot that includes it.
	next, _ = m.Update(keyMsg("esc"))
	m = next.(Model)
	next, _ = m.Update(keyMsg("f"))
	m = next.(Model)
	require.Equal(t, calls+2, st.listCalls)
	m = typeRunes(t, m, "gamma")
	require.Len(t, m.list.list.Items(), 1)
	sel, ok := m.list.selected()
	require.True(t, ok)
	assert.Equal(t, "cccc3333", sel.UUID)
}

func TestApp_FilterOpenReloadFailureKeepsItems(t *testing.T) {
	m, st := twoProjectApp(t)
	st.listErr = errors.New("db gone")

	// A failed refresh must not blank the browser: the filter still opens over
	// the existing snapshot and the failure is reported in the status line.
	next, _ := m.Update(keyMsg("f"))
	m = next.(Model)
	assert.True(t, m.list.filtering)
	assert.Len(t, m.list.list.Items(), 2)
	assert.True(t, m.statusErr)
	assert.Contains(t, m.status, "refreshing sessions failed: db gone")

	// Filtering keeps working over that snapshot.
	m = typeRunes(t, m, "alph")
	require.Len(t, m.list.list.Items(), 1)
	sel, ok := m.list.selected()
	require.True(t, ok)
	assert.Equal(t, "aaaa1111", sel.UUID)
}

func TestApp_FilterLineFitsTerminalWidth(t *testing.T) {
	m, _ := twoProjectApp(t)
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	m = tm.(Model)
	next, _ := m.Update(keyMsg("f"))
	m = next.(Model)

	// A needle wider than the terminal (custom names may be 120 runes) scrolls
	// under the cursor instead of pushing the hint and cursor off-screen.
	long := strings.Repeat("x", 120)
	m = typeRunes(t, m, long)
	require.Equal(t, long, m.list.filterValue())
	assert.LessOrEqual(t, displayWidth(firstLine(m.View())), 80)
	assert.Contains(t, m.View(), "esc clear", "the hint stays visible next to the scrolled input")

	// Resizes while the input is open re-bound it, with the cursor at the end
	// and parked mid-value.
	tm, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 40})
	m = tm.(Model)
	assert.LessOrEqual(t, displayWidth(firstLine(m.View())), 60)
	tm, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = tm.(Model)
	m.list.filter.SetCursor(70)
	tm, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 40})
	m = tm.(Model)
	assert.Equal(t, 70, m.list.filter.Position())
	assert.LessOrEqual(t, displayWidth(firstLine(m.View())), 60)
}

func TestApp_SearchInputFitsTerminalWidth(t *testing.T) {
	m, _ := newTestApp(t, Options{Mode: "search"})
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	m = tm.(Model)

	long := strings.Repeat("q", 120)
	m = typeRunes(t, m, long)
	require.Equal(t, long, m.search.input.Value())
	assert.LessOrEqual(t, displayWidth(firstLine(m.View())), 80,
		"a long query scrolls under the cursor instead of running past the terminal edge")

	tm, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = tm.(Model)
	m.search.input.SetCursor(70)
	tm, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 40})
	m = tm.(Model)
	assert.Equal(t, 70, m.search.input.Position())
	assert.LessOrEqual(t, displayWidth(firstLine(m.View())), 60,
		"a mid-value cursor's window is re-bounded on resize")
}

func TestApp_FilterEscClearsAndRestoresAll(t *testing.T) {
	m, _ := twoProjectApp(t)

	next, _ := m.Update(keyMsg("f"))
	m = next.(Model)
	m = typeRunes(t, m, "alpha")
	require.Len(t, m.list.list.Items(), 1)

	// esc clears the filter: all sessions return and the input closes.
	next, _ = m.Update(keyMsg("esc"))
	m = next.(Model)
	assert.False(t, m.list.filtering)
	assert.Equal(t, "", m.list.applied)
	assert.Len(t, m.list.list.Items(), 2)
}

func TestApp_FilterViewShowsInput(t *testing.T) {
	m, _ := twoProjectApp(t)
	next, _ := m.Update(keyMsg("f"))
	m = next.(Model)
	out := m.View()
	assert.Contains(t, out, "filter:", "the filter prompt is visible while filtering")
	assert.Contains(t, out, "esc clear")
}

func TestApp_ListRestoreIntent(t *testing.T) {
	m, _ := newTestApp(t, Options{}) // list mode, one sample session selected
	next, cmd := m.Update(keyMsg("r"))
	m = next.(Model)

	require.NotNil(t, cmd)
	assert.Equal(t, tea.Quit(), cmd(), "r quits so the CLI restores with a restored terminal")
	assert.True(t, m.quitting)
	assert.Equal(t, ActionRestore, m.action.Kind)
	assert.Equal(t, "abcdef0123456789", m.action.SessionUUID)
}

func TestApp_ListResumeIntent(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	next, cmd := m.Update(keyMsg("R"))
	m = next.(Model)

	require.NotNil(t, cmd)
	assert.Equal(t, tea.Quit(), cmd())
	assert.Equal(t, ActionResume, m.action.Kind)
	assert.Equal(t, "abcdef0123456789", m.action.SessionUUID)
}

func TestApp_ViewRestoreResumeIntentUsesOpenSession(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	next, _ := m.Update(keyMsg("enter")) // open the session in the viewer
	m = next.(Model)
	require.Equal(t, modeView, m.mode)

	next, cmd := m.Update(keyMsg("R"))
	m = next.(Model)
	require.NotNil(t, cmd)
	assert.Equal(t, tea.Quit(), cmd())
	assert.Equal(t, ActionResume, m.action.Kind)
	assert.Equal(t, "abcdef0123456789", m.action.SessionUUID, "the viewer's open session is the target")
}

func TestApp_RestoreNoopWhenListEmpty(t *testing.T) {
	st := &stubStore{sessions: nil, files: map[string][]vault.File{}}
	m, err := newModel(context.Background(), st, Options{})
	require.NoError(t, err)
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = tm.(Model)

	next, cmd := m.Update(keyMsg("r"))
	m = next.(Model)
	assert.Nil(t, cmd, "no selection → no quit")
	assert.False(t, m.quitting)
	assert.Equal(t, ActionNone, m.action.Kind)
}

func TestApp_CopyEmitsOSC52AndConfirms(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	next, _ := m.Update(keyMsg("enter")) // open the viewer at the top message
	m = next.(Model)
	require.Equal(t, modeView, m.mode)

	var buf bytes.Buffer
	m.clipOut = &buf

	next, cmd := m.Update(keyMsg("c"))
	m = next.(Model)
	require.NotNil(t, cmd)
	assert.Contains(t, m.status, "copy requested", "OSC-52 delivery cannot be verified")

	cmd() // execute the clipboard command
	out := buf.String()
	require.True(t, strings.HasPrefix(out, "\x1b]52;c;"), "writes the OSC-52 set-clipboard escape")
	require.True(t, strings.HasSuffix(out, "\x07"))

	b64 := strings.TrimSuffix(strings.TrimPrefix(out, "\x1b]52;c;"), "\x07")
	dec, err := base64.StdEncoding.DecodeString(b64)
	require.NoError(t, err)
	assert.Equal(t, "first question about timeouts", string(dec),
		"the copied payload is the message at the top of the viewport")
}

func TestOSC52Sequence(t *testing.T) {
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("hello")) + "\x07"
	assert.Equal(t, want, osc52Sequence("hello"))
}

func TestCopySkipsRedirectedStderr(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	require.NoError(t, err)
	defer f.Close()
	m, _ := newTestApp(t, Options{})
	m = press(t, m, "enter")
	m.clipOut = f
	next, cmd := m.Update(keyMsg("c"))
	runCmds(cmd)
	info, err := f.Stat()
	require.NoError(t, err)
	require.Zero(t, info.Size(), "redirected stderr must never receive the clipboard payload")
	require.Contains(t, next.(Model).status, "terminal")
}

func TestClipboardWriteFailure(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	m = press(t, m, "enter")
	m.clipOut = frameWriterFunc(func([]byte) (int, error) { return 0, errors.New("failed") })
	next, cmd := m.Update(keyMsg("c"))
	msgs := runCmds(cmd)
	require.Len(t, msgs, 1)
	next, _ = next.Update(msgs[0])
	require.Equal(t, "clipboard write failed", next.(Model).status)
}

func TestClipboardFailureCannotReplaceNewerStatus(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	m = press(t, m, "enter")
	m.clipOut = frameWriterFunc(func([]byte) (int, error) { return 0, nil })
	first, cmd := m.Update(keyMsg("c"))
	failure := cmd()
	require.NotNil(t, failure)

	m = first.(Model)
	m.clipOut = &bytes.Buffer{}
	second, cmd := m.Update(keyMsg("c"))
	require.Empty(t, runCmds(cmd))
	after, _ := second.Update(failure)
	require.Equal(t, second.(Model).status, after.(Model).status)
	require.False(t, after.(Model).statusErr)
}

func TestClipboardFailureSurvivesOtherKeys(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	m = press(t, m, "enter")
	m.clipOut = frameWriterFunc(func([]byte) (int, error) { return 0, errors.New("failed") })
	next, cmd := m.Update(keyMsg("c"))
	failure := cmd()
	require.NotNil(t, failure)

	scrolled := press(t, next.(Model), "j")
	require.Empty(t, scrolled.status)
	after, _ := scrolled.Update(failure)
	require.Equal(t, "clipboard write failed", after.(Model).status)

	back := press(t, next.(Model), "q")
	require.Equal(t, modeList, back.mode)
	after, _ = back.Update(failure)
	require.Equal(t, "clipboard write failed", after.(Model).status)
}

func TestViewer_CurrentMessage(t *testing.T) {
	v := loadedViewer(t)
	msg, ok := v.currentMessage()
	require.True(t, ok)
	assert.Equal(t, vault.RoleUser, msg.Role, "top of viewport is the first (user) message")

	// An unloaded viewer has no current message.
	_, ok = newViewerModel(DefaultStyles(), 80, 24).currentMessage()
	assert.False(t, ok)
}

func TestApp_CopyStatusClearsOnNextKey(t *testing.T) {
	m, _ := newTestApp(t, Options{})
	next, _ := m.Update(keyMsg("enter"))
	m = next.(Model)
	var buf bytes.Buffer
	m.clipOut = &buf

	next, _ = m.Update(keyMsg("c"))
	m = next.(Model)
	require.Contains(t, m.status, "copy requested")

	// A subsequent navigation key clears the transient confirmation so it doesn't
	// linger and permanently consume a row.
	next, _ = m.Update(keyMsg("j"))
	m = next.(Model)
	assert.Equal(t, "", m.status, "the copy confirmation clears on the next keystroke")
}

func TestApp_StatusReservesRowNoOverflow(t *testing.T) {
	// A transcript taller than the viewport so the body alone fills the height.
	var lines []map[string]any
	for i := range 80 {
		lines = append(lines, assistantLine(fmt.Sprintf("m%d", i),
			[]map[string]any{textBlock(fmt.Sprintf("body line %d", i))}))
	}
	sess := vault.Session{UUID: "tall00000000", Title: "tall", RawJSONL: jsonlLines(t, lines...)}
	st := &stubStore{sessions: []vault.Session{sess}, files: map[string][]vault.File{}}
	m, err := newModel(context.Background(), st, Options{Mode: "view", SessionID: "tall00000000"})
	require.NoError(t, err)
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m = tm.(Model)
	require.Equal(t, modeView, m.mode)

	require.LessOrEqual(t, len(strings.Split(m.View(), "\n")), 20, "body alone fits the height")

	var buf bytes.Buffer
	m.clipOut = &buf
	next, _ := m.Update(keyMsg("c"))
	m = next.(Model)
	require.Contains(t, m.status, "copy requested")
	// The status row is reserved by shrinking the viewer (bodyHeight), not appended
	// on top — so the composed View never exceeds the terminal height.
	assert.LessOrEqual(t, len(strings.Split(m.View(), "\n")), 20,
		"status must not push the View past the terminal height")
}

func TestApp_CopyNothingToCopyWhenEmpty(t *testing.T) {
	// A session whose transcript parses to no messages → nothing to copy.
	st := &stubStore{
		sessions: []vault.Session{{UUID: "deadbeef00", RawJSONL: nil}},
		files:    map[string][]vault.File{"deadbeef00": nil},
	}
	m, err := newModel(context.Background(), st, Options{Mode: "view", SessionID: "deadbeef00"})
	require.NoError(t, err)
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = tm.(Model)
	require.Equal(t, modeView, m.mode)

	var buf bytes.Buffer
	m.clipOut = &buf
	next, cmd := m.Update(keyMsg("c"))
	m = next.(Model)
	assert.Nil(t, cmd, "no message → no clipboard write")
	assert.Equal(t, "nothing to copy", m.status)
	assert.Empty(t, buf.String())
}
