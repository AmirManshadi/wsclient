package main

import (
	"io"
	"os"

	"golang.org/x/term"
)

// Keyboard modes requested while the composer is active:
//   - bracketed paste so pasted text is inserted as a draft, not interpreted as keys
//   - kitty keyboard protocol flag 1 (disambiguate escape codes)
//   - xterm modifyOtherKeys level 1 (distinguishes Ctrl+Enter while leaving plain text alone)
const (
	terminalEnableInput  = "\x1b[?2004h" + "\x1b[>1u" + "\x1b[>4;1m"
	terminalDisableInput = "\x1b[?2004l" + "\x1b[<u" + "\x1b[>4;0m" + "\x1b[?25h"
)

// termControl is the terminal state used by the interactive session. Tests
// substitute a fake implementation.
type termControl interface {
	Enable() error
	Disable()
	Width() int
}

type rawTerminal struct {
	fd       int
	out      io.Writer
	oldState *term.State
	active   bool
}

func (t *rawTerminal) Enable() error {
	if t.active {
		return nil
	}
	oldState, err := term.MakeRaw(t.fd)
	if err != nil {
		return err
	}
	t.oldState = oldState
	t.active = true

	if _, err := io.WriteString(t.out, terminalEnableInput); err != nil {
		t.Disable()
		return err
	}
	return nil
}

func (t *rawTerminal) Disable() {
	if !t.active {
		return
	}
	_, _ = io.WriteString(t.out, terminalDisableInput)
	if t.oldState != nil {
		_ = term.Restore(t.fd, t.oldState)
		t.oldState = nil
	}
	t.active = false
}

func (t *rawTerminal) Width() int {
	if width, _, err := term.GetSize(t.fd); err == nil && width > 0 {
		return width
	}
	return 80
}

// terminalFD reports whether v is an *os.File connected to a terminal.
func terminalFD(v any) (fd int, ok bool) {
	f, isFile := v.(*os.File)
	if !isFile {
		return 0, false
	}
	fd = int(f.Fd())
	if !term.IsTerminal(fd) {
		return 0, false
	}
	return fd, true
}

// crlfWriter makes plain "\n" output work while the terminal is in raw mode,
// where output post-processing (NL -> CRNL) is disabled. Existing "\r\n" pairs
// are passed through unchanged, and CR is remembered across writes.
type crlfWriter struct {
	w      io.Writer
	prevCR bool
}

func (w *crlfWriter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+8)
	for _, b := range p {
		if b == '\n' && !w.prevCR {
			out = append(out, '\r')
		}
		out = append(out, b)
		w.prevCR = b == '\r'
	}
	if _, err := w.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
