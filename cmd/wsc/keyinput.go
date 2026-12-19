package main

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

type keyKind int

const (
	keyIgnored keyKind = iota
	keyRune
	keyPaste
	keyNewline
	keySubmit
	keyBackspace
	keyDelete
	keyLeft
	keyRight
	keyUp
	keyDown
	keyHome
	keyEnd
	keyTab
	keyInterrupt
	keyDisconnect
	keyClearBeforeCursor
	keyKillToEnd
	keyDeleteWordBack
	keyInputEOF
	keyInputErr
)

type keyEvent struct {
	kind keyKind
	text string
	err  error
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

// decodeKeys converts raw terminal bytes into key events. A small reader
// goroutine feeds a parser that understands UTF-8 input, legacy ANSI/SS3 keys,
// kitty CSI-u sequences, xterm modifyOtherKeys sequences, and bracketed paste.
func decodeKeys(input *bufio.Reader, events chan<- keyEvent, done <-chan struct{}) {
	chunks := make(chan inputChunk, 8)
	go readInputChunks(input, chunks, done)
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

func decodeKeyChunks(chunks <-chan inputChunk, events chan<- keyEvent, done <-chan struct{}) {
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
						if !sendKeyEvent(events, keyEvent{kind: keyPaste, text: string(pasteBuf)}, done) {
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
						if !sendKeyEvent(events, keyEvent{kind: keyPaste, text: string(pasteBuf)}, done) {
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
					sendKeyEvent(events, keyEvent{kind: keyInputEOF}, done)
					return
				}
				break
			}

			event, consumed, status := parseNextKey(pending, chunksClosed)
			switch status {
			case parseComplete:
				pending = pending[consumed:]
				stopEscTimer()
				if event.kind != keyIgnored {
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
				sendKeyEvent(events, keyEvent{kind: keyInputErr, err: chunk.err}, done)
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

func sendKeyEvent(events chan<- keyEvent, event keyEvent, done <-chan struct{}) bool {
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
func parseNextKey(buf []byte, eof bool) (keyEvent, int, parseStatus) {
	if len(buf) == 0 {
		return keyEvent{}, 0, parseNeedMore
	}

	b := buf[0]
	if b == 0x1b {
		if len(buf) == 1 {
			if eof {
				return keyEvent{kind: keyIgnored}, 1, parseComplete
			}
			return keyEvent{}, 0, parseNeedMore
		}

		switch buf[1] {
		case '[':
			for i := 2; i < len(buf); i++ {
				c := buf[i]
				if c >= 0x40 && c <= 0x7e {
					seq := string(buf[2 : i+1])
					if seq == "200~" {
						return keyEvent{}, i + 1, parsePasteStart
					}
					return decodeCSI(seq), i + 1, parseComplete
				}
				if c < 0x20 || c > 0x3f {
					// Malformed CSI: drop the introducer and let the rest be
					// handled as ordinary input.
					return keyEvent{kind: keyIgnored}, 2, parseComplete
				}
			}
			if eof {
				return keyEvent{kind: keyIgnored}, len(buf), parseComplete
			}
			return keyEvent{}, 0, parseNeedMore

		case 'O':
			if len(buf) < 3 {
				if eof {
					return keyEvent{kind: keyIgnored}, len(buf), parseComplete
				}
				return keyEvent{}, 0, parseNeedMore
			}
			return decodeSS3(buf[2]), 3, parseComplete

		case '\r', '\n':
			// Typically Alt+Enter; treat it as a newline like Enter.
			return keyEvent{kind: keyNewline}, 2, parseComplete

		case 0x7f, 0x08:
			return keyEvent{kind: keyDeleteWordBack}, 2, parseComplete
		}

		// Alt+<key> sequences are ignored rather than leaking their bytes into
		// the message buffer.
		if buf[1] < 0x80 {
			return keyEvent{kind: keyIgnored}, 2, parseComplete
		}
		if !utf8.FullRune(buf[1:]) {
			if eof {
				return keyEvent{kind: keyIgnored}, len(buf), parseComplete
			}
			return keyEvent{}, 0, parseNeedMore
		}
		_, size := utf8.DecodeRune(buf[1:])
		return keyEvent{kind: keyIgnored}, 1 + size, parseComplete
	}

	if b < 0x20 || b == 0x7f {
		return controlKey(b), 1, parseComplete
	}
	if b < 0x80 {
		return keyEvent{kind: keyRune, text: string(rune(b))}, 1, parseComplete
	}

	if !utf8.FullRune(buf) {
		if eof {
			return keyEvent{kind: keyIgnored}, len(buf), parseComplete
		}
		return keyEvent{}, 0, parseNeedMore
	}
	r, size := utf8.DecodeRune(buf)
	if r == utf8.RuneError && size == 1 {
		return keyEvent{kind: keyIgnored}, 1, parseComplete
	}
	return keyEvent{kind: keyRune, text: string(r)}, size, parseComplete
}

func controlKey(b byte) keyEvent {
	switch b {
	case '\r':
		return keyEvent{kind: keyNewline}
	case '\n':
		return keyEvent{kind: keySubmit}
	case 0x03:
		return keyEvent{kind: keyInterrupt}
	case 0x04:
		return keyEvent{kind: keyDisconnect}
	case 0x7f, 0x08:
		return keyEvent{kind: keyBackspace}
	case '\t':
		return keyEvent{kind: keyTab}
	case 0x01:
		return keyEvent{kind: keyHome}
	case 0x05:
		return keyEvent{kind: keyEnd}
	case 0x02:
		return keyEvent{kind: keyLeft}
	case 0x06:
		return keyEvent{kind: keyRight}
	case 0x0b:
		return keyEvent{kind: keyKillToEnd}
	case 0x15:
		return keyEvent{kind: keyClearBeforeCursor}
	case 0x17:
		return keyEvent{kind: keyDeleteWordBack}
	default:
		return keyEvent{kind: keyIgnored}
	}
}

func decodeSS3(final byte) keyEvent {
	switch final {
	case 'A':
		return keyEvent{kind: keyUp}
	case 'B':
		return keyEvent{kind: keyDown}
	case 'C':
		return keyEvent{kind: keyRight}
	case 'D':
		return keyEvent{kind: keyLeft}
	case 'H':
		return keyEvent{kind: keyHome}
	case 'F':
		return keyEvent{kind: keyEnd}
	default:
		return keyEvent{kind: keyIgnored}
	}
}

func decodeCSI(seq string) keyEvent {
	if seq == "" {
		return keyEvent{kind: keyIgnored}
	}
	final := seq[len(seq)-1]
	raw := seq[:len(seq)-1]

	var params []string
	if raw != "" {
		params = strings.Split(raw, ";")
	}

	switch final {
	case 'A':
		return keyEvent{kind: keyUp}
	case 'B':
		return keyEvent{kind: keyDown}
	case 'C':
		return keyEvent{kind: keyRight}
	case 'D':
		return keyEvent{kind: keyLeft}
	case 'H':
		return keyEvent{kind: keyHome}
	case 'F':
		return keyEvent{kind: keyEnd}
	case 'u':
		return decodeCSIu(params)
	case '~':
		return decodeCSITilde(params)
	default:
		return keyEvent{kind: keyIgnored}
	}
}

func decodeCSIu(params []string) keyEvent {
	if len(params) == 0 {
		return keyEvent{kind: keyIgnored}
	}

	// xterm modifyOtherKeys alternate format: CSI 27 ; modifier ; key u
	if len(params) >= 3 {
		if first, ok := leadingInt(params[0]); ok && first == 27 {
			mods, _ := parseModifierField(params[1])
			code, ok := leadingInt(params[2])
			if !ok {
				return keyEvent{kind: keyIgnored}
			}
			return csiKeyEvent(code, mods, "")
		}
	}

	code, ok := leadingInt(params[0])
	if !ok {
		return keyEvent{kind: keyIgnored}
	}

	mods, eventType := 1, 1
	if len(params) >= 2 {
		mods, eventType = parseModifierField(params[1])
	}
	if eventType == 3 {
		return keyEvent{kind: keyIgnored}
	}

	text := ""
	if len(params) >= 3 {
		text = decodeCSIText(params[2])
	}
	return csiKeyEvent(code, mods, text)
}

func decodeCSITilde(params []string) keyEvent {
	if len(params) == 0 {
		return keyEvent{kind: keyIgnored}
	}
	first, ok := leadingInt(params[0])
	if !ok {
		return keyEvent{kind: keyIgnored}
	}

	// xterm modifyOtherKeys format: CSI 27 ; modifier ; key ~
	if first == 27 && len(params) >= 3 {
		mods, _ := parseModifierField(params[1])
		code, ok := leadingInt(params[2])
		if !ok {
			return keyEvent{kind: keyIgnored}
		}
		return csiKeyEvent(code, mods, "")
	}

	mods, eventType := 1, 1
	if len(params) >= 2 {
		mods, eventType = parseModifierField(params[1])
	}
	if eventType == 3 {
		return keyEvent{kind: keyIgnored}
	}

	switch first {
	case 1, 7:
		return keyEvent{kind: keyHome}
	case 3:
		return keyEvent{kind: keyDelete}
	case 4, 8:
		return keyEvent{kind: keyEnd}
	case 13, 57414:
		// With no modifier parameter, CSI 13~ is F3, not Enter.
		if len(params) >= 2 {
			return csiKeyEvent(first, mods, "")
		}
		return keyEvent{kind: keyIgnored}
	default:
		return keyEvent{kind: keyIgnored}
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
func csiKeyEvent(code, mods int, text string) keyEvent {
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
			return keyEvent{kind: keySubmit}
		}
		return keyEvent{kind: keyNewline}
	case 27: // Escape
		return keyEvent{kind: keyIgnored}
	case 127, 8: // Backspace
		if ctrl || alt {
			return keyEvent{kind: keyDeleteWordBack}
		}
		return keyEvent{kind: keyBackspace}
	case 9: // Tab
		if shift || ctrl {
			return keyEvent{kind: keyIgnored}
		}
		return keyEvent{kind: keyTab}
	case 32: // Space
		if ctrl || alt || super {
			return keyEvent{kind: keyIgnored}
		}
		return keyEvent{kind: keyRune, text: " "}
	case 57350, 57417: // Left / KP_Left
		return keyEvent{kind: keyLeft}
	case 57351, 57418: // Right / KP_Right
		return keyEvent{kind: keyRight}
	case 57352, 57419: // Up / KP_Up
		return keyEvent{kind: keyUp}
	case 57353, 57420: // Down / KP_Down
		return keyEvent{kind: keyDown}
	case 57356, 57423: // Home / KP_Home
		return keyEvent{kind: keyHome}
	case 57357, 57424: // End / KP_End
		return keyEvent{kind: keyEnd}
	case 57349, 57426: // Delete / KP_Delete
		return keyEvent{kind: keyDelete}
	}

	if ctrl {
		return controlChord(code)
	}
	if alt || super {
		return keyEvent{kind: keyIgnored}
	}
	if text != "" {
		return keyEvent{kind: keyRune, text: text}
	}
	if code < 32 || code == 127 || code > unicode.MaxRune {
		return keyEvent{kind: keyIgnored}
	}

	r := rune(code)
	if shift && r >= 'a' && r <= 'z' {
		r -= 'a' - 'A'
	}
	return keyEvent{kind: keyRune, text: string(r)}
}

func controlChord(code int) keyEvent {
	if code < 0 || code > unicode.MaxRune {
		return keyEvent{kind: keyIgnored}
	}
	switch unicode.ToLower(rune(code)) {
	case 'a':
		return keyEvent{kind: keyHome}
	case 'b':
		return keyEvent{kind: keyLeft}
	case 'c':
		return keyEvent{kind: keyInterrupt}
	case 'd':
		return keyEvent{kind: keyDisconnect}
	case 'e':
		return keyEvent{kind: keyEnd}
	case 'f':
		return keyEvent{kind: keyRight}
	case 'h':
		return keyEvent{kind: keyBackspace}
	case 'j':
		return keyEvent{kind: keySubmit}
	case 'k':
		return keyEvent{kind: keyKillToEnd}
	case 'm':
		return keyEvent{kind: keyNewline}
	case 'u':
		return keyEvent{kind: keyClearBeforeCursor}
	case 'w':
		return keyEvent{kind: keyDeleteWordBack}
	default:
		return keyEvent{kind: keyIgnored}
	}
}
