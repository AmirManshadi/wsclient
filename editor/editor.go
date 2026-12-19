// Package editor implements a rune-aware multiline text editor.
package editor

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const tabWidth = 4

// Editor is the multi-line message composer state. cursor is a rune index in
// text (0..len(text)); goal is the preferred column for vertical movement, or
// -1 when the next Up/Down should start a new column goal.
type Editor struct {
	text   []rune
	cursor int
	goal   int
}

func New() *Editor {
	return &Editor{goal: -1}
}

func (e *Editor) Value() string {
	return string(e.text)
}

func (e *Editor) Reset() {
	e.text = nil
	e.cursor = 0
	e.goal = -1
}

// Snapshot returns a copy of the draft and the rune cursor position.
func (e *Editor) Snapshot() (text []rune, cursor int) {
	return append([]rune(nil), e.text...), e.cursor
}

// InsertText inserts user input or pasted text at the cursor. Pasted text is
// normalized so CRLF and CR line endings become "\n", tabs become spaces, and
// other control characters are dropped.
func (e *Editor) InsertText(s string) bool {
	return e.insertRunes([]rune(normalizeInputText(s)))
}

func normalizeInputText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		switch r {
		case '\r':
			if i+size < len(s) && s[i+size] == '\n' {
				i += size + 1
			} else {
				i += size
			}
			b.WriteByte('\n')
		case '\n':
			b.WriteByte('\n')
			i += size
		case '\t':
			b.WriteString(strings.Repeat(" ", tabWidth))
			i += size
		default:
			if unicode.IsControl(r) {
				i += size
				continue
			}
			b.WriteRune(r)
			i += size
		}
	}
	return b.String()
}

func (e *Editor) insertRunes(rs []rune) bool {
	if len(rs) == 0 {
		return false
	}
	next := make([]rune, 0, len(e.text)+len(rs))
	next = append(next, e.text[:e.cursor]...)
	next = append(next, rs...)
	next = append(next, e.text[e.cursor:]...)
	e.text = next
	e.cursor += len(rs)
	e.goal = -1
	return true
}

func (e *Editor) InsertNewline() bool {
	return e.insertRunes([]rune{'\n'})
}

func (e *Editor) InsertTab() bool {
	return e.insertRunes([]rune(strings.Repeat(" ", tabWidth)))
}

func (e *Editor) Backspace() bool {
	if e.cursor == 0 {
		return false
	}
	copy(e.text[e.cursor-1:], e.text[e.cursor:])
	e.text = e.text[:len(e.text)-1]
	e.cursor--
	e.goal = -1
	return true
}

func (e *Editor) Delete() bool {
	if e.cursor >= len(e.text) {
		return false
	}
	copy(e.text[e.cursor:], e.text[e.cursor+1:])
	e.text = e.text[:len(e.text)-1]
	e.goal = -1
	return true
}

func (e *Editor) MoveLeft() bool {
	e.goal = -1
	if e.cursor == 0 {
		return false
	}
	e.cursor--
	return true
}

func (e *Editor) MoveRight() bool {
	e.goal = -1
	if e.cursor >= len(e.text) {
		return false
	}
	e.cursor++
	return true
}

// currentLine returns the bounds of the logical line containing the cursor.
// start is just after the preceding newline and end is the next newline index
// or len(text).
func (e *Editor) currentLine() (start, end int) {
	start = e.cursor
	for start > 0 && e.text[start-1] != '\n' {
		start--
	}
	end = e.cursor
	for end < len(e.text) && e.text[end] != '\n' {
		end++
	}
	return start, end
}

// MoveUp moves to the previous logical line, keeping a sticky column. It
// returns false on the first line.
func (e *Editor) MoveUp() bool {
	start, _ := e.currentLine()
	if start == 0 {
		return false
	}

	column := e.cursor - start
	if e.goal >= 0 {
		column = e.goal
	} else {
		e.goal = column
	}

	prevEnd := start - 1 // index of the newline ending the previous line
	prevStart := prevEnd
	for prevStart > 0 && e.text[prevStart-1] != '\n' {
		prevStart--
	}

	target := prevStart + column
	if target > prevEnd {
		target = prevEnd
	}
	e.cursor = target
	return true
}

// MoveDown moves to the next logical line, keeping a sticky column. It returns
// false on the last line.
func (e *Editor) MoveDown() bool {
	start, end := e.currentLine()
	if end >= len(e.text) {
		return false
	}

	column := e.cursor - start
	if e.goal >= 0 {
		column = e.goal
	} else {
		e.goal = column
	}

	nextStart := end + 1
	nextEnd := nextStart
	for nextEnd < len(e.text) && e.text[nextEnd] != '\n' {
		nextEnd++
	}

	target := nextStart + column
	if target > nextEnd {
		target = nextEnd
	}
	e.cursor = target
	return true
}

func (e *Editor) MoveHome() bool {
	start, _ := e.currentLine()
	e.goal = -1
	if e.cursor == start {
		return false
	}
	e.cursor = start
	return true
}

func (e *Editor) MoveEnd() bool {
	_, end := e.currentLine()
	e.goal = -1
	if e.cursor == end {
		return false
	}
	e.cursor = end
	return true
}

func (e *Editor) ClearBeforeCursor() bool {
	start, _ := e.currentLine()
	e.goal = -1
	if e.cursor == start {
		return false
	}
	e.text = append(e.text[:start], e.text[e.cursor:]...)
	e.cursor = start
	return true
}

func (e *Editor) KillToEnd() bool {
	_, end := e.currentLine()
	e.goal = -1
	if e.cursor == end {
		return false
	}
	e.text = append(e.text[:e.cursor], e.text[end:]...)
	return true
}

func (e *Editor) DeleteWordBack() bool {
	start, _ := e.currentLine()
	if e.cursor == start {
		return false
	}

	i := e.cursor
	for i > start && isWordSeparator(e.text[i-1]) {
		i--
	}
	for i > start && !isWordSeparator(e.text[i-1]) {
		i--
	}
	if i == e.cursor {
		return false
	}

	copy(e.text[i:], e.text[e.cursor:])
	e.text = e.text[:len(e.text)-(e.cursor-i)]
	e.cursor = i
	e.goal = -1
	return true
}

func isWordSeparator(r rune) bool {
	return unicode.IsSpace(r)
}
