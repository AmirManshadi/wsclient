package main

import "testing"

func testEditor(text string, cursor int) editor {
	return editor{text: []rune(text), cursor: cursor, goal: -1}
}

func TestEditorInsertTextNormalizesInput(t *testing.T) {
	ed := testEditor("", 0)
	if !ed.insertText("a\r\nb\rc\td\x07e\xff") {
		t.Fatal("insertText() = false, want true")
	}
	want := "a\nb\nc    de"
	if got := ed.value(); got != want {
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
	ed.moveLeft()
	ed.moveLeft() // cursor between "e" and "l"
	if !ed.insertText("l") {
		t.Fatal("insertText() = false, want true")
	}
	if got := ed.value(); got != "hello" {
		t.Fatalf("value = %q, want hello", got)
	}
	if ed.cursor != 3 {
		t.Fatalf("cursor = %d, want 3", ed.cursor)
	}
}

func TestEditorNewlineAndTab(t *testing.T) {
	ed := testEditor("ab", 1)
	if !ed.insertNewline() {
		t.Fatal("insertNewline() = false, want true")
	}
	if got := ed.value(); got != "a\nb" {
		t.Fatalf("value after newline = %q, want %q", got, "a\nb")
	}
	if ed.cursor != 2 {
		t.Fatalf("cursor after newline = %d, want 2", ed.cursor)
	}
	if !ed.insertTab() {
		t.Fatal("insertTab() = false, want true")
	}
	if got := ed.value(); got != "a\n    b" {
		t.Fatalf("value after tab = %q, want %q", got, "a\n    b")
	}
	if ed.cursor != 6 {
		t.Fatalf("cursor after tab = %d, want 6", ed.cursor)
	}
}

func TestEditorBackspaceAndDelete(t *testing.T) {
	ed := testEditor("abc", 2)
	if !ed.backspace() {
		t.Fatal("backspace() = false, want true")
	}
	if got := ed.value(); got != "ac" || ed.cursor != 1 {
		t.Fatalf("after backspace: value=%q cursor=%d, want ac/1", got, ed.cursor)
	}
	if !ed.delete() {
		t.Fatal("delete() = false, want true")
	}
	if got := ed.value(); got != "a" || ed.cursor != 1 {
		t.Fatalf("after delete: value=%q cursor=%d, want a/1", got, ed.cursor)
	}
	if ed.delete() {
		t.Fatal("delete at end should be a no-op")
	}
	if !ed.backspace() {
		t.Fatal("backspace() = false, want true")
	}
	if got := ed.value(); got != "" || ed.cursor != 0 {
		t.Fatalf("after final backspace: value=%q cursor=%d, want empty/0", got, ed.cursor)
	}
	if ed.delete() || ed.backspace() {
		t.Fatal("boundary delete/backspace should be no-ops")
	}
}

func TestEditorHorizontalMovement(t *testing.T) {
	ed := testEditor("abc", 0)
	if ed.moveLeft() {
		t.Fatal("moveLeft at start should be no-op")
	}
	if !ed.moveRight() || ed.cursor != 1 {
		t.Fatalf("moveRight cursor = %d, want 1", ed.cursor)
	}
	if !ed.moveRight() || !ed.moveRight() || ed.cursor != 3 {
		t.Fatalf("moveRight cursor = %d, want 3", ed.cursor)
	}
	if ed.moveRight() {
		t.Fatal("moveRight at end should be no-op")
	}
	if !ed.moveLeft() || ed.cursor != 2 {
		t.Fatalf("moveLeft cursor = %d, want 2", ed.cursor)
	}
}

func TestEditorVerticalMovementKeepsGoalColumn(t *testing.T) {
	//                 012345 6 78 9 0123456
	ed := testEditor("abcdef\nxy\n1234567", 5)
	if !ed.moveDown() {
		t.Fatal("moveDown from line 1 = false, want true")
	}
	if ed.cursor != 9 {
		t.Fatalf("down on short line: cursor = %d, want 9 (line 2 end)", ed.cursor)
	}
	if ed.goal != 5 {
		t.Fatalf("goal = %d, want 5", ed.goal)
	}
	if !ed.moveDown() {
		t.Fatal("moveDown to line 3 = false, want true")
	}
	if ed.cursor != 15 {
		t.Fatalf("down to long line: cursor = %d, want 15", ed.cursor)
	}
	if !ed.moveUp() {
		t.Fatal("moveUp to line 2 = false, want true")
	}
	if ed.cursor != 9 {
		t.Fatalf("up to short line: cursor = %d, want 9", ed.cursor)
	}
	if !ed.moveUp() {
		t.Fatal("moveUp to line 1 = false, want true")
	}
	if ed.cursor != 5 {
		t.Fatalf("up to first line: cursor = %d, want 5", ed.cursor)
	}
	if ed.moveUp() {
		t.Fatal("moveUp on first line should be no-op")
	}
	if ed.goal != 5 {
		t.Fatalf("goal after returning = %d, want 5", ed.goal)
	}
}

func TestEditorHorizontalMoveResetsGoal(t *testing.T) {
	ed := testEditor("abcdef\nxy\n1234567", 5)
	ed.moveDown() // cursor 9 on line 2, goal 5
	ed.moveLeft() // cursor 8 on line 2, goal reset
	if ed.goal != -1 {
		t.Fatalf("goal after moveLeft = %d, want -1", ed.goal)
	}
	if !ed.moveUp() {
		t.Fatal("moveUp() = false, want true")
	}
	if ed.cursor != 1 {
		t.Fatalf("cursor = %d, want 1 (column 1 of first line)", ed.cursor)
	}
}

func TestEditorVerticalEdges(t *testing.T) {
	ed := testEditor("abc\ndef", 7)
	if ed.moveDown() {
		t.Fatal("moveDown on last line should be no-op")
	}
	if !ed.moveUp() || ed.cursor != 3 {
		t.Fatalf("moveUp from second line end: cursor = %d, want 3", ed.cursor)
	}
	if !ed.moveDown() || ed.cursor != 7 {
		t.Fatalf("moveDown from first line end: cursor = %d, want 7", ed.cursor)
	}
}

func TestEditorHomeEndAndKillCommands(t *testing.T) {
	ed := testEditor("one two three\nfour five", 10) // line 1 "one two three", cursor before "ree"
	if !ed.moveHome() || ed.cursor != 0 {
		t.Fatalf("moveHome: cursor = %d, want 0", ed.cursor)
	}
	if ed.moveHome() {
		t.Fatal("moveHome at line start should be no-op")
	}
	if !ed.moveEnd() || ed.cursor != 13 {
		t.Fatalf("moveEnd: cursor = %d, want 13", ed.cursor)
	}
	if ed.moveEnd() {
		t.Fatal("moveEnd at line end should be no-op")
	}

	// Ctrl+U clears only to the start of the current line.
	ed = testEditor("one two three\nfour five", 19)
	if !ed.clearBeforeCursor() {
		t.Fatal("clearBeforeCursor() = false, want true")
	}
	if got := ed.value(); got != "one two three\nfive" || ed.cursor != 14 {
		t.Fatalf("after clearBeforeCursor: value=%q cursor=%d, want %q/14", got, ed.cursor, "one two three\nfive")
	}
	if ed.clearBeforeCursor() {
		t.Fatal("clearBeforeCursor at line start should be no-op")
	}

	// Ctrl+K kills to the end of the current line only.
	ed = testEditor("one two three\nfour five", 4)
	if !ed.killToEnd() {
		t.Fatal("killToEnd() = false, want true")
	}
	if got := ed.value(); got != "one \nfour five" || ed.cursor != 4 {
		t.Fatalf("after killToEnd: value=%q cursor=%d", got, ed.cursor)
	}
	if ed.killToEnd() {
		t.Fatal("killToEnd at line end should be no-op")
	}
}

func TestEditorDeleteWordBack(t *testing.T) {
	ed := testEditor("hello world  ", 13)
	if !ed.deleteWordBack() {
		t.Fatal("deleteWordBack() = false, want true")
	}
	if got := ed.value(); got != "hello " || ed.cursor != 6 {
		t.Fatalf("after deleteWordBack: value=%q cursor=%d, want %q/6", got, ed.cursor, "hello ")
	}
	if !ed.deleteWordBack() {
		t.Fatal("second deleteWordBack() = false, want true")
	}
	if got := ed.value(); got != "" || ed.cursor != 0 {
		t.Fatalf("after second deleteWordBack: value=%q cursor=%d, want empty/0", got, ed.cursor)
	}
	if ed.deleteWordBack() {
		t.Fatal("deleteWordBack on empty line should be no-op")
	}

	ed = testEditor("hello world", 11)
	if !ed.deleteWordBack() {
		t.Fatal("deleteWordBack at end = false, want true")
	}
	if got := ed.value(); got != "hello " || ed.cursor != 6 {
		t.Fatalf("after deleteWordBack: value=%q cursor=%d, want %q/6", got, ed.cursor, "hello ")
	}

	// It does not cross a newline into the previous line.
	ed = testEditor("one\ntwo", 4)
	if ed.deleteWordBack() {
		t.Fatal("deleteWordBack at line start should be no-op")
	}
}

func TestEditorReset(t *testing.T) {
	ed := testEditor("hello\nworld", 5)
	ed.goal = 2
	ed.reset()
	if got := ed.value(); got != "" || ed.cursor != 0 || ed.goal != -1 {
		t.Fatalf("after reset: value=%q cursor=%d goal=%d", got, ed.cursor, ed.goal)
	}
	if ed.backspace() || ed.delete() || ed.moveLeft() || ed.moveRight() || ed.moveUp() || ed.moveDown() {
		t.Fatal("all movement/deletion on an empty editor should be no-ops")
	}
}
