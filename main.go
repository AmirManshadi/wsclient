package main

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
)

const (
	defaultHandshakeTimeout = 10 * time.Second
	maxErrorBodyBytes       = 64 << 10
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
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
	fs := flag.NewFlagSet("wsclient", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}

	var headers headerFlags
	fs.Var(&headers, "H", "request header in \"Name: Value\" form (repeatable)")
	fs.Var(&headers, "header", "request header in \"Name: Value\" form (repeatable)")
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
	cfg.rawHeaders = append([]string(nil), headers...)
	if len(positional) == 1 {
		cfg.rawURL = positional[0]
	}
	return cfg, false, nil
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: wsclient [options] [ws://host/path]

Connects to a WebSocket server and sends each line read from standard input
as one plain-text message. If no URL is supplied, wsclient prompts for one.
End the input (Ctrl+D) or press Ctrl+C to close the connection gracefully.

Options:
  -H, --header "Name: Value"   Add a request header (repeatable).
  -timeout duration            Handshake timeout (default 10s; 0 disables).
  -h, --help                   Show this help.

Handshake headers (Upgrade, Connection, Sec-WebSocket-Key,
Sec-WebSocket-Version, Sec-WebSocket-Extensions) and request framing headers
(Content-Length, Transfer-Encoding, Trailer) are managed automatically and
cannot be set with -H. Use a ws:// or wss:// URL; credentials belong in
headers, not in the URL.

Examples:
  wsclient ws://localhost:8080/chat
  wsclient -H 'Authorization: Bearer TOKEN' -H 'X-Request-Id: 42' wss://example.com/ws
  printf 'hello\n' | wsclient -H 'X-Trace: demo' ws://localhost:8080/echo
`)
}

func run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	cfg, help, err := parseFlags(args)
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		fmt.Fprintln(errOut, "Run 'wsclient -h' for usage.")
		return 2
	}
	if help {
		printUsage(out)
		return 0
	}

	headers, err := parseHeaders(cfg.rawHeaders)
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		return 2
	}

	input := bufio.NewReader(in)

	var u *url.URL
	if cfg.rawURL == "" {
		u, err = promptForURL(input, out, errOut)
	} else {
		u, err = parseWebSocketURL(cfg.rawURL)
	}
	if err != nil {
		fmt.Fprintf(errOut, "Error: %v\n", err)
		return 2
	}

	// Show the upgrade request before dialing so the user can see exactly
	// which headers are being attempted, even if the connection fails.
	writeSection(out, "Request Headers", formatRequestHeaders(u, headers))

	dialer := &websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: cfg.timeout,
	}
	conn, resp, err := dialer.DialContext(ctx, u.String(), headers)
	if err != nil {
		if resp != nil {
			writeSection(out, "Response Headers", formatResponseHeaders(resp))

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

	writeSection(out, "Response Headers", formatResponseHeaders(resp))
	fmt.Fprintln(out, "Connected. Type a message and press Enter to send it. Press Ctrl+D to disconnect.")

	return runSession(ctx, conn, input, out, errOut)
}
