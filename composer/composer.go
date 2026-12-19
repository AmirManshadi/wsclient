// Package composer renders the multiline message editor at the bottom of a
// terminal. It converts decoded keys into editor actions and redraws normal
// output above the draft when asynchronous messages arrive.
package composer

import (
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/AmirManshadi/wsclient/editor"
	"github.com/AmirManshadi/wsclient/keys"
)

const (
	prompt     = "> "
	contPrompt = "  "
)

// Terminal supplies the current output width in cells.
type Terminal interface {
	Width() int
}

type composerRow struct {
	prefix      string
	prefixWidth int
	text        []rune
	bufStart    int
	bufEnd      int
}

type composerLayout struct {
	rows      []composerRow
	cursorRow int
	cursorCol int
}

// Composer draws the multiline message editor. Normal output is written above
// it by erasing the editor, writing the output, and drawing the editor again.
type Composer struct {
	out  io.Writer
	term Terminal
	ed   *editor.Editor

	prompt     string
	contPrompt string

	drawn     bool
	cursorRow int
}

// New returns a composer that writes to out and gets its width from terminal.
func New(out io.Writer, terminal Terminal) *Composer {
	return &Composer{
		out:        out,
		term:       terminal,
		ed:         editor.New(),
		prompt:     prompt,
		contPrompt: contPrompt,
	}
}

// Value returns the current draft as a string.
func (c *Composer) Value() string {
	return c.ed.Value()
}

// ApplyKey applies an editing key and reports whether the buffer or cursor
// changed. Non-editing events are ignored.
func (c *Composer) ApplyKey(event keys.Event) bool {
	switch event.Kind {
	case keys.KindRune, keys.KindPaste:
		return c.ed.InsertText(event.Text)
	case keys.KindNewline:
		return c.ed.InsertNewline()
	case keys.KindBackspace:
		return c.ed.Backspace()
	case keys.KindDelete:
		return c.ed.Delete()
	case keys.KindLeft:
		return c.ed.MoveLeft()
	case keys.KindRight:
		return c.ed.MoveRight()
	case keys.KindUp:
		return c.ed.MoveUp()
	case keys.KindDown:
		return c.ed.MoveDown()
	case keys.KindHome:
		return c.ed.MoveHome()
	case keys.KindEnd:
		return c.ed.MoveEnd()
	case keys.KindTab:
		return c.ed.InsertTab()
	case keys.KindClearBeforeCursor:
		return c.ed.ClearBeforeCursor()
	case keys.KindKillToEnd:
		return c.ed.KillToEnd()
	case keys.KindDeleteWordBack:
		return c.ed.DeleteWordBack()
	default:
		return false
	}
}

// Draw draws the editor when it is not currently on screen.
func (c *Composer) Draw() {
	if c.drawn {
		return
	}
	var b strings.Builder
	c.writeDraw(&b)
	_, _ = io.WriteString(c.out, b.String())
}

// Redraw replaces the editor with its current contents.
func (c *Composer) Redraw() {
	var b strings.Builder
	c.writeErase(&b)
	c.writeDraw(&b)
	_, _ = io.WriteString(c.out, b.String())
}

// PrintAbove clears the editor, writes normal output, and redraws the editor
// below it.
func (c *Composer) PrintAbove(text string) {
	var b strings.Builder
	c.writeErase(&b)
	if text != "" {
		b.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
			b.WriteByte('\n')
		}
	}
	c.writeDraw(&b)
	_, _ = io.WriteString(c.out, b.String())
}

// AfterSend clears the editor, records the sent message as transcript output,
// resets the editor, and draws a fresh prompt.
func (c *Composer) AfterSend(message string) {
	var b strings.Builder
	c.writeErase(&b)
	writeTranscript(&b, message)
	c.ed.Reset()
	c.writeDraw(&b)
	_, _ = io.WriteString(c.out, b.String())
}

// Close erases the editor and restores cursor visibility.
func (c *Composer) Close() {
	var b strings.Builder
	c.writeErase(&b)
	b.WriteString("\x1b[?25h")
	if b.Len() > 0 {
		_, _ = io.WriteString(c.out, b.String())
	}
}

func (c *Composer) writeErase(b *strings.Builder) {
	if !c.drawn {
		return
	}
	b.WriteString("\x1b[?25l")
	if c.cursorRow > 0 {
		fmt.Fprintf(b, "\x1b[%dA", c.cursorRow)
	}
	b.WriteString("\r\x1b[J")
	c.drawn = false
	c.cursorRow = 0
}

