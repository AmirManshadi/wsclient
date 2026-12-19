package editor

import "testing"

func testEditor(text string, cursor int) Editor {
	return Editor{text: []rune(text), cursor: cursor, goal: -1}
}

func TestEditorInsertTextNormalizesInput(t *testing.T) {
	ed := testEditor("", 0)
	if !ed.InsertText("a\r\nb\rc\td\x07e\xff") {
		t.Fatal("InsertText() = false, want true")
	}
	want := "a\nb\nc    de"
	if got := ed.Value(); got != want {
		t.Fatalf("value = %q, want %q", got, want)
	}
	if ed.cursor != len([]rune(want)) {
		t.Fatalf("cursor = %d, want %d", ed.cursor, len([]rune(want)))
	}
	if ed.goal != -1 {
		t.Fatalf("goal = %d, want -1", ed.goal)
	}
}

func TestEditorInsertAtCursor(t *testing.T) {
	ed := testEditor("helo", 4)
	ed.MoveLeft()
	ed.MoveLeft() // cursor between "e" and "l"
	if !ed.InsertText("l") {
		t.Fatal("InsertText() = false, want true")
	}
	if got := ed.Value(); got != "hello" {
		t.Fatalf("value = %q, want hello", got)
	}
	if ed.cursor != 3 {
		t.Fatalf("cursor = %d, want 3", ed.cursor)
	}
}

func TestEditorNewlineAndTab(t *testing.T) {
	ed := testEditor("ab", 1)
	if !ed.InsertNewline() {
		t.Fatal("InsertNewline() = false, want true")
	}
	if got := ed.Value(); got != "a\nb" {
		t.Fatalf("value after newline = %q, want %q", got, "a\nb")
	}
	if ed.cursor != 2 {
		t.Fatalf("cursor after newline = %d, want 2", ed.cursor)
	}
	if !ed.InsertTab() {
		t.Fatal("InsertTab() = false, want true")
	}
	if got := ed.Value(); got != "a\n    b" {
		t.Fatalf("value after tab = %q, want %q", got, "a\n    b")
	}
	if ed.cursor != 6 {
		t.Fatalf("cursor after tab = %d, want 6", ed.cursor)
	}
}

func TestEditorBackspaceAndDelete(t *testing.T) {
	ed := testEditor("abc", 2)
	if !ed.Backspace() {
		t.Fatal("Backspace() = false, want true")
	}
	if got := ed.Value(); got != "ac" || ed.cursor != 1 {
		t.Fatalf("after Backspace: value=%q cursor=%d, want ac/1", got, ed.cursor)
	}
	if !ed.Delete() {
		t.Fatal("Delete() = false, want true")
	}
	if got := ed.Value(); got != "a" || ed.cursor != 1 {
		t.Fatalf("after Delete: value=%q cursor=%d, want a/1", got, ed.cursor)
	}
	if ed.Delete() {
		t.Fatal("Delete at end should be a no-op")
	}
	if !ed.Backspace() {
		t.Fatal("Backspace() = false, want true")
	}
	if got := ed.Value(); got != "" || ed.cursor != 0 {
		t.Fatalf("after final Backspace: value=%q cursor=%d, want empty/0", got, ed.cursor)
	}
	if ed.Delete() || ed.Backspace() {
		t.Fatal("boundary Delete/Backspace should be no-ops")
	}
}

func TestEditorHorizontalMovement(t *testing.T) {
	ed := testEditor("abc", 0)
	if ed.MoveLeft() {
		t.Fatal("MoveLeft at start should be no-op")
	}
	if !ed.MoveRight() || ed.cursor != 1 {
		t.Fatalf("MoveRight cursor = %d, want 1", ed.cursor)
	}
	if !ed.MoveRight() || !ed.MoveRight() || ed.cursor != 3 {
		t.Fatalf("MoveRight cursor = %d, want 3", ed.cursor)
	}
	if ed.MoveRight() {
		t.Fatal("MoveRight at end should be no-op")
	}
	if !ed.MoveLeft() || ed.cursor != 2 {
		t.Fatalf("MoveLeft cursor = %d, want 2", ed.cursor)
	}
}

func TestEditorVerticalMovementKeepsGoalColumn(t *testing.T) {
	//                 012345 6 78 9 0123456
	ed := testEditor("abcdef\nxy\n1234567", 5)
	if !ed.MoveDown() {
		t.Fatal("MoveDown from line 1 = false, want true")
	}
	if ed.cursor != 9 {
		t.Fatalf("down on short line: cursor = %d, want 9 (line 2 end)", ed.cursor)
	}
	if ed.goal != 5 {
		t.Fatalf("goal = %d, want 5", ed.goal)
	}
	if !ed.MoveDown() {
		t.Fatal("MoveDown to line 3 = false, want true")
	}
	if ed.cursor != 15 {
		t.Fatalf("down to long line: cursor = %d, want 15", ed.cursor)
	}
	if !ed.MoveUp() {
		t.Fatal("MoveUp to line 2 = false, want true")
	}
	if ed.cursor != 9 {
		t.Fatalf("up to short line: cursor = %d, want 9", ed.cursor)
	}
	if !ed.MoveUp() {
		t.Fatal("MoveUp to line 1 = false, want true")
	}
	if ed.cursor != 5 {
		t.Fatalf("up to first line: cursor = %d, want 5", ed.cursor)
	}
	if ed.MoveUp() {
		t.Fatal("MoveUp on first line should be no-op")
	}
	if ed.goal != 5 {
		t.Fatalf("goal after returning = %d, want 5", ed.goal)
	}
}

