package composer

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AmirManshadi/wsclient/keys"
)

type fakeTerminal struct {
	width int
}

func (f *fakeTerminal) Width() int {
	if f.width <= 0 {
		return 80
	}
	return f.width
}

func rowTexts(layout composerLayout) []string {
	out := make([]string, len(layout.rows))
	for i, row := range layout.rows {
		out[i] = row.prefix + string(row.text)
	}
	return out
}

func TestLayoutComposerEmpty(t *testing.T) {
	layout := layoutComposer(nil, 0, 20, "> ", "  ")
	if got := rowTexts(layout); len(got) != 1 || got[0] != "> " {
		t.Fatalf("rows = %q, want [\"> \"]", got)
	}
	if layout.cursorRow != 0 || layout.cursorCol != 2 {
		t.Fatalf("cursor = (%d,%d), want (0,2)", layout.cursorRow, layout.cursorCol)
	}
}

func TestLayoutComposerMultilineCursorMapping(t *testing.T) {
	text := []rune("hello\nworld")
	tests := []struct {
		cursor       int
		wantRow, col int
	}{
		{0, 0, 2},
		{3, 0, 5},
		{5, 0, 7},  // before newline: end of first row
		{6, 1, 2},  // start of second line
		{8, 1, 4},  // after "wo"
		{11, 1, 7}, // end of second line
	}
	for _, tt := range tests {
		layout := layoutComposer(text, tt.cursor, 40, "> ", "  ")
		if got := rowTexts(layout); len(got) != 2 || got[0] != "> hello" || got[1] != "  world" {
			t.Fatalf("cursor %d: rows = %q", tt.cursor, got)
		}
		if layout.cursorRow != tt.wantRow || layout.cursorCol != tt.col {
			t.Errorf("cursor %d mapped to (%d,%d), want (%d,%d)", tt.cursor, layout.cursorRow, layout.cursorCol, tt.wantRow, tt.col)
		}
	}
}

func TestLayoutComposerTrailingNewlineAddsRow(t *testing.T) {
	layout := layoutComposer([]rune("a\n"), 2, 20, "> ", "  ")
	if got := rowTexts(layout); len(got) != 2 || got[0] != "> a" || got[1] != "  " {
		t.Fatalf("rows = %q, want [\"> a\" \"  \"]", got)
	}
	if layout.cursorRow != 1 || layout.cursorCol != 2 {
		t.Fatalf("cursor = (%d,%d), want (1,2)", layout.cursorRow, layout.cursorCol)
	}
}

func TestLayoutComposerWrapsLongLines(t *testing.T) {
	text := []rune("abcdefghij")
	layout := layoutComposer(text, 10, 10, "> ", "  ")
	if got := rowTexts(layout); len(got) != 2 || got[0] != "> abcdefgh" || got[1] != "  ij" {
		t.Fatalf("rows = %q, want [\"> abcdefgh\" \"  ij\"]", got)
	}
	if layout.cursorRow != 1 || layout.cursorCol != 4 {
		t.Fatalf("cursor at end = (%d,%d), want (1,4)", layout.cursorRow, layout.cursorCol)
	}

	// At a soft-wrap boundary, the cursor is shown at the start of the next row.
	layout = layoutComposer(text, 8, 10, "> ", "  ")
	if layout.cursorRow != 1 || layout.cursorCol != 2 {
		t.Fatalf("cursor at wrap boundary = (%d,%d), want (1,2)", layout.cursorRow, layout.cursorCol)
	}
	layout = layoutComposer(text, 7, 10, "> ", "  ")
	if layout.cursorRow != 0 || layout.cursorCol != 9 {
		t.Fatalf("cursor before wrap = (%d,%d), want (0,9)", layout.cursorRow, layout.cursorCol)
	}
	layout = layoutComposer(text, 9, 10, "> ", "  ")
	if layout.cursorRow != 1 || layout.cursorCol != 3 {
		t.Fatalf("cursor in wrapped row = (%d,%d), want (1,3)", layout.cursorRow, layout.cursorCol)
	}
}

