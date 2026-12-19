package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gorilla/websocket"
)

const (
	connectedPipedMessage       = "Connected. Type a message and press Enter to send it. Press Ctrl+D to disconnect."
	connectedInteractiveMessage = "Connected. Enter adds a line break; Ctrl+Enter sends; arrow keys move; Ctrl+D disconnects."
)

// runInteractiveSession is the terminal editor session. Keys are decoded in a
// goroutine, but all rendering and socket writes happen on this goroutine so
// server messages can be printed above the composer without races.
func runInteractiveSession(ctx context.Context, conn *websocket.Conn, input *bufio.Reader, out, errOut io.Writer, terminal termControl) int {
	done := make(chan struct{})
	defer conn.Close()
	defer close(done)

	if err := terminal.Enable(); err != nil {
		fmt.Fprintf(errOut, "Error: cannot enable interactive terminal input: %v\n", err)
		return 1
	}

	rawOut := &crlfWriter{w: out}
	comp := newComposer(rawOut, terminal)

	uiOpen := true
	closeUI := func() {
		if !uiOpen {
			return
		}
		uiOpen = false
		comp.close()
		terminal.Disable()
	}
	defer closeUI()

	serverEvents := make(chan serverEvent, 16)
	keyEvents := make(chan keyEvent, 64)
	go readServerEvents(conn, serverEvents, done)
	go decodeKeys(input, keyEvents, done)

	comp.draw()

	shutdown := shutdownState{conn: conn}
	defer shutdown.stop()

	ctxDone := ctx.Done()
	keyC := (<-chan keyEvent)(keyEvents)

	beginClosing := func(exitCode int) {
		if !shutdown.begin(exitCode) {
			return
		}
		closeUI()
		ctxDone = nil
		keyC = nil
	}

	for {
		select {
		case <-ctxDone:
			beginClosing(130)

		case key := <-keyC:
			switch key.kind {
			case keyInputEOF:
				beginClosing(0)
			case keyInputErr:
				closeUI()
				fmt.Fprintf(errOut, "Error: reading input: %v\n", key.err)
				beginClosing(1)
			case keyInterrupt:
				beginClosing(130)
			case keyDisconnect:
				beginClosing(0)
			case keySubmit:
				message := comp.value()
				if err := conn.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
					if errors.Is(err, websocket.ErrCloseSent) {
						// The peer already initiated the close handshake; let the
						// reader deliver its close event.
						beginClosing(0)
						continue
					}
					closeUI()
					fmt.Fprintf(errOut, "Error: sending message: %v\n", err)
					return 1
				}
				comp.afterSend(message)
			default:
				if comp.applyKey(key) {
					comp.redraw()
				}
			}

		case event := <-serverEvents:
			switch {
			case event.closed:
				if uiOpen {
					closeUI()
					fmt.Fprintln(out, formatClose("Connection closed by server", event.closeCode, event.closeText))
				} else {
					fmt.Fprintln(out, formatClose("Connection closed", event.closeCode, event.closeText))
				}
				return shutdown.exitCode

			case event.err != nil:
				if shutdown.waiting {
					if uiOpen {
						closeUI()
					}
					fmt.Fprintln(out, "Disconnected.")
					return shutdown.exitCode
				}
				closeUI()
				fmt.Fprintf(errOut, "Error: connection lost: %v\n", event.err)
				return 1

			default:
				if uiOpen {
					var b strings.Builder
					writeServerMessage(&b, event.msgType, event.data)
					comp.printAbove(b.String())
				} else {
					writeServerMessage(out, event.msgType, event.data)
				}
			}

		case <-shutdown.timerC:
			// The server did not answer the close handshake in time.
			return shutdown.exitCode
		}
	}
}