func TestEditorHorizontalMoveResetsGoal(t *testing.T) {
	ed := testEditor("abcdef\nxy\n1234567", 5)
	ed.MoveDown() // cursor 9 on line 2, goal 5
	ed.MoveLeft() // cursor 8 on line 2, goal reset
	if ed.goal != -1 {
		t.Fatalf("goal after MoveLeft = %d, want -1", ed.goal)
	}
	if !ed.MoveUp() {
		t.Fatal("MoveUp() = false, want true")
	}
	if ed.cursor != 1 {
		t.Fatalf("cursor = %d, want 1 (column 1 of first line)", ed.cursor)
	}
}

func TestEditorVerticalEdges(t *testing.T) {
	ed := testEditor("abc\ndef", 7)
	if ed.MoveDown() {
		t.Fatal("MoveDown on last line should be no-op")
	}
	if !ed.MoveUp() || ed.cursor != 3 {
		t.Fatalf("MoveUp from second line end: cursor = %d, want 3", ed.cursor)
	}
	if !ed.MoveDown() || ed.cursor != 7 {
		t.Fatalf("MoveDown from first line end: cursor = %d, want 7", ed.cursor)
	}
}

func TestEditorHomeEndAndKillCommands(t *testing.T) {
	ed := testEditor("one two three\nfour five", 10) // line 1 "one two three", cursor before "ree"
	if !ed.MoveHome() || ed.cursor != 0 {
		t.Fatalf("MoveHome: cursor = %d, want 0", ed.cursor)
	}
	if ed.MoveHome() {
		t.Fatal("MoveHome at line start should be no-op")
	}
	if !ed.MoveEnd() || ed.cursor != 13 {
		t.Fatalf("MoveEnd: cursor = %d, want 13", ed.cursor)
	}
	if ed.MoveEnd() {
		t.Fatal("MoveEnd at line end should be no-op")
	}

	// Ctrl+U clears only to the start of the current line.
	ed = testEditor("one two three\nfour five", 19)
	if !ed.ClearBeforeCursor() {
		t.Fatal("ClearBeforeCursor() = false, want true")
	}
	if got := ed.Value(); got != "one two three\nfive" || ed.cursor != 14 {
		t.Fatalf("after ClearBeforeCursor: value=%q cursor=%d, want %q/14", got, ed.cursor, "one two three\nfive")
	}
	if ed.ClearBeforeCursor() {
		t.Fatal("ClearBeforeCursor at line start should be no-op")
	}

	// Ctrl+K kills to the end of the current line only.
	ed = testEditor("one two three\nfour five", 4)
	if !ed.KillToEnd() {
		t.Fatal("KillToEnd() = false, want true")
	}
	if got := ed.Value(); got != "one \nfour five" || ed.cursor != 4 {
		t.Fatalf("after KillToEnd: value=%q cursor=%d", got, ed.cursor)
	}
	if ed.KillToEnd() {
		t.Fatal("KillToEnd at line end should be no-op")
	}
}

func TestEditorDeleteWordBack(t *testing.T) {
	ed := testEditor("hello world  ", 13)
	if !ed.DeleteWordBack() {
		t.Fatal("DeleteWordBack() = false, want true")
	}
	if got := ed.Value(); got != "hello " || ed.cursor != 6 {
		t.Fatalf("after DeleteWordBack: value=%q cursor=%d, want %q/6", got, ed.cursor, "hello ")
	}
	if !ed.DeleteWordBack() {
		t.Fatal("second DeleteWordBack() = false, want true")
	}
	if got := ed.Value(); got != "" || ed.cursor != 0 {
		t.Fatalf("after second DeleteWordBack: value=%q cursor=%d, want empty/0", got, ed.cursor)
	}
	if ed.DeleteWordBack() {
		t.Fatal("DeleteWordBack on empty line should be no-op")
	}

	ed = testEditor("hello world", 11)
	if !ed.DeleteWordBack() {
		t.Fatal("DeleteWordBack at end = false, want true")
	}
	if got := ed.Value(); got != "hello " || ed.cursor != 6 {
		t.Fatalf("after DeleteWordBack: value=%q cursor=%d, want %q/6", got, ed.cursor, "hello ")
	}

	// It does not cross a newline into the previous line.
	ed = testEditor("one\ntwo", 4)
	if ed.DeleteWordBack() {
		t.Fatal("DeleteWordBack at line start should be no-op")
	}
}

func TestEditorReset(t *testing.T) {
	ed := testEditor("hello\nworld", 5)
	ed.goal = 2
	ed.Reset()
	if got := ed.Value(); got != "" || ed.cursor != 0 || ed.goal != -1 {
		t.Fatalf("after reset: value=%q cursor=%d goal=%d", got, ed.cursor, ed.goal)
	}
	if ed.Backspace() || ed.Delete() || ed.MoveLeft() || ed.MoveRight() || ed.MoveUp() || ed.MoveDown() {
		t.Fatal("all movement/deletion on an empty editor should be no-ops")
	}
}
