// Package keys decodes raw terminal input into structured key events.
package keys

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const escSequenceTimeout = 50 * time.Millisecond

var pasteEndMarker = []byte("\x1b[201~")

type Kind int

const (
	KindIgnored Kind = iota
	KindRune
	KindPaste
	KindNewline
	KindSubmit
	KindBackspace
	KindDelete
	KindLeft
	KindRight
	KindUp
	KindDown
	KindHome
	KindEnd
	KindTab
	KindInterrupt
	KindDisconnect
	KindClearBeforeCursor
	KindKillToEnd
	KindDeleteWordBack
	KindInputEOF
	KindInputErr
)

// Event is one decoded terminal key or input event. Text holds the rune(s) or
// pasted text for KindRune/KindPaste.
type Event struct {
	Kind Kind
	Text string
	Err  error
}

type inputChunk struct {
	data []byte
	eof  bool
	err  error
}

type parseStatus int

const (
	parseComplete parseStatus = iota
	parseNeedMore
	parsePasteStart
)

// Decode converts raw terminal bytes from input into key events. A reader
// goroutine feeds a parser that understands UTF-8 input, legacy ANSI/SS3 keys,
// kitty CSI-u sequences, xterm modifyOtherKeys sequences, and bracketed paste.
func Decode(input io.Reader, events chan<- Event, done <-chan struct{}) {
	chunks := make(chan inputChunk, 8)
	go readInputChunks(bufio.NewReader(input), chunks, done)
	decodeKeyChunks(chunks, events, done)
}

func readInputChunks(input *bufio.Reader, chunks chan<- inputChunk, done <-chan struct{}) {
	defer close(chunks)

	buf := make([]byte, 256)
	for {
		n, err := input.Read(buf)
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			if !sendInputChunk(chunks, inputChunk{data: data}, done) {
				return
			}
		}
		if err != nil {
			chunk := inputChunk{}
			if errors.Is(err, io.EOF) {
				chunk.eof = true
			} else {
				chunk.err = err
			}
			sendInputChunk(chunks, chunk, done)
			return
		}
	}
}

func sendInputChunk(chunks chan<- inputChunk, chunk inputChunk, done <-chan struct{}) bool {
	select {
	case chunks <- chunk:
		return true
	case <-done:
		return false
	}
}

func decodeKeyChunks(chunks <-chan inputChunk, events chan<- Event, done <-chan struct{}) {
	var (
		pending      []byte
		chunkC       <-chan inputChunk = chunks
		chunksClosed bool
		pasteMode    bool
		pasteBuf     []byte
		escTimer     *time.Timer
		escC         <-chan time.Time
	)

	defer func() {
		if escTimer != nil {
			escTimer.Stop()
		}
	}()

	startEscTimer := func() {
		if escC != nil {
			return
		}
		if escTimer == nil {
			escTimer = time.NewTimer(escSequenceTimeout)
		} else {
			escTimer.Reset(escSequenceTimeout)
		}
		escC = escTimer.C
	}
	stopEscTimer := func() {
		if escTimer != nil {
			if !escTimer.Stop() {
				select {
				case <-escTimer.C:
				default:
				}
			}
		}
		escC = nil
	}

	for {
		// Drain every complete event currently buffered in pending.
		for {
			if pasteMode {
				if idx := bytes.Index(pending, pasteEndMarker); idx >= 0 {
					pasteBuf = append(pasteBuf, pending[:idx]...)
					if len(pasteBuf) > 0 {
						if !sendKeyEvent(events, Event{Kind: KindPaste, Text: string(pasteBuf)}, done) {
							return
						}
					}
					pending = pending[idx+len(pasteEndMarker):]
					pasteBuf = pasteBuf[:0]
					pasteMode = false
					continue
				}

				// Hold back a possible prefix of the end marker split across chunks.
				keep := suffixPrefixLen(pending, pasteEndMarker)
				if n := len(pending) - keep; n > 0 {
					pasteBuf = append(pasteBuf, pending[:n]...)
					copy(pending, pending[n:])
					pending = pending[:keep]
				}

				if chunksClosed {
					pasteBuf = append(pasteBuf, pending...)
					pending = nil
					if len(pasteBuf) > 0 {
						if !sendKeyEvent(events, Event{Kind: KindPaste, Text: string(pasteBuf)}, done) {
							return
						}
					}
					pasteBuf = pasteBuf[:0]
					pasteMode = false
					continue
				}
				break
			}

			if len(pending) == 0 {
				if chunksClosed {
					sendKeyEvent(events, Event{Kind: KindInputEOF}, done)
					return
				}
				break
			}

			event, consumed, status := parseNextKey(pending, chunksClosed)
			switch status {
			case parseComplete:
				pending = pending[consumed:]
				stopEscTimer()
				if event.Kind != KindIgnored {
					if !sendKeyEvent(events, event, done) {
						return
					}
				}
				continue
			case parsePasteStart:
				pending = pending[consumed:]
				stopEscTimer()
				pasteMode = true
				pasteBuf = pasteBuf[:0]
				continue
			case parseNeedMore:
				if pending[0] == 0x1b {
					startEscTimer()
				}
			}
			break
		}

		select {
		case chunk, ok := <-chunkC:
			if !ok {
				chunksClosed = true
				chunkC = nil
				continue
			}
			if chunk.err != nil {
				sendKeyEvent(events, Event{Kind: KindInputErr, Err: chunk.err}, done)
				return
			}
			if chunk.eof {
				chunksClosed = true
				chunkC = nil
				continue
			}
			pending = append(pending, chunk.data...)

		case <-escC:
			escC = nil
			// A lone Escape that did not start a complete sequence in time is
			// ignored. Any bytes that follow are parsed normally.
			if len(pending) > 0 && pending[0] == 0x1b {
				pending = pending[1:]
			}

		case <-done:
			return
		}
	}
}

