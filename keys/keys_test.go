package keys

import (
	"io"
	"strings"
	"testing"
	"time"
)

type keyWant struct {
	Kind Kind
	Text string
}

func runeKey(text string) keyWant { return keyWant{Kind: KindRune, Text: text} }
func kindKey(kind Kind) keyWant   { return keyWant{Kind: kind} }

func collectKeys(t *testing.T, r io.Reader) []Event {
	t.Helper()

	events := make(chan Event, 512)
	done := make(chan struct{})
	defer close(done)
	go Decode(r, events, done)

	var got []Event
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case event := <-events:
			switch event.Kind {
			case KindInputEOF:
				return got
			case KindInputErr:
				t.Fatalf("Decode() input error = %v", event.Err)
			}
			got = append(got, event)
		case <-timeout.C:
			t.Fatalf("timed out waiting for key events; got %v", formatKeyEvents(got))
		}
	}
}

func formatKeyEvents(events []Event) []keyWant {
	out := make([]keyWant, len(events))
	for i, event := range events {
		out[i] = keyWant{Kind: event.Kind, Text: event.Text}
	}
	return out
}

func assertKeys(t *testing.T, got []Event, want ...keyWant) {
	t.Helper()
	gotWant := formatKeyEvents(got)
	if len(gotWant) != len(want) {
		t.Fatalf("got %d key events %v, want %d %v", len(gotWant), gotWant, len(want), want)
	}
	for i := range want {
		if gotWant[i] != want[i] {
			t.Fatalf("event %d = %v, want %v (all events: %v)", i, gotWant[i], want[i], gotWant)
		}
	}
}

func TestDecodeKeysBasicTextAndControls(t *testing.T) {
	got := collectKeys(t, strings.NewReader("aé界\r\nb\x7f\x08\x1b[3~\x03\x04"))
	assertKeys(t, got,
		runeKey("a"),
		runeKey("é"),
		runeKey("界"),
		kindKey(KindNewline),
		kindKey(KindSubmit),
		runeKey("b"),
		kindKey(KindBackspace),
		kindKey(KindBackspace),
		kindKey(KindDelete),
		kindKey(KindInterrupt),
		kindKey(KindDisconnect),
	)
}

func TestDecodeKeysNavigationSequences(t *testing.T) {
	input := "\x1b[A\x1b[B\x1b[C\x1b[D" +
		"\x1bOA\x1bOB\x1bOC\x1bOD" +
		"\x1b[H\x1b[F\x1bOH\x1bOF" +
		"\x1b[1~\x1b[4~\x1b[7~\x1b[8~" +
		"\x1b[1;5C\x1b[1;2D" +
		"\x1b[5~\x1b[2~\x1b[Z\x1b[I\x1b[O"

	got := collectKeys(t, strings.NewReader(input))
	assertKeys(t, got,
		kindKey(KindUp), kindKey(KindDown), kindKey(KindRight), kindKey(KindLeft),
		kindKey(KindUp), kindKey(KindDown), kindKey(KindRight), kindKey(KindLeft),
		kindKey(KindHome), kindKey(KindEnd), kindKey(KindHome), kindKey(KindEnd),
		kindKey(KindHome), kindKey(KindEnd), kindKey(KindHome), kindKey(KindEnd),
		kindKey(KindRight), kindKey(KindLeft),
	)
}

