# wsc

A small command-line WebSocket client written in Go. It connects to a `ws://` or `wss://` URL, displays the request headers it sends, and prints the server's response headers and incoming messages in separate sections. Every line you type is sent as one plain-text WebSocket message.

There is no GUI or TUI: it is a plain stdin/stdout program that also works with piped input.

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
# Connect and type messages interactively; Ctrl+D (or Ctrl+C) disconnects.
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

Connected. Type a message and press Enter to send it. Press Ctrl+D to disconnect.
hello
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

- Each input line becomes one `TextMessage`; WebSocket frames are not sent until you press Enter. A final line without a trailing newline is still sent, and blank lines are sent as empty text messages.
- Server messages can arrive at any time, including before your first input and while waiting for input; they are printed as they arrive.
- Pressing Ctrl+D (end of input) or Ctrl+C sends a normal WebSocket close (`1000`) and waits briefly for the server's close reply. Piped input closes the same way after the last line, after processing replies already in flight.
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

The module is `github.com/AmirManshadi/wsclient` and the CLI source lives in `cmd/wsc`. Release history is in [CHANGELOG.md](CHANGELOG.md).

```bash
go test ./...
go test -race ./...
go vet ./...
```

The tests use an in-process `httptest` WebSocket server to cover handshake headers, configured headers and `Host` overrides, echoed and unsolicited messages, binary responses, rejected handshakes, server-initiated close, abrupt disconnect, URL prompting, and context cancellation.
