# wsc

A small command-line WebSocket client written in Go. It connects to a `ws://` or `wss://` URL, displays the request headers it sends, and prints the server's response headers and incoming messages in separate sections. In a terminal you can compose multi-line plain-text messages with arrow-key editing and send them with Ctrl+Enter; piped input sends one line per message.

It stays on stdin/stdout with no separate window and also works with piped input.

## Install

Requires Go 1.27.1 or newer.

```bash
go install github.com/AmirManshadi/wsclient/cmd/wsc@latest
```

Pin a specific release with `@v0.1.0` in place of `@latest`. This installs the `wsc` command into `go env GOBIN` (or `GOPATH/bin` when `GOBIN` is unset). Make sure that directory is on your `PATH`.

From a checkout of this repository, use `go install ./cmd/wsc`. To build a local binary without installing it:

```bash
go build -o wsc ./cmd/wsc
```

> The interactive composer is newer than `v0.1.0` (see [Unreleased](CHANGELOG.md)). Until the next version is tagged, install from a checkout with `go install ./cmd/wsc` to use it.

## Usage

```text
wsc [options] [ws://host/path]
```

If no URL is provided on the command line, `wsc` prompts for one. Flags must come before the URL argument.

| Option | Description |
| --- | --- |
| `-H`, `--header "Name: Value"` | Add a request header. Repeat the flag to send the same header multiple times or to add several headers. |
| `-timeout duration` | Handshake timeout, e.g. `5s` or `1m`. Defaults to `10s`; `0` disables it. |
| `-h`, `--help` | Show help. |

Examples:

```bash
# Connect and compose messages; Enter adds a newline and Ctrl+Enter sends.
wsc ws://localhost:8080/echo

# Configure request headers.
wsc \
  -H 'Authorization: Bearer TOKEN' \
  -H 'Origin: https://example.com' \
  -H 'X-Request-Id: 42' \
  wss://example.com/ws

# Pipe input: each line is one text message.
printf 'hello\nsecond message\n' | wsc ws://localhost:8080/echo

# Omit the URL to be prompted for it.
wsc -H 'X-Trace: demo'
```

## Output

`wsc` always uses three distinct sections:

1. **Request Headers** — the HTTP upgrade request that will be sent.
2. **Response Headers** — the HTTP status line and headers returned by the server, including on a rejected handshake (for example `HTTP/1.1 401 Unauthorized`).
3. **Response** — WebSocket messages from the server. Text messages are printed as `Response (text)`. Binary messages are shown as `Response (binary, N bytes)` with a hex dump. If a handshake is rejected, any HTTP error body is shown separately as `Response (HTTP body)`.

```text
$ wsc -H 'Authorization: Bearer secret' -H 'X-Trace: demo' ws://localhost:8080/echo
Request Headers
---------------
GET /echo HTTP/1.1
Host: localhost:8080
User-Agent: Go-http-client/1.1
Connection: Upgrade
Sec-WebSocket-Key: <generated>
Sec-WebSocket-Version: 13
Upgrade: websocket
Authorization: Bearer secret
X-Trace: demo

Response Headers
----------------
HTTP/1.1 101 Switching Protocols
Connection: Upgrade
Sec-Websocket-Accept: 5hsEAC8I5s6BX0OuQ/27B1slgRQ=
Upgrade: websocket

Connected. Enter adds a line break; Ctrl+Enter sends; arrow keys move; Ctrl+D disconnects.
> hello

Response (text)
---------------
echo: hello

Connection closed (code 1000).
```

Notes on the headers:

- Names are canonicalized, values are trimmed of surrounding spaces/tabs, and repeated headers keep every value in order.
- `Host` may be overridden once with `-H 'Host: virtual.example'`.
- A blank `User-Agent` (`-H 'User-Agent:'`) suppresses the default `Go-http-client/1.1` header.
- `Sec-WebSocket-Key` is random and generated inside the dialer for every connection, so the request section displays `<generated>` for it.
- These headers are managed automatically and are rejected if passed with `-H`: `Upgrade`, `Connection`, `Sec-WebSocket-Key`, `Sec-WebSocket-Version`, `Sec-WebSocket-Extensions`, `Content-Length`, `Transfer-Encoding`, `Trailer`. `Sec-WebSocket-Protocol` can be configured with `-H`.
- Credentials cannot be embedded in the URL (`ws://user:pass@host` is rejected); send them with `-H 'Authorization: ...'` instead.
- Only `ws://` and `wss://` URLs are accepted. TLS certificates for `wss://` are verified normally.

## Session behavior

### Interactive terminal input

