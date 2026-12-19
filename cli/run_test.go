package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type capturedRequest struct {
	method string
	uri    string
	host   string
	header http.Header
}

type runResult struct {
	code   int
	out    string
	errOut string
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

func echoHandler(seen chan<- capturedRequest) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			select {
			case seen <- captureRequest(r):
			default:
			}
		}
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
			if err := conn.WriteMessage(messageType, []byte("echo: "+string(message))); err != nil {
				return
			}
		}
	}
}

func captureRequest(r *http.Request) capturedRequest {
	return capturedRequest{
		method: r.Method,
		uri:    r.RequestURI,
		host:   r.Host,
		header: r.Header.Clone(),
	}
}

func startRun(ctx context.Context, args []string, in io.Reader) <-chan runResult {
	results := make(chan runResult, 1)
	go func() {
		var out, errOut bytes.Buffer
		code := Run(ctx, args, in, &out, &errOut)
		results <- runResult{code: code, out: out.String(), errOut: errOut.String()}
	}()
	return results
}

func waitResult(t *testing.T, results <-chan runResult, timeout time.Duration) runResult {
	t.Helper()
	select {
	case result := <-results:
		return result
	case <-time.After(timeout):
		t.Fatalf("timed out after %s waiting for wsc to exit", timeout)
		return runResult{}
	}
}

// assertInOrder verifies that each marker occurs after the previous one.
func assertInOrder(t *testing.T, got string, markers ...string) {
	t.Helper()
	pos := 0
	for _, marker := range markers {
		idx := strings.Index(got[pos:], marker)
		if idx < 0 {
			t.Fatalf("output is missing %q after offset %d\n--- output ---\n%s", marker, pos, got)
		}
		pos += idx + len(marker)
	}
}

func TestRunEchoDisplaysSectionsInOrder(t *testing.T) {
	seen := make(chan capturedRequest, 1)
	baseURL := startTestServer(t, echoHandler(seen))
	host := strings.TrimPrefix(baseURL, "ws://")

	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{
		"-H", "Authorization: Bearer secret",
		"-H", "X-Test: value",
		"-H", "X-Test: second",
		baseURL + "/chat?room=1",
	}, strings.NewReader("hello\nsecond line\n"), &out, &errOut)

	if code != 0 {
		t.Fatalf("Run() code = %d, want 0\nstderr: %s\nstdout:\n%s", code, errOut.String(), out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errOut.String())
	}

	got := out.String()
	assertInOrder(t, got,
		"Request Headers\n---------------\n"+
			"GET /chat?room=1 HTTP/1.1\n"+
			"Host: "+host+"\n"+
			"User-Agent: Go-http-client/1.1\n"+
			"Authorization: Bearer secret\n"+
			"Connection: Upgrade\n"+
			"Sec-WebSocket-Key: <generated>\n"+
			"Sec-WebSocket-Version: 13\n"+
			"Upgrade: websocket\n"+
			"X-Test: value\n"+
			"X-Test: second\n\n",
		"Response Headers\n----------------\nHTTP/1.1 101 Switching Protocols\n",
		"Connected. Type a message and press Enter to send it. Press Ctrl+D to disconnect.\n",
		"Response (text)\n---------------\necho: hello\n\n",
		"Response (text)\n---------------\necho: second line\n\n",
		"Connection closed (code 1000).\n",
	)

	// The response header block must contain the upgrade response headers and
	// no message body mixed into it.
	headerStart := strings.Index(got, "Response Headers\n----------------\n")
	connectedAt := strings.Index(got, "Connected.")
	responseHeaders := got[headerStart:connectedAt]
	for _, want := range []string{
		"HTTP/1.1 101 Switching Protocols\n",
		"Connection: Upgrade\n",
		"Upgrade: websocket\n",
		"Sec-Websocket-Accept: ",
	} {
		if !strings.Contains(responseHeaders, want) {
			t.Errorf("response header section missing %q:\n%s", want, responseHeaders)
		}
	}
	if strings.Contains(responseHeaders, "echo:") {
		t.Errorf("response header section unexpectedly contains a message:\n%s", responseHeaders)
	}

	req := <-seen
	if req.method != http.MethodGet {
		t.Errorf("server saw method %q, want GET", req.method)
	}
	if req.uri != "/chat?room=1" {
		t.Errorf("server saw request URI %q, want /chat?room=1", req.uri)
	}
	if req.host != host {
		t.Errorf("server saw host %q, want %q", req.host, host)
	}
	if gotAuth := req.header.Get("Authorization"); gotAuth != "Bearer secret" {
		t.Errorf("server saw Authorization %q, want %q", gotAuth, "Bearer secret")
	}
	if gotValues := req.header.Values("X-Test"); strings.Join(gotValues, ",") != "value,second" {
		t.Errorf("server saw X-Test %q, want [value second]", gotValues)
	}
	if gotUA := req.header.Get("User-Agent"); gotUA != "Go-http-client/1.1" {
		t.Errorf("server saw User-Agent %q, want %q", gotUA, "Go-http-client/1.1")
	}
}

