package session

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type fakeTerminal struct {
	enabled      bool
	disableCount int
	width        int
}

func (f *fakeTerminal) Enable() error {
	f.enabled = true
	return nil
}

func (f *fakeTerminal) Disable() {
	f.disableCount++
	f.enabled = false
}

func (f *fakeTerminal) Width() int {
	if f.width <= 0 {
		return 80
	}
	return f.width
}

func startTestServer(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func upgradeTestConnection(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}
	return upgrader.Upgrade(w, r, nil)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForText(t *testing.T, b *syncBuffer, needle string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		got := b.String()
		if strings.Contains(got, needle) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in output:\n%q", needle, got)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func writeKeys(t *testing.T, w io.Writer, keys string) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := io.WriteString(w, keys)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("writing keys: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out writing %q to input", keys)
	}
}

func echoMessageHandler(received chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgradeTestConnection(w, r)
		if err != nil {
			return
		}
		defer conn.Close()

		for {
			messageType, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if messageType == websocket.TextMessage {
				select {
				case received <- string(message):
				default:
				}
			}
			if err := conn.WriteMessage(messageType, []byte("echo: "+string(message))); err != nil {
				return
			}
		}
	}
}

func receiveMessage(t *testing.T, received <-chan string, timeout time.Duration) string {
	t.Helper()
	select {
	case message := <-received:
		return message
	case <-time.After(timeout):
		t.Fatalf("timed out after %s waiting for a server message", timeout)
		return ""
	}
}

type interactiveHarness struct {
	in      *io.PipeWriter
	out     *syncBuffer
	errOut  *syncBuffer
	term    *fakeTerminal
	results chan int
}

func startInteractive(t *testing.T, wsURL string) *interactiveHarness {
	t.Helper()

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dialing %s: %v", wsURL, err)
	}
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}

	pr, pw := io.Pipe()
	h := &interactiveHarness{
		in:      pw,
		out:     &syncBuffer{},
		errOut:  &syncBuffer{},
		term:    &fakeTerminal{width: 80},
		results: make(chan int, 1),
	}
	go func() {
		code := RunInteractive(context.Background(), conn, bufio.NewReader(pr), h.out, h.errOut, h.term)
		h.results <- code
	}()
	t.Cleanup(func() {
		_ = pw.Close()
	})
	return h
}

func (h *interactiveHarness) waitExit(t *testing.T, timeout time.Duration) int {
	t.Helper()
	select {
	case code := <-h.results:
		_ = h.in.Close()
		return code
	case <-time.After(timeout):
		t.Fatalf("timed out after %s waiting for interactive session to exit\noutput:\n%q\nerrors:\n%q", timeout, h.out.String(), h.errOut.String())
		return -1
	}
}

func TestInteractiveMultilineEditingAndSend(t *testing.T) {
	received := make(chan string, 16)
	baseURL := startTestServer(t, echoMessageHandler(received))
	h := startInteractive(t, baseURL+"/echo")

	waitForText(t, h.out, "> ", 3*time.Second)

	// "helo" -> move left twice -> insert "l" -> End, producing "hello".
	writeKeys(t, h.in, "helo")
	waitForText(t, h.out, "> helo\r", 3*time.Second)
	writeKeys(t, h.in, "\x1b[D\x1b[D")
	writeKeys(t, h.in, "l")
	waitForText(t, h.out, "> hello\r", 3*time.Second)
	writeKeys(t, h.in, "\x1b[F")

	// Enter adds a newline; no WebSocket frame is sent yet.
	writeKeys(t, h.in, "\r")
	writeKeys(t, h.in, "world")
	waitForText(t, h.out, "> hello\r\n  world\r", 3*time.Second)

	select {
	case message := <-received:
		t.Fatalf("message sent before Ctrl+Enter: %q", message)
	case <-time.After(100 * time.Millisecond):
	}

	// Up jumps to the first line at the same column; Down returns to the
	// second line. The message becomes "hello!\nworld?".
	writeKeys(t, h.in, "\x1b[A")
	writeKeys(t, h.in, "!")
	waitForText(t, h.out, "> hello!\r\n  world\r", 3*time.Second)
	writeKeys(t, h.in, "\x1b[B")
	writeKeys(t, h.in, "?")
	waitForText(t, h.out, "> hello!\r\n  world?\r", 3*time.Second)

	// Kitty keyboard protocol Ctrl+Enter sends one multi-line text message.
	writeKeys(t, h.in, "\x1b[13;5u")
	if got := receiveMessage(t, received, 3*time.Second); got != "hello!\nworld?" {
		t.Fatalf("server received %q, want %q", got, "hello!\nworld?")
	}

	waitForText(t, h.out, "echo: hello!\r\nworld?", 3*time.Second)
	out := h.out.String()
	for _, want := range []string{
		"> hello!\r\n  world?\r\n\r\n",
		"Response (text)\r\n---------------\r\necho: hello!\r\nworld?\r\n\r\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%q", want, out)
		}
	}

	// A raw LF (Ctrl+J fallback) also submits the composed message.
	writeKeys(t, h.in, "fallback")
	waitForText(t, h.out, "> fallback\r", 3*time.Second)
	writeKeys(t, h.in, "\n")
	if got := receiveMessage(t, received, 3*time.Second); got != "fallback" {
		t.Fatalf("server received %q, want fallback", got)
	}
	waitForText(t, h.out, "echo: fallback\r\n\r\n", 3*time.Second)
	if !strings.Contains(h.out.String(), "> fallback\r\n\r\n") {
		t.Errorf("output missing submitted transcript for fallback\noutput:\n%q", h.out.String())
	}

	// Bracketed paste inserts newlines and expands tabs; xterm modifyOtherKeys
	// Ctrl+Enter sends the result as one message.
	writeKeys(t, h.in, "\x1b[200~paste\r\nline\tend\x1b[201~")
	waitForText(t, h.out, "> paste\r\n  line    end\r", 3*time.Second)
	writeKeys(t, h.in, "\x1b[27;5;13~")
	if got := receiveMessage(t, received, 3*time.Second); got != "paste\nline    end" {
		t.Fatalf("server received %q, want %q", got, "paste\nline    end")
	}
	waitForText(t, h.out, "echo: paste\r\nline    end", 3*time.Second)

	// Ctrl+D closes gracefully and restores the terminal.
	writeKeys(t, h.in, "\x04")
	if code := h.waitExit(t, 3*time.Second); code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%q\nerrors:\n%q", code, h.out.String(), h.errOut.String())
	}
	if h.errOut.String() != "" {
		t.Errorf("stderr = %q, want empty", h.errOut.String())
	}
	if h.term.enabled || h.term.disableCount == 0 {
		t.Errorf("terminal not restored: enabled=%v disableCount=%d", h.term.enabled, h.term.disableCount)
	}
	if !strings.HasSuffix(h.out.String(), "Connection closed (code 1000).\n") {
		t.Errorf("output should end with close message, got:\n%q", h.out.String())
	}
}