func (c *Composer) writeDraw(b *strings.Builder) {
	text, cursor := c.ed.Snapshot()
	layout := layoutComposer(text, cursor, c.term.Width(), c.prompt, c.contPrompt)

	b.WriteString("\x1b[?25l")
	for i, row := range layout.rows {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(row.prefix)
		b.WriteString(string(row.text))
	}

	// Cancel any pending wrap at the right margin, then place the cursor.
	b.WriteByte('\r')
	if up := len(layout.rows) - 1 - layout.cursorRow; up > 0 {
		fmt.Fprintf(b, "\x1b[%dA", up)
	}
	if layout.cursorCol > 0 {
		fmt.Fprintf(b, "\x1b[%dC", layout.cursorCol)
	}
	b.WriteString("\x1b[?25h")

	c.cursorRow = layout.cursorRow
	c.drawn = true
}

func writeTranscript(b *strings.Builder, message string) {
	lines := strings.Split(message, "\n")
	for i, line := range lines {
		if i == 0 {
			b.WriteString(prompt)
		} else {
			b.WriteString(contPrompt)
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
}

// layoutComposer lays the buffer out into explicit visual rows wrapped to the
// terminal width, and maps the rune cursor to a visual row and cell column.
func layoutComposer(text []rune, cursor, width int, prompt, contPrompt string) composerLayout {
	promptWidth := stringDisplayWidth(prompt)
	contWidth := stringDisplayWidth(contPrompt)

	minWidth := promptWidth
	if contWidth > minWidth {
		minWidth = contWidth
	}
	if width < minWidth+1 {
		width = minWidth + 1
	}

	var rows []composerRow
	lineStart := 0
	lineIndex := 0

	for {
		lineEnd := lineStart
		for lineEnd < len(text) && text[lineEnd] != '\n' {
			lineEnd++
		}

		prefix, prefixWidth := contPrompt, contWidth
		if lineIndex == 0 {
			prefix, prefixWidth = prompt, promptWidth
		}
		contentWidth := width - prefixWidth
		if contentWidth < 1 {
			contentWidth = 1
		}

		row := composerRow{prefix: prefix, prefixWidth: prefixWidth, bufStart: lineStart}
		cells := 0
		for i := lineStart; i < lineEnd; i++ {
			r := text[i]
			runeWidth := runeDisplayWidth(r)
			if cells > 0 && cells+runeWidth > contentWidth {
				row.bufEnd = i
				rows = append(rows, row)
				row = composerRow{prefix: contPrompt, prefixWidth: contWidth, bufStart: i}
				cells = 0
			}
			row.text = append(row.text, r)
			cells += runeWidth
		}
		row.bufEnd = lineEnd
		rows = append(rows, row)

		if lineEnd >= len(text) {
			break
		}
		lineStart = lineEnd + 1
		lineIndex++
	}

	result := composerLayout{rows: rows, cursorRow: -1}
	for i, row := range rows {
		if cursor < row.bufStart || cursor > row.bufEnd {
			continue
		}
		// At a soft-wrap boundary, show the cursor at the start of the next
		// visual row rather than off the right edge of the previous one.
		if cursor == row.bufEnd && i+1 < len(rows) && rows[i+1].bufStart == cursor {
			continue
		}

		col := row.prefixWidth
		for j := row.bufStart; j < cursor; j++ {
			col += runeDisplayWidth(text[j])
		}
		if col >= width {
			col = width - 1
		}
		result.cursorRow = i
		result.cursorCol = col
		break
	}
	if result.cursorRow < 0 {
		row := rows[len(rows)-1]
		col := row.prefixWidth
		for j := row.bufStart; j < cursor; j++ {
			col += runeDisplayWidth(text[j])
		}
		if col >= width {
			col = width - 1
		}
		result.cursorRow = len(rows) - 1
		result.cursorCol = col
	}

	return result
}

func stringDisplayWidth(s string) int {
	width := 0
	for _, r := range s {
		width += runeDisplayWidth(r)
	}
	return width
}

// runeDisplayWidth estimates the number of terminal cells occupied by r. It
// treats combining marks and format characters as zero width, East Asian wide
// and emoji pictographs as two cells, and other printable runes as one.
func runeDisplayWidth(r rune) int {
	if r == 0 || r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	return r >= 0x1100 && (r <= 0x115f ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0x303e) ||
		(r >= 0x3040 && r <= 0xa4cf) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd))
}
