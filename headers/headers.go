// Package headers parses, validates, and renders WebSocket upgrade headers.
package headers

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// defaultUserAgent mirrors net/http's default User-Agent, which Request.Write
// adds to the WebSocket upgrade request when no User-Agent header is supplied.
const defaultUserAgent = "Go-http-client/1.1"

// Headers managed by the WebSocket dialer or net/http's request writer.
// Accepting them from the user would either be dropped or rejected during the
// handshake, so they are refused up front with a clearer error.
var managedHeaders = map[string]struct{}{
	// WebSocket handshake
	"upgrade":                  {},
	"connection":               {},
	"sec-websocket-key":        {},
	"sec-websocket-version":    {},
	"sec-websocket-extensions": {},
	// HTTP request framing
	"content-length":    {},
	"transfer-encoding": {},
	"trailer":           {},
}

// Parse turns repeatable "Name: Value" flag values into request
// headers. Header names are canonicalized and repeated names keep all values.
func Parse(values []string) (http.Header, error) {
	headers := make(http.Header)

	for i, raw := range values {
		name, value, ok := strings.Cut(raw, ":")
		if !ok {
			return nil, fmt.Errorf("header %d: expected \"Name: Value\"", i+1)
		}

		name = strings.Trim(name, " \t")
		value = strings.Trim(value, " \t")

		if name == "" {
			return nil, fmt.Errorf("header %d: name must not be empty", i+1)
		}
		if !isHeaderNameToken(name) {
			return nil, fmt.Errorf("header %d: invalid header name %q", i+1, name)
		}
		if err := validateHeaderValue(value); err != nil {
			return nil, fmt.Errorf("header %q: %w", name, err)
		}

		canonical := http.CanonicalHeaderKey(name)
		lower := strings.ToLower(canonical)
		if _, managed := managedHeaders[lower]; managed {
			return nil, fmt.Errorf("header %q is managed automatically and cannot be set", canonical)
		}

		if lower == "host" {
			if value == "" {
				return nil, errors.New("header \"Host\" requires a non-empty value")
			}
			if _, exists := headers[canonical]; exists {
				return nil, errors.New("header \"Host\" may only be specified once")
			}
		}

		headers[canonical] = append(headers[canonical], value)
	}

	return headers, nil
}

// isHeaderNameToken reports whether s is a valid HTTP token (RFC 9110).
func isHeaderNameToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z',
			c >= 'A' && c <= 'Z',
			c >= '0' && c <= '9':
			continue
		case strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)):
			continue
		default:
			return false
		}
	}
	return true
}

func validateHeaderValue(value string) error {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\t' {
			continue
		}
		if c < 0x20 || c == 0x7f {
			return errors.New("value contains control characters")
		}
	}
	return nil
}

// FormatRequest renders the upgrade request that the dialer will send.
// The Sec-WebSocket-Key is generated inside the dialer for each connection, so
// it is shown as a placeholder rather than a concrete value.
func FormatRequest(u *url.URL, configured http.Header) string {
	lines := []string{
		fmt.Sprintf("%s %s HTTP/1.1", http.MethodGet, u.RequestURI()),
		"Host: " + requestHost(u, configured),
	}

	if ua, ok := userAgentLine(configured); ok {
		lines = append(lines, "User-Agent: "+ua)
	}

	// Start from the configured headers, dropping the ones handled above.
	// gorilla/websocket stores Sec-WebSocket-Protocol under its conventional
	// spelling even though the map key is canonicalized on input.
	sent := make(http.Header, len(configured)+4)
	for key, values := range configured {
		if key == "Host" || key == "User-Agent" {
			continue
		}
		if key == "Sec-Websocket-Protocol" {
			key = "Sec-WebSocket-Protocol"
		}
		sent[key] = append([]string(nil), values...)
	}

	// Headers added by the dialer itself.
	sent["Upgrade"] = []string{"websocket"}
	sent["Connection"] = []string{"Upgrade"}
	sent["Sec-WebSocket-Key"] = []string{"<generated>"}
	sent["Sec-WebSocket-Version"] = []string{"13"}

	keys := make([]string, 0, len(sent))
	for key := range sent {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		for _, value := range sent[key] {
			lines = append(lines, key+": "+value)
		}
	}

	return strings.Join(lines, "\n")
}

func requestHost(u *url.URL, configured http.Header) string {
	if values := configured.Values("Host"); len(values) > 0 && values[0] != "" {
		return values[0]
	}
	return u.Host
}

// userAgentLine reports the User-Agent header that net/http will write. A
// configured empty value suppresses the default User-Agent entirely.
func userAgentLine(configured http.Header) (string, bool) {
	values, ok := configured["User-Agent"]
	if !ok {
		return defaultUserAgent, true
	}
	if len(values) == 0 {
		return "", false
	}
	ua := strings.Trim(values[0], " \t")
	if ua == "" {
		return "", false
	}
	return ua, true
}

// FormatResponse renders the HTTP status line and headers from the
// WebSocket upgrade response. Keys and values are kept separate from any
// response body or messages.
func FormatResponse(resp *http.Response) string {
	status := strings.TrimSpace(resp.Proto + " " + resp.Status)
	if status == "" {
		status = fmt.Sprintf("HTTP/%d.%d %d", resp.ProtoMajor, resp.ProtoMinor, resp.StatusCode)
	}

	lines := []string{status}
	keys := make([]string, 0, len(resp.Header))
	for key := range resp.Header {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		for _, value := range resp.Header[key] {
			lines = append(lines, key+": "+value)
		}
	}

	return strings.Join(lines, "\n")
}
