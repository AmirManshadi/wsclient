# Changelog

All notable changes to this project are documented in this file. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Interactive terminal composer for composing plain-text messages: arrow keys move the cursor (including across lines), Home/End jump within a line, Enter inserts a newline, and Ctrl+Enter sends the entire multi-line message as one WebSocket text frame.
- Kitty keyboard protocol disambiguation and xterm `modifyOtherKeys` level 1 negotiation while composing, with a Ctrl+J fallback for terminals that cannot report Ctrl+Enter separately.
- Bracketed paste inserts multi-line text into the draft, Ctrl+A/E/U/K/W and Backspace/Delete editing shortcuts, sent-message transcript lines, and redrawing of the composer when server messages arrive asynchronously.
- Piped and redirected input keeps the one-line-per-message behavior.

### Changed

- Split the CLI into decoupled packages: `cli`, `headers`, `wsurl`, `keys`, `editor`, `composer`, `terminal`, and `session`, with `cmd/wsc` as a thin entrypoint. CLI behavior and the install path are unchanged.

## [0.1.0] - 2026-12-19

### Added

- Initial release of `wsc`, a command-line WebSocket client. Install with:
  ```bash
  go install github.com/AmirManshadi/wsclient/cmd/wsc@v0.1.0
  ```
- Accepts a `ws://` or `wss://` URL as an argument or prompts for one, then sends each line of standard input as a plain-text WebSocket message.
- Displays request headers, response headers, and server responses in separate sections, including rejected handshake headers and HTTP error bodies.
- Configurable request headers via repeatable `-H` / `--header` flags, with `Host` override support, blank `User-Agent` suppression, and validation that rejects handshake-managed headers and header injection.
- Handles server-pushed and multi-line text messages, binary responses as hex dumps, server-initiated close codes and reasons, graceful close on EOF or Ctrl+C, handshake timeouts, proxies, and abrupt disconnect errors.

[Unreleased]: https://github.com/AmirManshadi/wsclient/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/AmirManshadi/wsclient/releases/tag/v0.1.0