func TestLayoutComposerWrapsMultipleLogicalLines(t *testing.T) {
	text := []rune("abcdefghij\nklm")
	layout := layoutComposer(text, len(text), 10, "> ", "  ")
	want := []string{"> abcdefgh", "  ij", "  klm"}
	if got := rowTexts(layout); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	if layout.cursorRow != 2 || layout.cursorCol != 5 {
		t.Fatalf("cursor = (%d,%d), want (2,5)", layout.cursorRow, layout.cursorCol)
	}
}

func TestLayoutComposerWideRunes(t *testing.T) {
	// "a界b界" uses 1+2+1+2 = 6 content cells and fills the 8-cell width.
	text := []rune("a界b界c")
	layout := layoutComposer(text, 5, 8, "> ", "  ")
	if got := rowTexts(layout); len(got) != 2 || got[0] != "> a界b界" || got[1] != "  c" {
		t.Fatalf("rows = %q, want [\"> a界b界\" \"  c\"]", got)
	}
	if layout.cursorRow != 1 || layout.cursorCol != 3 {
		t.Fatalf("cursor = (%d,%d), want (1,3)", layout.cursorRow, layout.cursorCol)
	}

	layout = layoutComposer([]rune("界x"), 1, 20, "> ", "  ")
	if layout.cursorCol != 4 { // prompt 2 + wide rune 2
		t.Fatalf("cursor after wide rune = (%d,%d), want col 4", layout.cursorRow, layout.cursorCol)
	}
}

func TestLayoutComposerClampsTinyWidth(t *testing.T) {
	// Width 1 is clamped to promptWidth+1 = 3, leaving one content cell, so
	// the two runes wrap instead of producing a zero-width content area.
	layout := layoutComposer([]rune("ab"), 2, 1, "> ", "  ")
	if got := rowTexts(layout); len(got) != 2 || got[0] != "> a" || got[1] != "  b" {
		t.Fatalf("rows = %q, want [\"> a\" \"  b\"]", got)
	}
	if layout.cursorRow != 1 || layout.cursorCol != 2 {
		t.Fatalf("cursor = (%d,%d), want (1,2)", layout.cursorRow, layout.cursorCol)
	}
}

func TestComposerDrawRedrawAndPrintAbove(t *testing.T) {
	var out bytes.Buffer
	term := &fakeTerminal{width: 40}
	comp := New(&out, term)

	comp.Draw()
	drawOut := out.String()
	if !strings.Contains(drawOut, "> ") || !strings.HasSuffix(drawOut, "\x1b[2C\x1b[?25h") {
		t.Fatalf("initial draw = %q, want prompt with cursor after it", drawOut)
	}

	comp.ApplyKey(keys.Event{Kind: keys.KindRune, Text: "hello"})
	comp.ApplyKey(keys.Event{Kind: keys.KindNewline})
	comp.ApplyKey(keys.Event{Kind: keys.KindRune, Text: "world"})
	out.Reset()
	comp.Redraw()
	wantRows := "> hello\r\n  world\r\x1b[7C\x1b[?25h"
	if got := out.String(); !strings.Contains(got, wantRows) {
		t.Fatalf("redraw = %q, want it to contain %q", got, wantRows)
	}
	if !strings.Contains(out.String(), "\x1b[J") {
		t.Fatalf("redraw = %q, want erase-to-end sequence before rows", out.String())
	}

	out.Reset()
	comp.PrintAbove("Response (text)\n---------------\nhi\n\n")
	got := out.String()
	clearIdx := strings.Index(got, "\x1b[J")
	textIdx := strings.Index(got, "Response (text)\n---------------\nhi\n\n")
	promptIdx := strings.LastIndex(got, "> hello\r\n  world")
	if clearIdx < 0 || textIdx < 0 || promptIdx < 0 || !(clearIdx < textIdx && textIdx < promptIdx) {
		t.Fatalf("printAbove ordering wrong: clear=%d text=%d prompt=%d\noutput=%q", clearIdx, textIdx, promptIdx, got)
	}
}