func TestDecodeKeysCtrlEnterSequences(t *testing.T) {
	input := "\x1b[13;5u" + // kitty Ctrl+Enter
		"\x1b[13;2u" + // kitty Shift+Enter
		"\x1b[13;6u" + // kitty Ctrl+Shift+Enter
		"\x1b[13;69u" + // kitty Ctrl+Enter with CapsLock bit (5 + 64)
		"\x1b[13u" + // kitty Enter
		"\x1b[13;1u" + // kitty Enter with explicit modifier
		"\x1b[13;5:1u" + // explicit press event
		"\x1b[13;5:3u" + // release event: ignored
		"\x1b[13;7u" + // Ctrl+Alt+Enter
		"\x1b[57414;5u" + // keypad Ctrl+Enter
		"\x1b[57414u" + // keypad Enter
		"\x1b[27;5;13~" + // xterm modifyOtherKeys Ctrl+Enter
		"\x1b[27;2;13~" + // xterm modifyOtherKeys Shift+Enter
		"\x1b[27;6;13~" + // xterm Ctrl+Shift+Enter
		"\x1b[27;5;13u" + // alternate CSI-u ordering
		"\x1b[13;5~" + // alternate tilde ordering
		"\x1b[13~" + // F3, ignored
		"\x1b[13;2~" // Enter with modifier in tilde form

	got := collectKeys(t, strings.NewReader(input))
	assertKeys(t, got,
		kindKey(KindSubmit),
		kindKey(KindNewline),
		kindKey(KindSubmit),
		kindKey(KindSubmit),
		kindKey(KindNewline),
		kindKey(KindNewline),
		kindKey(KindSubmit),
		kindKey(KindSubmit),
		kindKey(KindSubmit),
		kindKey(KindNewline),
		kindKey(KindSubmit),
		kindKey(KindNewline),
		kindKey(KindSubmit),
		kindKey(KindSubmit),
		kindKey(KindSubmit),
		kindKey(KindNewline),
	)
}

func TestDecodeKeysKittyTextAndControlKeys(t *testing.T) {
	input := "\x1b[99;5u\x1b[99;133u\x1b[100;5u" + // Ctrl+C, Ctrl+C+NumLock, Ctrl+D
		"\x1b[97;5u\x1b[101;5u\x1b[117;5u\x1b[107;5u\x1b[119;5u" + // Ctrl+A/E/U/K/W
		"\x1b[106;5u\x1b[109;5u\x1b[104;5u\x1b[98;5u\x1b[102;5u" + // Ctrl+J/M/H/B/F
		"\x1b[97;1;97u\x1b[97;2;65u\x1b[97;2u\x1b[97;1:2u" + // a, Shift+a, Shift+a fallback, repeat
		"\x1b[0;;229u\x1b[229:97;1;229:97u" + // composed text and multi-codepoint text
		"\x1b[97;1:3u\x1b[27u\x1b[27;5u" + // release, Esc, Ctrl+Esc: ignored
		"\x1b[32;1;32u\x1b[9;1;9u\x1b[9;2u" + // space, tab, Shift+Tab (ignored)
		"\x1b[127;1u\x1b[127;5u" + // backspace, Ctrl+Backspace
		"\x1b[57350;1u\x1b[57351u\x1b[57352;6u\x1b[57353u" + // Left, Right, Ctrl+Shift+Up, Down
		"\x1b[57356u\x1b[57357u\x1b[57349u" // Home, End, Delete

	got := collectKeys(t, strings.NewReader(input))
	assertKeys(t, got,
		kindKey(KindInterrupt),
		kindKey(KindInterrupt),
		kindKey(KindDisconnect),
		kindKey(KindHome),
		kindKey(KindEnd),
		kindKey(KindClearBeforeCursor),
		kindKey(KindKillToEnd),
		kindKey(KindDeleteWordBack),
		kindKey(KindSubmit),
		kindKey(KindNewline),
		kindKey(KindBackspace),
		kindKey(KindLeft),
		kindKey(KindRight),
		runeKey("a"),
		runeKey("A"),
		runeKey("A"),
		runeKey("a"),
		runeKey("å"),
		runeKey("åa"),
		runeKey(" "),
		kindKey(KindTab),
		kindKey(KindBackspace),
		kindKey(KindDeleteWordBack),
		kindKey(KindLeft),
		kindKey(KindRight),
		kindKey(KindUp),
		kindKey(KindDown),
		kindKey(KindHome),
		kindKey(KindEnd),
		kindKey(KindDelete),
	)
}

