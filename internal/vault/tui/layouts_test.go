package tui

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/serpro69/capy/internal/vault"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// plainMode are the preferences of a reader that switched Markdown off.
var plainMode = readerPrefs{plainText: true}

// The renderer fills every row to its width with spaces that it styles one by
// one. They go, and nothing that shows does: a space a background paints, a
// tab, the text and the styles around it. A row is closed where it now ends.
func TestUnpaddedRows(t *testing.T) {
	const doc, pad = "\x1b[38;5;252m", "\x1b[38;5;252m \x1b[0m"
	for name, tc := range map[string]struct{ row, want string }{
		"styled padding":   {"  " + doc + "the width\x1b[0m" + doc + " given.\x1b[0m" + pad + pad + pad, "  " + doc + "the width\x1b[0m" + doc + " given.\x1b[0m"},
		"open span":        {doc + "wraps over" + pad + "\x1b[0m", doc + "wraps over\x1b[0m"},
		"painted suffix":   {"\x1b[38;5;228;48;5;63;1m Title \x1b[0m" + doc + pad + pad + "\x1b[0m", "\x1b[38;5;228;48;5;63;1m Title \x1b[0m"},
		"blank row":        {"  " + pad + pad, ""},
		"unstyled":         {"  • item one        ", "  • item one"},
		"tabs stay":        {"    \tx := 1\t   ", "    \tx := 1\t"},
		"code tokens":      {"\x1b[38;5;85m1\x1b[0m\x1b[38;5;251m " + pad + "\x1b[0m", "\x1b[38;5;85m1\x1b[0m"},
		"color parameters": {"\x1b[38;2;10;0;7mx\x1b[0m\x1b[38;2;10;0;7m \x1b[0m", "\x1b[38;2;10;0;7mx\x1b[0m"},
		"background":       {"x\x1b[48;2;0;0;0m \x1b[0m", "x\x1b[48;2;0;0;0m \x1b[0m"},
		"indexed black":    {"x\x1b[48;5;0m \x1b[0m", "x\x1b[48;5;0m \x1b[0m"},
		"underline":        {"x\x1b[4m \x1b[0m  ", "x\x1b[4m \x1b[0m"},
		"reverse":          {"\x1b[1;7m \x1b[0m", "\x1b[1;7m \x1b[0m"},
		"bright text":      {"x\x1b[97;1m \x1b[0m", "x"},
		"inner spaces":     {"a  b   ", "a  b"},
		"unreadable":       {"x \x1b[1", "x \x1b[1"},
		"empty":            {"", ""},
	} {
		assert.Equal(t, []string{tc.want}, unpadded([]string{tc.row}), name)
	}

	// A styled row has a sequence around every padding cell: reading them
	// allocates nothing.
	styled := "  " + doc + "text\x1b[0m" + strings.Repeat(pad, 60) + "\x1b[38;2;1;2;3;48;5;0;1m \x1b[0m"
	assert.Zero(t, testing.AllocsPerRun(20, func() { paddingStart(styled) }))

	// Rows without padding are returned as they are.
	clean := []string{"one", "", "\x1b[1mtwo\x1b[0m"}
	assert.True(t, sameRows(clean, unpadded(clean)))

	// Trimmed rows share none of the padded text: a row cut out of it would
	// keep all of it in memory.
	padded := strings.Repeat("text"+strings.Repeat(pad, 40)+"\n", 3)
	rows := unpadded(strings.Split(strings.TrimSuffix(padded, "\n"), "\n"))
	require.Equal(t, []string{"text", "text", "text"}, rows)
	from := uintptr(unsafe.Pointer(unsafe.StringData(padded)))
	for _, row := range rows {
		at := uintptr(unsafe.Pointer(unsafe.StringData(row)))
		assert.False(t, at >= from && at < from+uintptr(len(padded)), "a row still points into the padded text")
	}

	for source, want := range map[string]bool{
		"": false, "a\nb": false, "a \nb": true, "a\nb\t": true, "a\t\nb": true, "a \r\nb": true, " a\n\n b": false, "a\n \nb": true,
	} {
		assert.Equal(t, want, endsLineInSpace(source), "%q", source)
	}
}