func TestComposerPrintAboveMovesUpFromLowerCursorRow(t *testing.T) {
	var out bytes.Buffer
	term := &fakeTerminal{width: 40}
	comp := New(&out, term)
	comp.ed.InsertText("first\nsecond") // cursor on second row
	comp.Draw()
	if comp.cursorRow != 1 {
		t.Fatalf("cursorRow after draw = %d, want 1", comp.cursorRow)
	}

	out.Reset()
	comp.PrintAbove("above\n")
	wantPrefix := "\x1b[?25l\x1b[1A\r\x1b[Jabove\n"
	if !strings.HasPrefix(out.String(), wantPrefix) {
		t.Fatalf("printAbove output = %q, want prefix %q", out.String(), wantPrefix)
	}
	if !strings.Contains(out.String(), "> first\r\n  second\r") {
		t.Fatalf("printAbove output should redraw both rows:\n%s", out.String())
	}
}

func TestComposerAfterSend(t *testing.T) {
	var out bytes.Buffer
	term := &fakeTerminal{width: 40}
	comp := New(&out, term)
	comp.ed.InsertText("hello\nworld")
	comp.Draw()
	out.Reset()

	comp.AfterSend("hello\nworld")
	got := out.String()
	wantTranscript := "> hello\n  world\n\n"
	if !strings.Contains(got, wantTranscript) {
		t.Fatalf("afterSend output missing transcript %q:\n%s", wantTranscript, got)
	}
	if !strings.Contains(got, "\x1b[J") {
		t.Fatalf("afterSend output missing erase sequence:\n%s", got)
	}
	if !strings.HasSuffix(got, "\x1b[?25l> \r\x1b[2C\x1b[?25h") {
		t.Fatalf("afterSend should finish by drawing a fresh prompt, got suffix:\n%q", got[max(0, len(got)-60):])
	}
	_, cursor := comp.ed.Snapshot()
	if comp.Value() != "" || cursor != 0 {
		t.Fatalf("editor after send: value=%q cursor=%d, want empty/0", comp.Value(), cursor)
	}
}

func TestComposerCloseRestoresCursor(t *testing.T) {
	var out bytes.Buffer
	term := &fakeTerminal{width: 40}
	comp := New(&out, term)
	comp.ed.InsertText("draft")
	comp.Draw()
	out.Reset()

	comp.Close()
	got := out.String()
	if !strings.Contains(got, "\x1b[J") || !strings.HasSuffix(got, "\x1b[?25h") {
		t.Fatalf("close output = %q, want erase + show cursor", got)
	}
	if comp.drawn {
		t.Fatal("composer should not be marked drawn after close")
	}
}

func TestComposerApplyKeyAndNoOp(t *testing.T) {
	var out bytes.Buffer
	term := &fakeTerminal{width: 40}
	comp := New(&out, term)
	if comp.ApplyKey(keys.Event{Kind: keys.KindUp}) {
		t.Fatal("Up on empty editor should not change anything")
	}
	if comp.ApplyKey(keys.Event{Kind: keys.KindPaste, Text: "a\r\nb\t"}) != true {
		t.Fatal("paste should change the editor")
	}
	if got := comp.Value(); got != "a\nb    " {
		t.Fatalf("value after paste = %q, want %q", got, "a\nb    ")
	}
	if comp.ApplyKey(keys.Event{Kind: keys.KindBackspace}) != true {
		t.Fatal("backspace should change the editor")
	}
	if got := comp.Value(); got != "a\nb   " {
		t.Fatalf("value after backspace = %q, want %q", got, "a\nb   ")
	}
	if comp.ApplyKey(keys.Event{Kind: keys.KindSubmit}) {
		t.Fatal("submit is handled by the session and should not modify the editor")
	}
}

func TestRuneDisplayWidth(t *testing.T) {
	tests := []struct {
		r    rune
		want int
	}{
		{'a', 1},
		{' ', 1},
		{'é', 1},
		{'界', 2},
		{'\u0301', 0}, // combining acute accent
		{'\u200d', 0}, // zero-width joiner
		{'😀', 2},
		{'\n', 0},
		{'\x1b', 0},
	}
	for _, tt := range tests {
		if got := runeDisplayWidth(tt.r); got != tt.want {
			t.Errorf("runeDisplayWidth(%q) = %d, want %d", tt.r, got, tt.want)
		}
	}
}