func TestDecodeKeysXtermModifyOtherKeys(t *testing.T) {
	input := "\x1b[27;2;87~\x1b[27;2;97~\x1b[27;2;126~" + // Shift+W, Shift+a, Shift+` (shifted code)
		"\x1b[27;2;126u\x1b[87;2u" + // alternate ordering, base W with Shift
		"\x1b[27;3;97~\x1b[27;9;97~" + // Alt+a, Super+a (modifier 9 = 1+8): ignored
		"\x1b[99;6u\x1b[97;7u" + // Ctrl+Shift+C, Ctrl+Alt+A
		"\x1b[127;2u\x1b[127;6u" + // Shift+Backspace, Ctrl+Shift+Backspace
		"\x1b[27;3;127~\x1b[27;5;127~" + // Alt/Ctrl+Backspace
		"\x1b[3;5~\x1b[8;5~\x1b[4;2~" + // Ctrl+Delete, Ctrl+End, Shift+End
		"\x1b\r\x1b\n\x1b\x7f" // Alt+Enter (CR and LF forms), Alt+Backspace

	got := collectKeys(t, strings.NewReader(input))
	assertKeys(t, got,
		runeKey("W"),
		runeKey("A"),
		runeKey("~"),
		runeKey("~"),
		runeKey("W"),
		kindKey(KindInterrupt),
		kindKey(KindHome),
		kindKey(KindBackspace),
		kindKey(KindDeleteWordBack),
		kindKey(KindDeleteWordBack),
		kindKey(KindDeleteWordBack),
		kindKey(KindDelete),
		kindKey(KindEnd),
		kindKey(KindEnd),
		kindKey(KindNewline),
		kindKey(KindNewline),
		kindKey(KindDeleteWordBack),
	)
}

func TestDecodeKeysBracketedPaste(t *testing.T) {
	input := "a\x1b[200~hello\r\nworld\t!\x1b[201~b\x1b[200~\x1b[201~c"
	got := collectKeys(t, strings.NewReader(input))
	assertKeys(t, got,
		runeKey("a"),
		keyWant{Kind: KindPaste, Text: "hello\r\nworld\t!"},
		runeKey("b"),
		runeKey("c"),
	)
}

type chunkedReader struct {
	chunks []struct {
		data  string
		delay time.Duration
	}
	pending []byte
}

func TestDecodeKeysAcrossInputChunks(t *testing.T) {
	r := &chunkedReader{chunks: []struct {
		data  string
		delay time.Duration
	}{
		{data: "\x1b"},
		{data: "[A\x1b[13;5u\x1b[200~paste"},
		{data: "d\r\nline\x1b[20"},
		{data: "1~"},
		{data: "z"},
	}}

	got := collectKeys(t, r)
	assertKeys(t, got,
		kindKey(KindUp),
		kindKey(KindSubmit),
		keyWant{Kind: KindPaste, Text: "pasted\r\nline"},
		runeKey("z"),
	)
}

func TestDecodeKeysLoneEscapeTimesOut(t *testing.T) {
	r := &chunkedReader{chunks: []struct {
		data  string
		delay time.Duration
	}{
		{data: "\x1b"},
		{data: "[A", delay: 4 * escSequenceTimeout},
	}}

	got := collectKeys(t, r)
	assertKeys(t, got,
		runeKey("["),
		runeKey("A"),
	)
}

func TestDecodeKeysStandaloneEscapeAtEOF(t *testing.T) {
	got := collectKeys(t, strings.NewReader("hi\x1b"))
	assertKeys(t, got, runeKey("h"), runeKey("i"))
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if len(r.pending) == 0 {
		if len(r.chunks) == 0 {
			return 0, io.EOF
		}
		next := r.chunks[0]
		r.chunks = r.chunks[1:]
		if next.delay > 0 {
			time.Sleep(next.delay)
		}
		r.pending = []byte(next.data)
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