// An element has one set of rows at a time. Hiding it keeps them, so showing
// it again lays nothing out, and they are a copy: the layout they were
// painted in is not kept with them. A marker and an element that was never
// shown keep nothing.
func TestLayoutKeepsHiddenRows(t *testing.T) {
	claude, _ := toolsSession(t)
	for _, sess := range []vault.Session{claude, codexToolsSession(t), progressSession(t)} {
		platform := sess.Platform.OrClaude()
		messages := vault.ParseTranscript(platform, sess.RawJSONL, nil)
		st := DefaultStyles()
		all := visibility{prefs: readerPrefs{system: true, tools: toolsFull}}
		none := visibility{prefs: readerPrefs{hideEdits: true, hideProgress: true}}
		full := renderTranscript(platform, messages, st, 60, all)
		hidden := full.refiltered(st, none)
		again := hidden.refiltered(st, all)

		kept := 0
		for i, e := range hidden.elements {
			own, shown := ownRows(full, e.key())
			switch {
			case !e.hidden || e.header:
				assert.Nil(t, e.kept, "%s: a painted element keeps nothing aside", platform)
			case isMarker(messages[e.message]):
				assert.Nil(t, e.kept, "%s: a marker is one row made on every layout", platform)
			default:
				require.True(t, shown, "%s: element %d was shown", platform, i)
				require.True(t, sameRows(own, e.kept), "%s: element %d keeps the rows it had", platform, i)
				assert.NotSame(t, &own[0], &e.kept[0], "%s: in a copy, not in the layout they were painted in", platform)
				kept++
			}
		}
		assert.Positive(t, kept, platform)
		// The second layout survives the layouts that keep the element hidden.
		later := hidden.refiltered(st, visibility{prefs: readerPrefs{hideEdits: true, hideProgress: true, hideTimes: true}}).refiltered(st, all)
		for _, shown := range []renderedTranscript{again, later} {
			for i, e := range shown.elements {
				if own, ok := ownRows(full, e.key()); ok && !e.hidden && !e.header && !isMarker(messages[e.message]) {
					assert.True(t, sameRows(own, shown.body(i)), "%s: element %d is not laid out again", platform, i)
				}
			}
			assert.Equal(t, full.rows, shown.rows, platform)
		}

		for _, e := range renderTranscript(platform, messages, st, 60, none).elements {
			assert.Nil(t, e.kept, "%s: what was never laid out has no rows", platform)
		}
	}
}

// The prose of a message is one document while no call is shown inside it.
// When a call splits it, the rows of that document are dropped and each
// fragment is laid out on its own. When the call is hidden again, the
// fragments go and the document is laid out again.
func TestLayoutDropsRowsOfReplacedProse(t *testing.T) {
	raw := jsonlLines(t,
		assistantLine("mixed", []map[string]any{textBlock("before the call"), bashUse("t1", "go test ./..."), textBlock("after the call")}),
		toolResultFor("t1", "ok"),
		assistantLine("tail", []map[string]any{textBlock("closing answer")}))
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, raw, nil)
	st := DefaultStyles()
	document, closing := elementKey{message: 0, first: 0, limit: 3}, elementKey{message: 2}
	if len(messages[2].Parts) > 0 {
		closing = elementKey{message: 2, first: 0, limit: 1}
	}
	holds := func(r renderedTranscript, key elementKey) bool {
		for _, e := range r.elements {
			if e.key() == key && !e.header {
				return true
			}
		}
		return false
	}

	joined := renderTranscript(vault.PlatformClaudeCode, messages, st, 60, visibility{})
	whole, ok := ownRows(joined, document)
	require.True(t, ok, "one run of prose over the hidden call")
	tail, ok := ownRows(joined, closing)
	require.True(t, ok)

	split := joined.refiltered(st, visibility{prefs: fullTools})
	require.False(t, holds(split, document), "a shown call leaves no such element, and so no rows of it")
	for _, key := range []elementKey{{message: 0, first: 0, limit: 1}, {message: 0, first: 2, limit: 3}} {
		_, ok := ownRows(split, key)
		assert.True(t, ok, "fragment %+v", key)
	}
	kept, _ := ownRows(split, closing)
	assert.True(t, sameRows(tail, kept), "prose no call splits keeps its rows")

	back := split.refiltered(st, visibility{})
	again, ok := ownRows(back, document)
	require.True(t, ok)
	assert.Equal(t, whole, again)
	assert.False(t, sameRows(whole, again), "the document is laid out again")
	assert.False(t, holds(back, elementKey{message: 0, first: 0, limit: 1}), "and the fragments are gone")
	kept, _ = ownRows(back, closing)
	assert.True(t, sameRows(tail, kept))
}

