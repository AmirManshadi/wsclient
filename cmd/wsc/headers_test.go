package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestParseHeaders(t *testing.T) {
	headers, err := parseHeaders([]string{
		"Authorization: Bearer token",
		"X-Trace:   one  ",
		"x-trace: two",
		"X-Empty:",
		"X-Colons: a:b:c",
		"Origin:\thttps://example.com",
		"Host: custom.example:8443",
	})
	if err != nil {
		t.Fatalf("parseHeaders() error = %v", err)
	}

	checks := []struct {
		key  string
		want []string
	}{
		{"Authorization", []string{"Bearer token"}},
		{"X-Trace", []string{"one", "two"}},
		{"X-Empty", []string{""}},
		{"X-Colons", []string{"a:b:c"}},
		{"Origin", []string{"https://example.com"}},
		{"Host", []string{"custom.example:8443"}},
	}
	for _, check := range checks {
		got := headers[check.key]
		if strings.Join(got, "\x00") != strings.Join(check.want, "\x00") {
			t.Errorf("headers[%q] = %q, want %q", check.key, got, check.want)
		}
	}
}

func TestParseHeadersErrors(t *testing.T) {
	tests := []struct {
		name    string
		values  []string
		wantErr string
	}{
		{"missing colon", []string{"Authorization Bearer secret"}, "expected \"Name: Value\""},
		{"empty name", []string{": value"}, "name must not be empty"},
		{"invalid name", []string{"Bad Name: value"}, "invalid header name"},
		{"header injection", []string{"X-Test: ok\r\nInjected: yes"}, "control characters"},
		{"null in value", []string{"X-Test: a\x00b"}, "control characters"},
		{"upgrade reserved", []string{"Upgrade: h2c"}, "managed automatically"},
		{"connection reserved", []string{"connection: keep-alive"}, "managed automatically"},
		{"key reserved", []string{"Sec-WebSocket-Key: abc"}, "managed automatically"},
		{"version reserved", []string{"sec-websocket-version: 8"}, "managed automatically"},
		{"extensions reserved", []string{"Sec-WebSocket-Extensions: x"}, "managed automatically"},
		{"content length reserved", []string{"Content-Length: 10"}, "managed automatically"},
		{"transfer encoding reserved", []string{"Transfer-Encoding: chunked"}, "managed automatically"},
		{"trailer reserved", []string{"Trailer: X-Sum"}, "managed automatically"},
		{"empty host", []string{"Host:"}, "requires a non-empty value"},
		{"duplicate host", []string{"Host: a", "host: b"}, "may only be specified once"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseHeaders(tt.values)
			if err == nil {
				t.Fatal("parseHeaders() error = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("parseHeaders() error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseHeadersDoesNotLeakRejectedValues(t *testing.T) {
	_, err := parseHeaders([]string{"Authorization Bearer super-secret-token"})
	if err == nil {
		t.Fatal("parseHeaders() error = nil, want error")
	}
	if strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("error leaked header value: %q", err)
	}
}

func TestParseHeadersAllowsSubprotocol(t *testing.T) {
	headers, err := parseHeaders([]string{"Sec-WebSocket-Protocol: chat, superchat"})
	if err != nil {
		t.Fatalf("parseHeaders() error = %v", err)
	}
	if got := headers.Get("Sec-Websocket-Protocol"); got != "chat, superchat" {
		t.Fatalf("subprotocol = %q, want %q", got, "chat, superchat")
	}
}

func TestFormatRequestHeaders(t *testing.T) {
	u, err := url.Parse("ws://example.com:8080/chat/room?x=1")
	if err != nil {
		t.Fatal(err)
	}
	headers, err := parseHeaders([]string{
		"Authorization: Bearer token",
		"X-Trace: one",
		"X-Trace: two",
	})
	if err != nil {
		t.Fatal(err)
	}

	got := formatRequestHeaders(u, headers)
	want := strings.Join([]string{
		"GET /chat/room?x=1 HTTP/1.1",
		"Host: example.com:8080",
		"User-Agent: Go-http-client/1.1",
		"Authorization: Bearer token",
		"Connection: Upgrade",
		"Sec-WebSocket-Key: <generated>",
		"Sec-WebSocket-Version: 13",
		"Upgrade: websocket",
		"X-Trace: one",
		"X-Trace: two",
	}, "\n")
	if got != want {
		t.Fatalf("formatRequestHeaders() =\n%s\n\nwant:\n%s", got, want)
	}
}

func TestFormatRequestHeadersOverrides(t *testing.T) {
	u, err := url.Parse("wss://example.com/socket")
	if err != nil {
		t.Fatal(err)
	}
	headers, err := parseHeaders([]string{
		"Host: virtual.example",
		"User-Agent: my-client/1.0",
		"Sec-WebSocket-Protocol: chat",
	})
	if err != nil {
		t.Fatal(err)
	}

	got := formatRequestHeaders(u, headers)
	for _, wantLine := range []string{
		"GET /socket HTTP/1.1",
		"Host: virtual.example",
		"User-Agent: my-client/1.0",
		"Sec-WebSocket-Protocol: chat",
	} {
		if !strings.Contains(got, wantLine+"\n") && !strings.HasSuffix(got, wantLine) {
			t.Errorf("formatRequestHeaders() missing %q:\n%s", wantLine, got)
		}
	}
	for _, unwanted := range []string{
		"Host: example.com",
		"Go-http-client/1.1",
		"Sec-Websocket-Protocol",
	} {
		if strings.Contains(got, unwanted) {
			t.Errorf("formatRequestHeaders() unexpectedly contains %q:\n%s", unwanted, got)
		}
	}
}

func TestFormatRequestHeadersSuppressesBlankUserAgent(t *testing.T) {
	u, err := url.Parse("ws://example.com")
	if err != nil {
		t.Fatal(err)
	}
	headers, err := parseHeaders([]string{"User-Agent:"})
	if err != nil {
		t.Fatal(err)
	}

	got := formatRequestHeaders(u, headers)
	if strings.Contains(got, "User-Agent") {
		t.Fatalf("formatRequestHeaders() should omit User-Agent:\n%s", got)
	}
	if !strings.HasPrefix(got, "GET / HTTP/1.1\nHost: example.com\n") {
		t.Fatalf("formatRequestHeaders() request line/host wrong:\n%s", got)
	}
}

func TestFormatResponseHeaders(t *testing.T) {
	resp := &http.Response{
		Proto:  "HTTP/1.1",
		Status: "101 Switching Protocols",
		Header: http.Header{
			"Upgrade":              {"websocket"},
			"Connection":           {"Upgrade"},
			"Sec-Websocket-Accept": {"abc123"},
			"Set-Cookie":           {"a=1", "b=2"},
		},
	}

	got := formatResponseHeaders(resp)
	want := strings.Join([]string{
		"HTTP/1.1 101 Switching Protocols",
		"Connection: Upgrade",
		"Sec-Websocket-Accept: abc123",
		"Set-Cookie: a=1",
		"Set-Cookie: b=2",
		"Upgrade: websocket",
	}, "\n")
	if got != want {
		t.Fatalf("formatResponseHeaders() =\n%s\n\nwant:\n%s", got, want)
	}
}
