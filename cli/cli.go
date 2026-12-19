// Package cli implements the wsc command-line interface: flag parsing, URL
// prompting, WebSocket dialing, header display, and session selection.
package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"github.com/AmirManshadi/wsclient/headers"
	"github.com/AmirManshadi/wsclient/session"
	"github.com/AmirManshadi/wsclient/terminal"
	"github.com/AmirManshadi/wsclient/wsurl"
)

const (
	defaultHandshakeTimeout = 10 * time.Second
	maxErrorBodyBytes       = 64 << 10

	connectedPipedMessage       = "Connected. Type a message and press Enter to send it. Press Ctrl+D to disconnect."
	connectedInteractiveMessage = "Connected. Enter adds a line break; Ctrl+Enter sends; arrow keys move; Ctrl+D disconnects."
)

// Main runs wsc with the process arguments and standard streams, exiting with
// the status returned by Run.
func Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

type config struct {
	rawHeaders []string
	timeout    time.Duration
	rawURL     string
}

type headerFlags []string

func (h *headerFlags) String() string {
	return strings.Join(*h, ", ")
}

func (h *headerFlags) Set(value string) error {
	*h = append(*h, value)
	return nil
}

// parseFlags parses CLI flags. It returns help=true when the user asked for
// usage instead of returning an error.
func parseFlags(args []string) (cfg config, help bool, err error) {
	fs := flag.NewFlagSet("wsc", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}

	var headerValues headerFlags
	fs.Var(&headerValues, "H", "request header in \"Name: Value\" form (repeatable)")
	fs.Var(&headerValues, "header", "request header in \"Name: Value\" form (repeatable)")
	timeout := fs.Duration("timeout", defaultHandshakeTimeout, "WebSocket handshake timeout")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return config{}, true, nil
		}
		return config{}, false, err
	}

	if *timeout < 0 {
		return config{}, false, errors.New("timeout must not be negative")
	}

	positional := fs.Args()
	if len(positional) > 1 {
		return config{}, false, fmt.Errorf("expected at most one URL argument, got %d", len(positional))
	}

	cfg.timeout = *timeout
	cfg.rawHeaders = append([]string(nil), headerValues...)
	if len(positional) == 1 {
		cfg.rawURL = positional[0]
	}
	return cfg, false, nil
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: wsc [options] [ws://host/path]

Connects to a WebSocket server and sends plain-text messages. In an
interactive terminal, Enter adds a line break and Ctrl+Enter sends the
composed message. Piped input is sent one line per message. If no URL is
supplied, wsc prompts for one.

Options:
  -H, --header "Name: Value"   Add a request header (repeatable).
  -timeout duration            Handshake timeout (default 10s; 0 disables).
  -h, --help                   Show this help.

Interactive input:
  Enter          Insert a newline.
  Ctrl+Enter     Send the whole composed message (Ctrl+J also works).
  Arrow keys     Move the cursor; Home/End jump within the current line.
  Backspace      Delete before the cursor; Delete removes after it.
  Ctrl+D         Disconnect gracefully. Ctrl+C interrupts and closes.

Handshake headers (Upgrade, Connection, Sec-WebSocket-Key,
Sec-WebSocket-Version, Sec-WebSocket-Extensions) and request framing headers
(Content-Length, Transfer-Encoding, Trailer) are managed automatically and
cannot be set with -H. Use a ws:// or wss:// URL; credentials belong in
headers, not in the URL.

Examples:
  wsc ws://localhost:8080/chat
  wsc -H 'Authorization: Bearer TOKEN' -H 'X-Request-Id: 42' wss://example.com/ws
  printf 'hello\n' | wsc -H 'X-Trace: demo' ws://localhost:8080/echo
`)
}

// Run executes one wsc invocation and returns its exit code.
func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	cfg, help, err := parseFlags(args)
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		fmt.Fprintln(errOut, "Run 'wsc -h' for usage.")
		return 2
	}
	if help {
		printUsage(out)
		return 0
	}

	requestHeaders, err := headers.Parse(cfg.rawHeaders)
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		return 2
	}

	input := bufio.NewReader(in)

	var u *url.URL
	if cfg.rawURL == "" {
		u, err = wsurl.Prompt(input, out, errOut)
	} else {
		u, err = wsurl.Parse(cfg.rawURL)
	}
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		return 2
	}

	// Show the upgrade request before dialing so the user can see exactly
	// which headers are being attempted, even if the connection fails.
	writeSection(out, "Request Headers", headers.FormatRequest(u, requestHeaders))

	dialer := &websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: cfg.timeout,
	}
	conn, resp, err := dialer.DialContext(ctx, u.String(), requestHeaders)
	if err != nil {
		if resp != nil {
			writeSection(out, "Response Headers", headers.FormatResponse(resp))

			// On a rejected handshake the dialer keeps a short prefix of the
			// HTTP response body for diagnostics. Display it separately from
			// the headers.
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
			resp.Body.Close()
			if len(body) > 0 {
				writeSection(out, "Response (HTTP body)", string(body))
			}
		}

		if ctx.Err() != nil {
			fmt.Fprintln(errOut, "Error: connection cancelled")
			return 130
		}

		fmt.Fprintf(errOut, "Error: connection failed: %v", err)
		if resp != nil {
			fmt.Fprintf(errOut, " (HTTP %s)", resp.Status)
		}
		fmt.Fprintln(errOut)
		return 1
	}

	writeSection(out, "Response Headers", headers.FormatResponse(resp))

	// Use the terminal composer only when both ends are terminals. Redirected
	// or piped input keeps the simple line-per-message mode.
	inFD, inIsTerminal := terminal.FD(in)
	_, outIsTerminal := terminal.FD(out)
	if inIsTerminal && outIsTerminal {
		fmt.Fprintln(out, connectedInteractiveMessage)
		return session.RunInteractive(ctx, conn, input, out, errOut, terminal.NewRaw(inFD, out))
	}

	fmt.Fprintln(out, connectedPipedMessage)
	return session.RunPiped(ctx, conn, input, out, errOut)
}

func writeSection(w io.Writer, title, body string) {
	fmt.Fprintf(w, "%s\n%s\n", title, strings.Repeat("-", len(title)))
	io.WriteString(w, body)
	if !strings.HasSuffix(body, "\n") {
		io.WriteString(w, "\n")
	}
	fmt.Fprintln(w)
}