When both stdin and stdout are terminals, `wsc` shows a composer below the output once connected:

- Type to edit the draft. Left/Right move by one character, Up/Down move between lines at the same column, Home/End jump within the current line, and Backspace/Delete edit around the cursor.
- **Enter inserts a newline.** **Ctrl+Enter sends** the whole composed message as one `TextMessage`; embedded newlines are preserved. Ctrl+J also sends as a fallback.
- After sending, the message is recorded in the transcript as `> first line` with continuation lines prefixed by two spaces. A fresh prompt is drawn underneath.
- Ctrl+A/E jump to line start/end, Ctrl+U clears to line start, Ctrl+K kills to line end, Ctrl+W (and Ctrl/Alt+Backspace where reported by the terminal) deletes the previous word, and Tab inserts four spaces.
- Bracketed paste inserts pasted text into the draft instead of interpreting it as keystrokes; CRLF/CR line endings become newlines and tabs expand to four spaces. Pasted text is not sent until Ctrl+Enter.
- Ctrl+D sends a normal close (`1000`) and exits with code `0`. Ctrl+C closes the connection and exits with code `130`; any unsent draft is discarded.
- Server messages, including unsolicited ones, are printed above the composer and the draft is redrawn below them.

To distinguish Ctrl+Enter from Enter, `wsc` requests the kitty keyboard protocol's disambiguation mode and xterm's `modifyOtherKeys` level 1 while the composer is active, then restores the terminal on exit. Kitty, Ghostty, Alacritty, foot, iTerm2, Windows Terminal, xterm, mintty, and VS Code (with Kitty keyboard protocol enabled) honor this automatically; WezTerm requires `enable_kitty_keyboard = true`, and tmux requires `extended-keys on` with `extended-keys-format csi-u`. On terminals that cannot report Ctrl+Enter separately, Ctrl+J sends instead. Reliable multi-line paste needs bracketed paste support in the terminal.

### Piped or redirected input

- When stdin is a pipe (or stdout is not a terminal), each line is sent immediately as one `TextMessage`; there is no composer. A final line without a trailing newline is still sent, and blank lines are sent as empty text messages.
- Reaching end of input closes the connection the same way as Ctrl+D after processing replies already in flight.

### Connection behavior

- Server messages can arrive at any time, including before your first input and while waiting for input; they are printed as they arrive.
- Ctrl+C (`SIGINT`) or `SIGTERM` sends a normal WebSocket close (`1000`) and waits briefly for the server's close reply.
- If the server sends a close frame, the close code and reason are printed. An abrupt transport failure (for example the server drops the TCP connection, reported by `gorilla/websocket` as synthetic code `1006`) is treated as an error rather than a clean close.
- The client honors the standard `HTTP_PROXY`, `HTTPS_PROXY`, and `NO_PROXY` environment variables through Go's `http.ProxyFromEnvironment`.

Exit codes:

| Code | Meaning |
| --- | --- |
| `0` | Clean disconnect (input ended, or the server sent a close frame). |
| `1` | Connection, handshake, transport, or send error. |
| `2` | Invalid flags, headers, URL, or missing input URL. |
| `130` | Interrupted with Ctrl+C / `SIGINT` (or `SIGTERM`). |

## Development

The module is `github.com/AmirManshadi/wsclient`. The CLI entrypoint in `cmd/wsc` delegates to the `cli` package. Release history is in [CHANGELOG.md](CHANGELOG.md).

Package layout:

- `cli` — flag parsing, usage text, URL prompting, dialing, header sections, and choosing piped vs interactive sessions.
- `headers` — request-header parsing/validation and request/response header formatting.
- `wsurl` — `ws://`/`wss://` URL validation and prompting.
- `keys` — decodes raw terminal bytes into key events (UTF-8, legacy ANSI/SS3, kitty CSI-u, xterm `modifyOtherKeys`, and bracketed paste).
- `editor` — rune-aware multiline editing state.
- `composer` — maps key events to editor actions and renders/redraws the terminal composer with wrapping and cursor placement.
- `terminal` — raw mode, keyboard-mode negotiation, terminal detection and size, and raw-mode-friendly CRLF output.
- `session` — piped and interactive WebSocket session loops, response sections, server events, and close handshakes.
- `cmd/wsc` — thin `main` package that calls `cli.Main`.

```bash
go test ./...
go test -race ./...
go vet ./...
```

The tests use an in-process `httptest` WebSocket server to cover handshake headers, configured headers and `Host` overrides, echoed and unsolicited messages, binary responses, rejected handshakes, server-initiated close, abrupt disconnect, URL prompting, and context cancellation.
