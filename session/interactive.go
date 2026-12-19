package session

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gorilla/websocket"

	"github.com/AmirManshadi/wsclient/composer"
	"github.com/AmirManshadi/wsclient/keys"
	"github.com/AmirManshadi/wsclient/terminal"
)

// Terminal controls raw-mode input and supplies the composer width.
type Terminal interface {
	Enable() error
	Disable()
	Width() int
}

// RunInteractive is the terminal editor session. Keys are decoded in a
// goroutine, but all rendering and socket writes happen on this goroutine so
// server messages can be printed above the composer without races.
func RunInteractive(ctx context.Context, conn *websocket.Conn, input *bufio.Reader, out, errOut io.Writer, term Terminal) int {
	done := make(chan struct{})
	defer conn.Close()
	defer close(done)

	if err := term.Enable(); err != nil {
		fmt.Fprintf(errOut, "Error: cannot enable interactive terminal input: %v\n", err)
		return 1
	}

	rawOut := terminal.NewCRLFWriter(out)
	comp := composer.New(rawOut, term)

	uiOpen := true
	closeUI := func() {
		if !uiOpen {
			return
		}
		uiOpen = false
		comp.Close()
		term.Disable()
	}
	defer closeUI()

	serverEvents := make(chan serverEvent, 16)
	keyEvents := make(chan keys.Event, 64)
	go readServerEvents(conn, serverEvents, done)
	go keys.Decode(input, keyEvents, done)

	comp.Draw()

	shutdown := shutdownState{conn: conn}
	defer shutdown.stop()

	ctxDone := ctx.Done()
	keyC := (<-chan keys.Event)(keyEvents)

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
			switch key.Kind {
			case keys.KindInputEOF:
				beginClosing(0)
			case keys.KindInputErr:
				closeUI()
				fmt.Fprintf(errOut, "Error: reading input: %v\n", key.Err)
				beginClosing(1)
			case keys.KindInterrupt:
				beginClosing(130)
			case keys.KindDisconnect:
				beginClosing(0)
			case keys.KindSubmit:
				message := comp.Value()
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
				comp.AfterSend(message)
			default:
				if comp.ApplyKey(key) {
					comp.Redraw()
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
					comp.PrintAbove(b.String())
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