func TestRunHandshakeFailureShowsResponseHeadersAndBody(t *testing.T) {
	seenToken := make(chan string, 1)
	baseURL := startTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		seenToken <- r.Header.Get("X-Token")
		w.Header().Set("WWW-Authenticate", `Basic realm="ws"`)
		w.Header().Set("X-Reason", "expired")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "token expired")
	})

	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{
		"-H", "X-Token: abc",
		baseURL + "/secure",
	}, strings.NewReader(""), &out, &errOut)

	if code != 1 {
		t.Fatalf("Run() code = %d, want 1\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	if got := <-seenToken; got != "abc" {
		t.Errorf("server saw X-Token %q, want %q", got, "abc")
	}
	if strings.Contains(out.String(), "Connected.") {
		t.Errorf("stdout should not report a connection on handshake failure:\n%s", out.String())
	}

	assertInOrder(t, out.String(),
		"Request Headers\n---------------\nGET /secure HTTP/1.1\n",
		"X-Token: abc\n",
		"Response Headers\n----------------\nHTTP/1.1 401 Unauthorized\n",
		"Www-Authenticate: Basic realm=\"ws\"\n",
		"X-Reason: expired\n",
		"Response (HTTP body)\n--------------------\ntoken expired\n\n",
	)
	if !strings.Contains(errOut.String(), "Error: connection failed: websocket: bad handshake (HTTP 401 Unauthorized)") {
		t.Errorf("stderr = %q, want handshake failure with status", errOut.String())
	}
}

func TestRunPromptsForURLAndPreservesFollowingMessages(t *testing.T) {
	seen := make(chan capturedRequest, 1)
	baseURL := startTestServer(t, echoHandler(seen))

	input := "ftp://example.com/ws\n" + baseURL + "/prompted\nhello\n"
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{"-H", "X-Prompt: yes"}, strings.NewReader(input), &out, &errOut)

	if code != 0 {
		t.Fatalf("Run() code = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "URL scheme must be ws:// or wss://") {
		t.Errorf("stderr = %q, want invalid URL message from first prompt", errOut.String())
	}
	if !strings.HasPrefix(out.String(), "WebSocket URL: \nWebSocket URL: \nRequest Headers\n---------------\n") {
		t.Errorf("stdout does not start with prompt retry followed by request headers:\n%s", out.String())
	}
	assertInOrder(t, out.String(),
		"GET /prompted HTTP/1.1\n",
		"X-Prompt: yes\n",
		"Response Headers\n----------------\nHTTP/1.1 101 Switching Protocols\n",
		"Response (text)\n---------------\necho: hello\n\n",
		"Connection closed (code 1000).\n",
	)

	req := <-seen
	if req.uri != "/prompted" {
		t.Errorf("server saw request URI %q, want /prompted", req.uri)
	}
	if got := req.header.Get("X-Prompt"); got != "yes" {
		t.Errorf("server saw X-Prompt %q, want yes", got)
	}
}

func TestRunShowsUnsolicitedMultilineServerMessage(t *testing.T) {
	baseURL := startTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgradeTestConnection(w, r)
		if err != nil {
			return
		}
		defer conn.Close()

		if err := conn.WriteMessage(websocket.TextMessage, []byte("welcome\nline two")); err != nil {
			return
		}
		for {
			messageType, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(messageType, []byte("echo: "+string(message))); err != nil {
				return
			}
		}
	})

	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{baseURL + "/welcome"}, strings.NewReader("hello\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code = %d, want 0\nstderr:\n%s", code, errOut.String())
	}

	assertInOrder(t, out.String(),
		"Connected. Type a message and press Enter to send it. Press Ctrl+D to disconnect.\n",
		"Response (text)\n---------------\nwelcome\nline two\n\n",
		"Response (text)\n---------------\necho: hello\n\n",
		"Connection closed (code 1000).\n",
	)
}

func TestRunServerInitiatedClose(t *testing.T) {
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
		if err := conn.WriteMessage(messageType, []byte("echo: "+string(message))); err != nil {
			return
		}
		closeFrame := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye")
		if err := conn.WriteControl(websocket.CloseMessage, closeFrame, time.Now().Add(time.Second)); err != nil {
			return
		}
		// Process the client's close reply before returning.
		_, _, _ = conn.ReadMessage()
	})

	pr, pw := io.Pipe()
	results := startRun(context.Background(), []string{baseURL + "/closing"}, pr)
	if _, err := io.WriteString(pw, "hello\n"); err != nil {
		t.Fatalf("writing input: %v", err)
	}

	result := waitResult(t, results, 3*time.Second)
	_ = pw.Close()

	if result.code != 0 {
		t.Fatalf("Run() code = %d, want 0\nstdout:\n%s\nstderr:\n%s", result.code, result.out, result.errOut)
	}
	if result.errOut != "" {
		t.Errorf("stderr = %q, want empty", result.errOut)
	}
	assertInOrder(t, result.out,
		"Response (text)\n---------------\necho: hello\n\n",
		"Connection closed by server (code 1000: bye).\n",
	)
}

