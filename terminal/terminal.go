// Package terminal provides raw-mode setup, keyboard-mode negotiation,
// terminal detection, sizing, and raw-mode-friendly output helpers.
package terminal

import (
	"io"
	"os"

	"golang.org/x/term"
)

// Keyboard modes requested while the interactive composer is active:
//   - bracketed paste so pasted text is inserted as a draft, not interpreted as keys
//   - kitty keyboard protocol flag 1 (disambiguate escape codes)
//   - xterm modifyOtherKeys level 1 (distinguishes Ctrl+Enter while leaving plain text alone)
const (
	enableInput  = "\x1b[?2004h" + "\x1b[>1u" + "\x1b[>4;1m"
	disableInput = "\x1b[?2004l" + "\x1b[<u" + "\x1b[>4;0m" + "\x1b[?25h"
)

// Raw puts a terminal file descriptor into raw mode and requests enhanced key
// reporting. Enable and Disable are idempotent and must be paired.
type Raw struct {
	fd       int
	out      io.Writer
	oldState *term.State
	active   bool
}

// NewRaw returns a controller for fd that writes keyboard-mode sequences to out.
func NewRaw(fd int, out io.Writer) *Raw {
	return &Raw{fd: fd, out: out}
}

// Enable puts the terminal into raw mode and requests enhanced key reporting.
func (t *Raw) Enable() error {
	if t.active {
		return nil
	}
	oldState, err := term.MakeRaw(t.fd)
	if err != nil {
		return err
	}
	t.oldState = oldState
	t.active = true

	if _, err := io.WriteString(t.out, enableInput); err != nil {
		t.Disable()
		return err
	}
	return nil
}

// Disable writes the disabling sequences and restores the saved terminal state.
func (t *Raw) Disable() {
	if !t.active {
		return
	}
	_, _ = io.WriteString(t.out, disableInput)
	if t.oldState != nil {
		_ = term.Restore(t.fd, t.oldState)
		t.oldState = nil
	}
	t.active = false
}

// Width returns the terminal width in cells, falling back to 80 when the size
// cannot be queried.
func (t *Raw) Width() int {
	if width, _, err := term.GetSize(t.fd); err == nil && width > 0 {
		return width
	}
	return 80
}

// FD reports whether v is an *os.File connected to a terminal.
func FD(v any) (fd int, ok bool) {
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

// CRLFWriter makes plain "\n" output work while the terminal is in raw mode,
// where output post-processing (NL -> CRNL) is disabled. Existing "\r\n" pairs
// are passed through unchanged, and CR is remembered across writes.
type CRLFWriter struct {
	w      io.Writer
	prevCR bool
}

func NewCRLFWriter(w io.Writer) *CRLFWriter {
	return &CRLFWriter{w: w}
}

func (w *CRLFWriter) Write(p []byte) (int, error) {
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