func TestInteractiveCtrlCExits130AndRestoresTerminal(t *testing.T) {
	received := make(chan string, 16)
	baseURL := startTestServer(t, echoMessageHandler(received))
	h := startInteractive(t, baseURL+"/echo")
	waitForText(t, h.out, "> ", 3*time.Second)

	writeKeys(t, h.in, "unsent draft")
	waitForText(t, h.out, "> unsent draft\r", 3*time.Second)

	writeKeys(t, h.in, "\x03")
	if code := h.waitExit(t, 3*time.Second); code != 130 {
		t.Fatalf("exit code = %d, want 130\noutput:\n%q\nerrors:\n%q", code, h.out.String(), h.errOut.String())
	}
	if h.errOut.String() != "" {
		t.Errorf("stderr = %q, want empty", h.errOut.String())
	}
	if h.term.enabled || h.term.disableCount == 0 {
		t.Errorf("terminal not restored: enabled=%v disableCount=%d", h.term.enabled, h.term.disableCount)
	}
	select {
	case message := <-received:
		t.Fatalf("draft was sent on Ctrl+C: %q", message)
	default:
	}
	if !strings.Contains(h.out.String(), "Connection closed (code 1000).\n") {
		t.Errorf("output missing close message:\n%q", h.out.String())
	}
}

func TestInteractiveServerPushRedrawsComposer(t *testing.T) {
	baseURL := startTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgradeTestConnection(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		if err := conn.WriteMessage(websocket.TextMessage, []byte("server push")); err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	h := startInteractive(t, baseURL+"/push")

	responseBlock := "Response (text)\r\n---------------\r\nserver push\r\n\r\n"
	waitForText(t, h.out, responseBlock, 3*time.Second)
	out := h.out.String()
	responseAt := strings.Index(out, responseBlock)
	after := out[responseAt+len(responseBlock):]
	if !strings.Contains(after, "\x1b[?25l> ") || !strings.HasSuffix(out, "\x1b[?25h") {
		t.Errorf("composer was not redrawn below the pushed message; after response:\n%q", after)
	}

	writeKeys(t, h.in, "\x04")
	if code := h.waitExit(t, 3*time.Second); code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%q", code, h.out.String())
	}
}

func TestInteractiveServerCloseRestoresTerminal(t *testing.T) {
	received := make(chan string, 16)
	baseURL := startTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgradeTestConnection(w, r)
		if err != nil {
			return
		}
		defer conn.Close()

		messageType, message, err := conn.ReadMessage()
		if err != nil {
			return
		}
		select {
		case received <- string(message):
		default:
		}
		if err := conn.WriteMessage(messageType, []byte("echo: "+string(message))); err != nil {
			return
		}
		closeFrame := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye")
		if err := conn.WriteControl(websocket.CloseMessage, closeFrame, time.Now().Add(time.Second)); err != nil {
			return
		}
		_, _, _ = conn.ReadMessage()
	})

	h := startInteractive(t, baseURL+"/close")
	waitForText(t, h.out, "> ", 3*time.Second)
	writeKeys(t, h.in, "hello")
	waitForText(t, h.out, "> hello\r", 3*time.Second)
	writeKeys(t, h.in, "\x1b[13;5u")

	if got := receiveMessage(t, received, 3*time.Second); got != "hello" {
		t.Fatalf("server received %q, want hello", got)
	}
	if code := h.waitExit(t, 3*time.Second); code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%q\nerrors:\n%q", code, h.out.String(), h.errOut.String())
	}
	if h.term.enabled || h.term.disableCount == 0 {
		t.Errorf("terminal not restored: enabled=%v disableCount=%d", h.term.enabled, h.term.disableCount)
	}
	if !strings.Contains(h.out.String(), "Connection closed by server (code 1000: bye).\n") {
		t.Errorf("output missing server close message:\n%q", h.out.String())
	}
}