func TestRunBinaryResponseIsShownSeparatelyAsHex(t *testing.T) {
	payload := []byte{0x00, 0xff, 'A'}
	baseURL := startTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgradeTestConnection(w, r)
		if err != nil {
			return
		}
		defer conn.Close()

		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, payload); err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})

	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{baseURL + "/binary"}, strings.NewReader("go\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code = %d, want 0\nstderr:\n%s", code, errOut.String())
	}

	title := "Response (binary, 3 bytes)"
	wantBlock := title + "\n" + strings.Repeat("-", len(title)) + "\n" + hex.Dump(payload) + "\n"
	if !strings.Contains(out.String(), wantBlock) {
		t.Errorf("stdout missing binary response block.\nwant:\n%s\ngot:\n%s", wantBlock, out.String())
	}
	if !strings.HasSuffix(out.String(), "Connection closed (code 1000).\n") {
		t.Errorf("stdout should end with clean close, got:\n%s", out.String())
	}
}

func TestRunUnexpectedDisconnectIsAnError(t *testing.T) {
	serverClosed := make(chan struct{})
	baseURL := startTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgradeTestConnection(w, r)
		if err != nil {
			return
		}
		defer conn.Close()

		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.NetConn().Close()
		close(serverClosed)
	})

	pr, pw := io.Pipe()
	results := startRun(context.Background(), []string{baseURL + "/drop"}, pr)
	if _, err := io.WriteString(pw, "hello\n"); err != nil {
		t.Fatalf("writing input: %v", err)
	}

	select {
	case <-serverClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for server to drop the connection")
	}

	result := waitResult(t, results, 3*time.Second)
	_ = pw.Close()

	if result.code != 1 {
		t.Fatalf("Run() code = %d, want 1\nstdout:\n%s\nstderr:\n%s", result.code, result.out, result.errOut)
	}
	if !strings.Contains(result.errOut, "Error: connection lost:") {
		t.Errorf("stderr = %q, want connection lost error", result.errOut)
	}
	if strings.Contains(result.out, "Response (text)") {
		t.Errorf("stdout should not contain a response for the dropped connection:\n%s", result.out)
	}
}

// signalWriter is a goroutine-safe buffer that signals when a needle appears.
type signalWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	needle string
	ch     chan struct{}
	once   sync.Once
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, _ := w.buf.Write(p)
	if w.needle != "" && strings.Contains(w.buf.String(), w.needle) {
		w.once.Do(func() { close(w.ch) })
	}
	return n, nil
}

func (w *signalWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestRunCancelledContextClosesGracefully(t *testing.T) {
	baseURL := startTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgradeTestConnection(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	out := &signalWriter{needle: "Connected.", ch: make(chan struct{})}
	errOut := &signalWriter{}
	pr, pw := io.Pipe()
	defer pw.Close()

	results := make(chan runResult, 1)
	go func() {
		code := Run(ctx, []string{baseURL + "/wait"}, pr, out, errOut)
		results <- runResult{code: code, out: out.String(), errOut: errOut.String()}
	}()

	select {
	case <-out.ch:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for client to connect")
	}

	cancel()
	result := waitResult(t, results, 3*time.Second)
	_ = pw.Close()

	if result.code != 130 {
		t.Fatalf("Run() code = %d, want 130\nstdout:\n%s\nstderr:\n%s", result.code, result.out, result.errOut)
	}
	if result.errOut != "" {
		t.Errorf("stderr = %q, want empty for a cancelled session", result.errOut)
	}
	if !strings.Contains(result.out, "Response Headers\n----------------\nHTTP/1.1 101 Switching Protocols\n") {
		t.Errorf("stdout should contain response headers:\n%s", result.out)
	}
}

func TestRunSendsFinalLineWithoutNewline(t *testing.T) {
	baseURL := startTestServer(t, echoHandler(nil))

	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{baseURL + "/eof"}, strings.NewReader("hello"), &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "Response (text)\n---------------\necho: hello\n\n") {
		t.Errorf("stdout missing echo of final unterminated line:\n%s", out.String())
	}
	if !strings.HasSuffix(out.String(), "Connection closed (code 1000).\n") {
		t.Errorf("stdout should end with clean close:\n%s", out.String())
	}
}

func TestRunSendsEmptyLineAsTextMessage(t *testing.T) {
	baseURL := startTestServer(t, echoHandler(nil))

	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{baseURL + "/empty"}, strings.NewReader("\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("Run() code = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "Response (text)\n---------------\necho: \n\n") {
		t.Errorf("stdout missing echo of empty message:\n%s", out.String())
	}
}