func sendKeyEvent(events chan<- Event, event Event, done <-chan struct{}) bool {
	select {
	case events <- event:
		return true
	case <-done:
		return false
	}
}

func suffixPrefixLen(data, marker []byte) int {
	max := len(marker) - 1
	if len(data) < max {
		max = len(data)
	}
	for n := max; n > 0; n-- {
		if bytes.Equal(data[len(data)-n:], marker[:n]) {
			return n
		}
	}
	return 0
}

// parseNextKey parses at most one key from buf. It returns the event, how many
// bytes were consumed, and whether more input is required.
func parseNextKey(buf []byte, eof bool) (Event, int, parseStatus) {
	if len(buf) == 0 {
		return Event{}, 0, parseNeedMore
	}

	b := buf[0]
	if b == 0x1b {
		if len(buf) == 1 {
			if eof {
				return Event{Kind: KindIgnored}, 1, parseComplete
			}
			return Event{}, 0, parseNeedMore
		}

		switch buf[1] {
		case '[':
			for i := 2; i < len(buf); i++ {
				c := buf[i]
				if c >= 0x40 && c <= 0x7e {
					seq := string(buf[2 : i+1])
					if seq == "200~" {
						return Event{}, i + 1, parsePasteStart
					}
					return decodeCSI(seq), i + 1, parseComplete
				}
				if c < 0x20 || c > 0x3f {
					// Malformed CSI: drop the introducer and let the rest be
					// handled as ordinary input.
					return Event{Kind: KindIgnored}, 2, parseComplete
				}
			}
			if eof {
				return Event{Kind: KindIgnored}, len(buf), parseComplete
			}
			return Event{}, 0, parseNeedMore

		case 'O':
			if len(buf) < 3 {
				if eof {
					return Event{Kind: KindIgnored}, len(buf), parseComplete
				}
				return Event{}, 0, parseNeedMore
			}
			return decodeSS3(buf[2]), 3, parseComplete

		case '\r', '\n':
			// Typically Alt+Enter; treat it as a newline like Enter.
			return Event{Kind: KindNewline}, 2, parseComplete

		case 0x7f, 0x08:
			return Event{Kind: KindDeleteWordBack}, 2, parseComplete
		}

		// Alt+<key> sequences are ignored rather than leaking their bytes into
		// the message buffer.
		if buf[1] < 0x80 {
			return Event{Kind: KindIgnored}, 2, parseComplete
		}
		if !utf8.FullRune(buf[1:]) {
			if eof {
				return Event{Kind: KindIgnored}, len(buf), parseComplete
			}
			return Event{}, 0, parseNeedMore
		}
		_, size := utf8.DecodeRune(buf[1:])
		return Event{Kind: KindIgnored}, 1 + size, parseComplete
	}

	if b < 0x20 || b == 0x7f {
		return controlKey(b), 1, parseComplete
	}
	if b < 0x80 {
		return Event{Kind: KindRune, Text: string(rune(b))}, 1, parseComplete
	}

	if !utf8.FullRune(buf) {
		if eof {
			return Event{Kind: KindIgnored}, len(buf), parseComplete
		}
		return Event{}, 0, parseNeedMore
	}
	r, size := utf8.DecodeRune(buf)
	if r == utf8.RuneError && size == 1 {
		return Event{Kind: KindIgnored}, 1, parseComplete
	}
	return Event{Kind: KindRune, Text: string(r)}, size, parseComplete
}