// The plain mode shows prose as its escaped source, which is final there: no
// row stands in for anything. A change of mode keeps the rows of everything
// that is the same in both, and an element never has the rows of both.
func TestLayoutPlainMode(t *testing.T) {
	sess, _ := toolsSession(t)
	messages := vault.ParseTranscript(vault.PlatformClaudeCode, sess.RawJSONL, nil)
	st := DefaultStyles()
	shown, shownPlain := visibility{prefs: fullTools}, visibility{prefs: readerPrefs{tools: toolsFull, plainText: true}}

	rendered := renderTranscript(vault.PlatformClaudeCode, messages, st, 60, shown)
	plain := renderTranscript(vault.PlatformClaudeCode, messages, st, 60, shownPlain)
	draft := draftTranscript(vault.PlatformClaudeCode, messages, st, 60, shown)
	assert.Equal(t, draft.rows, plain.rows, "the escaped source a draft shows")
	assert.Zero(t, plain.drafts, "which the plain mode asked for")
	assert.Zero(t, draftTranscript(vault.PlatformClaudeCode, messages, st, 60, shownPlain).drafts)
	assert.Contains(t, ansi.Strip(plain.content()), "→ Bash go build ./...")

	switched := rendered.refiltered(st, shownPlain)
	assert.Equal(t, plain, switched)
	restored := switched.refiltered(st, shown)
	assert.Equal(t, rendered, restored)
	prose := 0
	for i, e := range rendered.elements {
		if e.hidden || e.header || isMarker(messages[e.message]) {
			continue
		}
		own, _ := ownRows(switched, e.key())
		back, _ := ownRows(restored, e.key())
		if e.form == formLiteral {
			assert.True(t, sameRows(rendered.body(i), own), "element %d is the same in both modes", i)
			assert.True(t, sameRows(rendered.body(i), back), "element %d", i)
			continue
		}
		prose++
		assert.Equal(t, formRendered, e.form)
		assert.False(t, sameRows(rendered.body(i), own), "element %d has the rows of its mode", i)
		assert.False(t, sameRows(rendered.body(i), back), "and the rendered ones were not kept beside them")
	}
	if canRenderMarkdown {
		assert.Equal(t, 5, prose, "the prompt and four answers")
		assert.NotEqual(t, rendered.rows, plain.rows)
	} else {
		assert.Zero(t, prose, "this build has one mode")
		assert.Equal(t, rendered.rows, plain.rows)
	}

	// Rows a mode change cannot use are not kept for a hidden element either.
	hiddenProse := visibility{prefs: readerPrefs{hideProgress: true}}
	notes := vault.ParseTranscript(vault.PlatformCodex, progressSession(t).RawJSONL, nil)
	quiet := renderTranscript(vault.PlatformCodex, notes, st, 60, visibility{}).refiltered(st, hiddenProse)
	quietPlain := quiet.refiltered(st, visibility{prefs: readerPrefs{hideProgress: true, plainText: true}})
	hidden := 0
	for i, e := range quiet.elements {
		if e.hidden && notes[e.message].Progress && e.limit != 0 && !notes[e.message].Parts[e.first].Call {
			require.NotNil(t, e.kept)
			assert.Equal(t, canRenderMarkdown, quietPlain.elements[i].kept == nil, "element %d", i)
			hidden++
		}
	}
	assert.Equal(t, len(progressCommentary), hidden)
}

