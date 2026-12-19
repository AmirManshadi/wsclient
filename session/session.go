// Package session runs connected WebSocket sessions for piped and interactive
// terminal input, handling server events, output sections, and close handshakes.
package session

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const (
	controlWriteWait   = 2 * time.Second
	closeHandshakeWait = 2 * time.Second
)

type serverEvent struct {
	msgType   int
	data      []byte
	closed    bool
	closeCode int
	closeText string
	err       error
}

type inputEvent struct {
	line string
	eof  bool
	err  error
}

// shutdownState coordinates the WebSocket close handshake for a session.
type shutdownState struct {
	conn     *websocket.Conn
	waiting  bool
	exitCode int
	timer    *time.Timer
	timerC   <-chan time.Time
}

// begin sends the normal close frame once and starts the close-handshake
// deadline. It reports whether this call started the shutdown.
func (s *shutdownState) begin(exitCode int) bool {
	if s.waiting {
		return false
	}
	s.waiting = true
	s.exitCode = exitCode

	closeFrame := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")
	err := s.conn.WriteControl(websocket.CloseMessage, closeFrame, time.Now().Add(controlWriteWait))
	if err != nil && !errors.Is(err, websocket.ErrCloseSent) {
		// The close frame could not be sent; unblock the reader so the session
		// can still finish.
		_ = s.conn.Close()
	}

	s.timer = time.NewTimer(closeHandshakeWait)
	s.timerC = s.timer.C
	return true
}

func (s *shutdownState) stop() {
	if s.timer != nil {
		s.timer.Stop()
	}
}

// readServerEvents is the only goroutine that reads from the connection.
func readServerEvents(conn *websocket.Conn, events chan<- serverEvent, done <-chan struct{}) {
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			event := serverEvent{err: err}
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) && isPeerCloseCode(closeErr.Code) {
				event = serverEvent{
					closed:    true,
					closeCode: closeErr.Code,
					closeText: closeErr.Text,
				}
			}
			sendServerEvent(events, event, done)
			return
		}
		if !sendServerEvent(events, serverEvent{msgType: messageType, data: data}, done) {
			return
		}
	}
}

// isPeerCloseCode reports whether code came from a close frame sent by the
// peer. 1006 (abnormal closure) and 1015 (TLS handshake failure) are synthetic
// codes that gorilla/websocket uses for transport failures; they must not be
// mistaken for an orderly server-initiated close.
func isPeerCloseCode(code int) bool {
	return code != websocket.CloseAbnormalClosure && code != websocket.CloseTLSHandshake
}

func sendServerEvent(events chan<- serverEvent, event serverEvent, done <-chan struct{}) bool {
	select {
	case events <- event:
		return true
	case <-done:
		return false
	}
}

// readInputEvents turns every line on input into one text message event. A
// final line without a trailing newline is still delivered, followed by EOF.
func readInputEvents(input *bufio.Reader, events chan<- inputEvent, done <-chan struct{}) {
	for {
		line, err := input.ReadString('\n')
		if len(line) > 0 {
			if strings.HasSuffix(line, "\n") {
				line = strings.TrimSuffix(line, "\n")
				line = strings.TrimSuffix(line, "\r")
			}
			if !sendInputEvent(events, inputEvent{line: line}, done) {
				return
			}
		}

		if err != nil {
			event := inputEvent{}
			if errors.Is(err, io.EOF) {
				event.eof = true
			} else {
				event.err = err
			}
			sendInputEvent(events, event, done)
			return
		}
	}
}

func sendInputEvent(events chan<- inputEvent, event inputEvent, done <-chan struct{}) bool {
	select {
	case events <- event:
		return true
	case <-done:
		return false
	}
}

// RunPiped drives one connected WebSocket session until the input ends, the
// server closes the connection, the context is cancelled, or an error occurs.
// Each input line is sent as one plain-text message. The caller owns conn's
// final Close; RunPiped only sends close frames.
func RunPiped(ctx context.Context, conn *websocket.Conn, input *bufio.Reader, out, errOut io.Writer) int {
	done := make(chan struct{})
	defer conn.Close()
	defer close(done)

	serverEvents := make(chan serverEvent, 16)
	inputEvents := make(chan inputEvent, 16)
	go readServerEvents(conn, serverEvents, done)
	go readInputEvents(input, inputEvents, done)

	shutdown := shutdownState{conn: conn}
	defer shutdown.stop()

	var (
		ctxDone <-chan struct{}   = ctx.Done()
		inputC  <-chan inputEvent = inputEvents
	)

	beginClosing := func(exitCode int) {
		if !shutdown.begin(exitCode) {
			return
		}
		// Disable these cases: a closed context stays ready forever, and any
		// further input must not be sent once the close frame is on the wire.
		ctxDone = nil
		inputC = nil
	}

	for {
		select {
		case <-ctxDone:
			beginClosing(130)

		case in := <-inputC:
			if in.eof {
				beginClosing(0)
				continue
			}
			if in.err != nil {
				fmt.Fprintf(errOut, "Error: reading input: %v\n", in.err)
				beginClosing(1)
				continue
			}

			// Each input line is sent as one plain-text message.
			if err := conn.WriteMessage(websocket.TextMessage, []byte(in.line)); err != nil {
				if errors.Is(err, websocket.ErrCloseSent) {
					// The peer already initiated the close handshake; let the
					// reader deliver its close event.
					beginClosing(0)
					continue
				}
				fmt.Fprintf(errOut, "Error: sending message: %v\n", err)
				return 1
			}

		case event := <-serverEvents:
			switch {
			case event.closed:
				if shutdown.waiting {
					fmt.Fprintln(out, formatClose("Connection closed", event.closeCode, event.closeText))
				} else {
					fmt.Fprintln(out, formatClose("Connection closed by server", event.closeCode, event.closeText))
				}
				return shutdown.exitCode

			case event.err != nil:
				if shutdown.waiting {
					fmt.Fprintln(out, "Disconnected.")
					return shutdown.exitCode
				}
				fmt.Fprintf(errOut, "Error: connection lost: %v\n", event.err)
				return 1

			default:
				// Messages already in flight when the close handshake started
				// are still shown.
				writeServerMessage(out, event.msgType, event.data)
			}

		case <-shutdown.timerC:
			// The server did not answer the close handshake in time.
			return shutdown.exitCode
		}
	}
}

func writeSection(w io.Writer, title, body string) {
	fmt.Fprintf(w, "%s\n%s\n", title, strings.Repeat("-", len(title)))
	io.WriteString(w, body)
	if !strings.HasSuffix(body, "\n") {
		io.WriteString(w, "\n")
	}
	fmt.Fprintln(w)
}

func writeServerMessage(w io.Writer, messageType int, data []byte) {
	switch messageType {
	case websocket.TextMessage:
		writeSection(w, "Response (text)", string(data))
	case websocket.BinaryMessage:
		title := fmt.Sprintf("Response (binary, %s)", byteCount(len(data)))
		writeSection(w, title, hex.Dump(data))
	default:
		title := fmt.Sprintf("Response (message type %d)", messageType)
		writeSection(w, title, string(data))
	}
}

func byteCount(n int) string {
	if n == 1 {
		return "1 byte"
	}
	return fmt.Sprintf("%d bytes", n)
}

func formatClose(prefix string, code int, reason string) string {
	if reason == "" {
		return fmt.Sprintf("%s (code %d).", prefix, code)
	}
	return fmt.Sprintf("%s (code %d: %s).", prefix, code, reason)
}
