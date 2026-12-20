package tui

import (
	"encoding/base64"
	"io"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"
)

// ActionKind identifies a deferred CLI action the TUI hands back to its launcher
// after the program exits. The destructive/exec surface (restore, resume) is NOT
// run inside the bubbletea program: the program must release the alt-screen and
// raw TTY first, so the model records the intent, issues tea.Quit, and the CLI
// layer performs the action once Run returns (bubbletea has restored the terminal
// by then). ActionNone is the zero value — "nothing requested" — so an
// interrupted/quit session leaves the launcher with nothing to do.
type ActionKind int

const (
	ActionNone ActionKind = iota
	ActionRestore
	ActionResume
)

// Action is the deferred-action intent returned by Run. SessionUUID is the full
// UUID of the selected/open session; the CLI re-fetches everything else (files,
// project dir) from the store so the intent stays minimal and never goes stale.
type Action struct {
	Kind        ActionKind
	SessionUUID string
}

// osc52Sequence builds the OSC-52 terminal clipboard-set escape for s. The
// terminal (or multiplexer) interprets it to populate the system clipboard; it
// is a no-op on terminals without OSC-52 passthrough, which is why the caller
// also surfaces a status-bar confirmation (the write itself cannot be verified).
// Format: ESC ] 52 ; c ; <base64> BEL — the BEL terminator is the most widely
// supported.
func osc52Sequence(s string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(s)) + "\x07"
}

type clipboardWriteFailedMsg struct{}

// A terminal on stdout says nothing about stderr. Never send reversible
// archive content to a redirected file or pipe.
func (m Model) requestCopy(text string) (tea.Model, tea.Cmd) {
	if f, ok := m.clipOut.(*os.File); ok && !term.IsTerminal(int(f.Fd())) {
		return m.withError("cannot copy: stderr is not a terminal"), nil
	}
	return m.withStatus("copy requested (OSC-52 delivery unconfirmed)"), copyToClipboard(m.clipOut, text)
}

func copyToClipboard(w io.Writer, text string) tea.Cmd {
	return func() tea.Msg {
		seq := osc52Sequence(text)
		if n, err := io.WriteString(w, seq); err != nil || n != len(seq) {
			return clipboardWriteFailedMsg{}
		}
		return nil
	}
}