// A choice that replaces the rows on Update leaves the frame with those rows
// alone: the search state does not hold on to the layout before them.
func TestViewerFilterReleasesReplacedRows(t *testing.T) {
	sess, files := toolsSession(t)
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 12).loadSession(sess, files))
	v = findKey(t, searchViewer(t, v, "All done"), "esc")
	require.False(t, v.find.view.plain)
	require.Same(t, &v.active.rows[0], &v.find.view.normal.rows[0], "a cleared search returns to the rows it kept")

	before := v.active
	v = v.setPrefs(fullTools)
	require.NotSame(t, &before.rows[0], &v.active.rows[0])
	assert.Same(t, &v.active.rows[0], &v.find.view.normal.rows[0])
	assert.Equal(t, v.wrapWidth, v.find.view.normalWidth)

	// A reveal the reader scrolls away from is a choice like any other.
	v = reflowed(t, v.setPrefs(readerPrefs{}))
	v = findKey(t, searchViewer(t, v, "build ok"), "esc")
	require.True(t, v.reveal.active)
	v = findKey(t, v, "G")
	require.False(t, v.reveal.active)
	assert.Same(t, &v.active.rows[0], &v.find.view.normal.rows[0])
}

// A search leaves its plain rows behind for the next one. Once the frame is
// laid out at another width they serve nothing and go: the corpus, which has
// no width, stays. A filter change at the same width keeps them for the
// search to compare.
func TestViewerResizeDropsSearchRows(t *testing.T) {
	sess, files := toolsSession(t)
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 12).loadSession(sess, files))
	v = findKey(t, searchViewer(t, v, "All done"), "esc")
	require.False(t, v.find.view.plain)
	corpus := v.find.view.corpus
	require.NotNil(t, corpus)
	require.NotNil(t, v.find.view.ownerProjection)
	require.NotNil(t, v.find.view.projection)

	kept := findKey(t, searchViewer(t, reflowed(t, v.setPrefs(fullTools)), "All done"), "esc")
	assert.NotNil(t, kept.find.view.ownerProjection, "rows of the same width are compared, not dropped")

	v = reflowed(t, v.setSize(60, 12))
	require.Equal(t, 59, v.wrapWidth)
	assert.Nil(t, v.find.view.ownerProjection)
	assert.Nil(t, v.find.view.projection)
	assert.Same(t, corpus, v.find.view.corpus)

	v = searchViewer(t, v, "All done")
	require.Len(t, v.find.view.hits, 1)
	assert.Equal(t, 59, v.find.view.ownerProjection.width)
	assert.Same(t, corpus, v.find.view.corpus)
}

// nestedFamily is a Codex parent whose child ran a command with a long
// output, so the child has a detail to open.
func nestedFamily(t *testing.T) (Model, *stubStore) {
	t.Helper()
	parent := codexParentSession(t, codexParentID, codexChildID, 4)
	child := codexSession(t, codexChildID, codexParentID, "Boole · code-reviewer",
		codexAssistantLine("child findings about the commit"), codexExec("x", "make test"), codexOutput("x", bigBody()))
	m, st := codexFamilyApp(t, parent, child)
	return press(t, m, "enter"), st
}

// collected reports whether the garbage collector has freed what a weak
// pointer referred to.
func collected[T any](p weak.Pointer[T]) bool {
	for range 3 {
		runtime.GC()
		if p.Value() == nil {
			return true
		}
	}
	return false
}

// visitChild opens the child of the parent on screen, shows its tool
// activity, hides it again, opens the detail of its command output and
// returns through both. It hands back weak references to what those frames
// laid out: the child's rows, rows a hidden element kept and the detail's.
//
//go:noinline
func visitChild(t *testing.T, m Model) (Model, []weak.Pointer[string]) {
	t.Helper()
	m = press(t, m, "G", "]", "enter")
	require.Equal(t, codexChildID, m.viewer.sess.UUID)
	m = cycleTools(t, m, toolsFull)
	refs := []weak.Pointer[string]{weak.Make(&m.viewer.active.rows[0])}
	m = cycleTools(t, m, toolsHidden)
	kept := 0
	for _, e := range m.viewer.active.elements {
		if e.kept != nil {
			refs = append(refs, weak.Make(&e.kept[0]))
			kept++
		}
	}
	require.Positive(t, kept, "the child's hidden call keeps its rows")
	refs = append(refs, weak.Make(&m.viewer.active.rows[0]))
	m = cycleTools(t, m, toolsFull)
	m = press(t, m, "]", "enter")
	require.Equal(t, viewerTargetTool, m.viewer.target.kind)
	refs = append(refs, weak.Make(&m.viewer.active.rows[0]))
	m = press(t, m, "esc")
	require.Equal(t, viewerTargetMain, m.viewer.target.kind)
	m = press(t, m, "esc")
	require.Equal(t, codexParentID, m.viewer.sess.UUID)
	return cycleTools(t, m, toolsHidden), refs
}

