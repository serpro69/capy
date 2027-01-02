package tui

import tea "github.com/charmbracelet/bubbletea"

// wheelStep is how many rows of the screen one wheel step covers, in every
// view: three rows of text, or the three rows of one session in the list.
const wheelStep = 3

// wheelRows is how far a mouse event scrolls, in rows and negative upwards. It
// is zero for every event that is no plain vertical wheel step. A shifted step
// is a horizontal one in the terminals that report it.
func wheelRows(msg tea.MouseMsg) int {
	if msg.Action != tea.MouseActionPress || msg.Shift {
		return 0
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		return -wheelStep
	case tea.MouseButtonWheelDown:
		return wheelStep
	}
	return 0
}

// updateMouse gives a wheel step to the screen on top, which scrolls or moves
// its selection as its own arrow keys do. The metadata editor is modal over
// every screen and has nothing to scroll, so nothing moves while it is open.
func (m Model) updateMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	rows := wheelRows(msg)
	if rows == 0 || m.renaming {
		return m, nil
	}
	var cmd tea.Cmd
	switch m.mode {
	case modeDelete:
		if m.deletion.phase == deleteReady {
			m.deletion.vp.SetYOffset(m.deletion.vp.YOffset + rows)
		}
	case modeRaw:
		m.raw.vp.SetYOffset(m.raw.vp.YOffset + rows)
	case modeView:
		m.viewer, cmd, _ = m.viewer.Update(msg)
	case modeSearch:
		m.search = m.search.move(rows)
	case modeList:
		m.list = m.list.step(rows)
	}
	return m, cmd
}

// wheel scrolls what stands on top in the viewer by a number of rows: an
// overlay, the fuzzy picker or the transcript. A search draft holds the
// transcript where its matches put it, so nothing moves behind one.
func (m viewerModel) wheel(rows int) viewerModel {
	switch {
	case rows == 0:
		return m
	case m.overlay == overlayOutline:
		return m.moveOutline(rows)
	case m.overlay == overlayHelp:
		return m.scrollHelp(rows)
	case m.find.picking:
		return m.moveFindPicker(rows)
	case m.find.editing:
		return m
	}
	offset := m.vp.YOffset
	m.vp.SetYOffset(offset + rows)
	if m.vp.YOffset != offset {
		m = m.scrolled(offset)
	}
	return m
}