func controlKey(b byte) Event {
	switch b {
	case '\r':
		return Event{Kind: KindNewline}
	case '\n':
		return Event{Kind: KindSubmit}
	case 0x03:
		return Event{Kind: KindInterrupt}
	case 0x04:
		return Event{Kind: KindDisconnect}
	case 0x7f, 0x08:
		return Event{Kind: KindBackspace}
	case '\t':
		return Event{Kind: KindTab}
	case 0x01:
		return Event{Kind: KindHome}
	case 0x05:
		return Event{Kind: KindEnd}
	case 0x02:
		return Event{Kind: KindLeft}
	case 0x06:
		return Event{Kind: KindRight}
	case 0x0b:
		return Event{Kind: KindKillToEnd}
	case 0x15:
		return Event{Kind: KindClearBeforeCursor}
	case 0x17:
		return Event{Kind: KindDeleteWordBack}
	default:
		return Event{Kind: KindIgnored}
	}
}

func decodeSS3(final byte) Event {
	switch final {
	case 'A':
		return Event{Kind: KindUp}
	case 'B':
		return Event{Kind: KindDown}
	case 'C':
		return Event{Kind: KindRight}
	case 'D':
		return Event{Kind: KindLeft}
	case 'H':
		return Event{Kind: KindHome}
	case 'F':
		return Event{Kind: KindEnd}
	default:
		return Event{Kind: KindIgnored}
	}
}

func decodeCSI(seq string) Event {
	if seq == "" {
		return Event{Kind: KindIgnored}
	}
	final := seq[len(seq)-1]
	raw := seq[:len(seq)-1]

	var params []string
	if raw != "" {
		params = strings.Split(raw, ";")
	}

	switch final {
	case 'A':
		return Event{Kind: KindUp}
	case 'B':
		return Event{Kind: KindDown}
	case 'C':
		return Event{Kind: KindRight}
	case 'D':
		return Event{Kind: KindLeft}
	case 'H':
		return Event{Kind: KindHome}
	case 'F':
		return Event{Kind: KindEnd}
	case 'u':
		return decodeCSIu(params)
	case '~':
		return decodeCSITilde(params)
	default:
		return Event{Kind: KindIgnored}
	}
}

func decodeCSIu(params []string) Event {
	if len(params) == 0 {
		return Event{Kind: KindIgnored}
	}

	// xterm modifyOtherKeys alternate format: CSI 27 ; modifier ; key u
	if len(params) >= 3 {
		if first, ok := leadingInt(params[0]); ok && first == 27 {
			mods, _ := parseModifierField(params[1])
			code, ok := leadingInt(params[2])
			if !ok {
				return Event{Kind: KindIgnored}
			}
			return csiKeyEvent(code, mods, "")
		}
	}

	code, ok := leadingInt(params[0])
	if !ok {
		return Event{Kind: KindIgnored}
	}

	mods, eventType := 1, 1
	if len(params) >= 2 {
		mods, eventType = parseModifierField(params[1])
	}
	if eventType == 3 {
		return Event{Kind: KindIgnored}
	}

	text := ""
	if len(params) >= 3 {
		text = decodeCSIText(params[2])
	}
	return csiKeyEvent(code, mods, text)
}

func decodeCSITilde(params []string) Event {
	if len(params) == 0 {
		return Event{Kind: KindIgnored}
	}
	first, ok := leadingInt(params[0])
	if !ok {
		return Event{Kind: KindIgnored}
	}

	// xterm modifyOtherKeys format: CSI 27 ; modifier ; key ~
	if first == 27 && len(params) >= 3 {
		mods, _ := parseModifierField(params[1])
		code, ok := leadingInt(params[2])
		if !ok {
			return Event{Kind: KindIgnored}
		}
		return csiKeyEvent(code, mods, "")
	}

	mods, eventType := 1, 1
	if len(params) >= 2 {
		mods, eventType = parseModifierField(params[1])
	}
	if eventType == 3 {
		return Event{Kind: KindIgnored}
	}

	switch first {
	case 1, 7:
		return Event{Kind: KindHome}
	case 3:
		return Event{Kind: KindDelete}
	case 4, 8:
		return Event{Kind: KindEnd}
	case 13, 57414:
		// With no modifier parameter, CSI 13~ is F3, not Enter.
		if len(params) >= 2 {
			return csiKeyEvent(first, mods, "")
		}
		return Event{Kind: KindIgnored}
	default:
		return Event{Kind: KindIgnored}
	}
}