// Returning from a child session, and from a detail inside it, releases
// everything those frames laid out, whatever the reader did in them. The
// parent comes back with the rows it had.
func TestAppNestedReturnReleasesLayouts(t *testing.T) {
	m, _ := nestedFamily(t)
	parent := m.viewer.active.rows
	for visit := range 3 {
		var refs []weak.Pointer[string]
		m, refs = visitChild(t, m)
		for i, ref := range refs {
			assert.True(t, collected(ref), "visit %d: layout %d of a frame the reader left is still reachable", visit, i)
		}
		require.Empty(t, m.viewerStack)
		require.Empty(t, m.viewer.parents)
		assert.Equal(t, parent, m.viewer.active.rows, "visit %d: the parent's rows", visit)
	}
	runtime.KeepAlive(m)
}

// reopen opens a session and reads its first layout, searches it and leaves
// it, and hands back a weak reference to those rows.
//
//go:noinline
func reopen(t *testing.T, m Model, query, absent string) (Model, weak.Pointer[string]) {
	t.Helper()
	m = press(t, m, "enter")
	require.Equal(t, modeView, m.mode)
	screen := ansi.Strip(m.viewer.active.content())
	require.Contains(t, screen, query)
	require.NotContains(t, screen, absent)
	ref := weak.Make(&m.viewer.active.rows[0])
	for _, key := range []string{"/", query, "enter"} {
		m = appFindKey(t, m, key)
	}
	require.True(t, m.viewer.find.view.plain)
	require.Len(t, m.viewer.find.view.hits, 1, "the search reads the session that is open")
	for _, key := range []string{"esc", "/", "ctrl+u", absent, "enter"} {
		m = appFindKey(t, m, key)
	}
	require.Empty(t, m.viewer.find.view.hits, "and nothing of another one")
	m = appFindKey(t, m, "esc")
	return press(t, m, "q"), ref
}

// A session that is opened again is read again. When its content was replaced
// under the same ID, nothing laid out or indexed for the earlier content is
// shown, searched or kept.
func TestAppReplacedSourceKeepsNothing(t *testing.T) {
	session := func(answer string) vault.Session {
		return vault.Session{UUID: "5a3e1d00-0000-0000-0000-000000000000", Title: "Replaced", RawJSONL: jsonlLines(t,
			userLine("what changed"), assistantLine("a1", []map[string]any{textBlock("The answer is " + answer + ".")}))}
	}
	st := &stubStore{sessions: []vault.Session{session("earlier")}, files: map[string][]vault.File{}}
	m, err := newModel(t.Context(), st, Options{})
	require.NoError(t, err)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	m = next.(Model)

	m, first := reopen(t, m, "earlier", "replacement")
	require.Equal(t, modeList, m.mode)
	st.sessions[0] = session("replacement")
	m, second := reopen(t, m, "replacement", "earlier")
	assert.True(t, collected(first), "the layout of the replaced content is still reachable")
	assert.True(t, collected(second), "the layout of a session the reader left is still reachable")

	// A viewer that is given the same ID again starts over as well.
	v := reflowed(t, newViewerModel(DefaultStyles(), 80, 12).loadSession(session("earlier"), nil))
	v = searchViewer(t, v, "earlier")
	require.Len(t, v.find.view.hits, 1)
	v = reflowed(t, v.loadSession(session("replacement"), nil))
	assert.False(t, v.find.view.plain)
	assert.Nil(t, v.find.view.corpus)
	assert.NotContains(t, ansi.Strip(v.active.content()), "earlier")
	assert.Empty(t, searchViewer(t, v, "earlier").find.view.hits)
	assert.Len(t, searchViewer(t, v, "replacement").find.view.hits, 1)
	runtime.KeepAlive(m)
}
