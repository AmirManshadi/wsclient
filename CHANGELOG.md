# Changelog

All notable changes to this project are documented in this file. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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

[0.1.0]: https://github.com/AmirManshadi/wsclient/releases/tag/v0.1.0