func parseModifierField(raw string) (mods, eventType int) {
	mods, eventType = 1, 1
	if raw == "" {
		return mods, eventType
	}
	parts := strings.SplitN(raw, ":", 2)
	if n, ok := parseInt(parts[0]); ok && n >= 1 {
		mods = n
	}
	if len(parts) == 2 {
		if n, ok := parseInt(parts[1]); ok && n >= 1 {
			eventType = n
		}
	}
	return mods, eventType
}

func decodeCSIText(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, part := range strings.Split(raw, ":") {
		code, ok := leadingInt(part)
		if !ok || code <= 0 || code > unicode.MaxRune {
			continue
		}
		b.WriteRune(rune(code))
	}
	return b.String()
}

func leadingInt(raw string) (int, bool) {
	if i := strings.IndexByte(raw, ':'); i >= 0 {
		raw = raw[:i]
	}
	return parseInt(raw)
}

func parseInt(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// csiKeyEvent translates a decoded key code plus modifier bitmask (1 + Shift,
// Alt, Ctrl, Super, ...) into an editor action. Caps/Num lock bits are ignored.
func csiKeyEvent(code, mods int, text string) Event {
	bits := mods - 1
	if bits < 0 {
		bits = 0
	}
	shift := bits&1 != 0
	alt := bits&2 != 0
	ctrl := bits&4 != 0
	super := bits&8 != 0

	switch code {
	case 13, 57414: // Enter / keypad Enter
		if ctrl {
			return Event{Kind: KindSubmit}
		}
		return Event{Kind: KindNewline}
	case 27: // Escape
		return Event{Kind: KindIgnored}
	case 127, 8: // Backspace
		if ctrl || alt {
			return Event{Kind: KindDeleteWordBack}
		}
		return Event{Kind: KindBackspace}
	case 9: // Tab
		if shift || ctrl {
			return Event{Kind: KindIgnored}
		}
		return Event{Kind: KindTab}
	case 32: // Space
		if ctrl || alt || super {
			return Event{Kind: KindIgnored}
		}
		return Event{Kind: KindRune, Text: " "}
	case 57350, 57417: // Left / KP_Left
		return Event{Kind: KindLeft}
	case 57351, 57418: // Right / KP_Right
		return Event{Kind: KindRight}
	case 57352, 57419: // Up / KP_Up
		return Event{Kind: KindUp}
	case 57353, 57420: // Down / KP_Down
		return Event{Kind: KindDown}
	case 57356, 57423: // Home / KP_Home
		return Event{Kind: KindHome}
	case 57357, 57424: // End / KP_End
		return Event{Kind: KindEnd}
	case 57349, 57426: // Delete / KP_Delete
		return Event{Kind: KindDelete}
	}

	if ctrl {
		return controlChord(code)
	}
	if alt || super {
		return Event{Kind: KindIgnored}
	}
	if text != "" {
		return Event{Kind: KindRune, Text: text}
	}
	if code < 32 || code == 127 || code > unicode.MaxRune {
		return Event{Kind: KindIgnored}
	}

	r := rune(code)
	if shift && r >= 'a' && r <= 'z' {
		r -= 'a' - 'A'
	}
	return Event{Kind: KindRune, Text: string(r)}
}

func controlChord(code int) Event {
	if code < 0 || code > unicode.MaxRune {
		return Event{Kind: KindIgnored}
	}
	switch unicode.ToLower(rune(code)) {
	case 'a':
		return Event{Kind: KindHome}
	case 'b':
		return Event{Kind: KindLeft}
	case 'c':
		return Event{Kind: KindInterrupt}
	case 'd':
		return Event{Kind: KindDisconnect}
	case 'e':
		return Event{Kind: KindEnd}
	case 'f':
		return Event{Kind: KindRight}
	case 'h':
		return Event{Kind: KindBackspace}
	case 'j':
		return Event{Kind: KindSubmit}
	case 'k':
		return Event{Kind: KindKillToEnd}
	case 'm':
		return Event{Kind: KindNewline}
	case 'u':
		return Event{Kind: KindClearBeforeCursor}
	case 'w':
		return Event{Kind: KindDeleteWordBack}
	default:
		return Event{Kind: KindIgnored}
	}
}
