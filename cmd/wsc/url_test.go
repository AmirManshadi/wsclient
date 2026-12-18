package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestParseWebSocketURL(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		wantString  string
		wantRequest string
	}{
		{
			name:        "ws with port and query",
			raw:         "ws://localhost:8080/chat/room?x=1",
			wantString:  "ws://localhost:8080/chat/room?x=1",
			wantRequest: "/chat/room?x=1",
		},
		{
			name:        "wss with empty path",
			raw:         "wss://example.com",
			wantString:  "wss://example.com",
			wantRequest: "/",
		},
		{
			name:        "uppercase scheme and surrounding space",
			raw:         "  WS://example.com/echo  ",
			wantString:  "ws://example.com/echo",
			wantRequest: "/echo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := parseWebSocketURL(tt.raw)
			if err != nil {
				t.Fatalf("parseWebSocketURL() error = %v", err)
			}
			if got := u.String(); got != tt.wantString {
				t.Errorf("u.String() = %q, want %q", got, tt.wantString)
			}
			if got := u.RequestURI(); got != tt.wantRequest {
				t.Errorf("u.RequestURI() = %q, want %q", got, tt.wantRequest)
			}
		})
	}
}

func TestParseWebSocketURLErrors(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{"empty", "   ", "URL is required"},
		{"http scheme", "http://example.com/ws", "must be ws:// or wss://"},
		{"https scheme", "https://example.com/ws", "must be ws:// or wss://"},
		{"missing scheme", "example.com/ws", "must be ws:// or wss://"},
		{"missing host", "ws:///chat", "must include a host"},
		{"port only", "ws://:8080/chat", "must include a host"},
		{"credentials in URL", "ws://user:pass@example.com/ws", "must not include a username or password"},
		{"fragment", "ws://example.com/ws#frag", "must not include a fragment"},
		{"bad URL", "ws://exa mple.com", "invalid URL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseWebSocketURL(tt.raw)
			if err == nil {
				t.Fatal("parseWebSocketURL() error = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("parseWebSocketURL() error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestPromptForURL(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantURL    string
		wantOut    string
		wantErrOut string
		wantErr    string
	}{
		{
			name:    "valid URL",
			input:   "ws://localhost:8080/echo\nhello\n",
			wantURL: "ws://localhost:8080/echo",
			wantOut: "WebSocket URL: \n",
		},
		{
			name:    "valid final line without newline",
			input:   "ws://localhost:8080/echo",
			wantURL: "ws://localhost:8080/echo",
			wantOut: "WebSocket URL: \n",
		},
		{
			name:       "invalid then valid",
			input:      "http://localhost:8080\nws://localhost:8080/echo\n",
			wantURL:    "ws://localhost:8080/echo",
			wantOut:    "WebSocket URL: \nWebSocket URL: \n",
			wantErrOut: "must be ws:// or wss://",
		},
		{
			name:       "empty line then valid",
			input:      "\nws://localhost:8080/echo\n",
			wantURL:    "ws://localhost:8080/echo",
			wantOut:    "WebSocket URL: \nWebSocket URL: \n",
			wantErrOut: "URL is required",
		},
		{
			name:    "immediate EOF",
			input:   "",
			wantErr: "no URL provided",
			wantOut: "WebSocket URL: \n",
		},
		{
			name:       "invalid final line at EOF",
			input:      "http://localhost:8080",
			wantErr:    "no valid URL provided",
			wantOut:    "WebSocket URL: \n",
			wantErrOut: "must be ws:// or wss://",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := bufio.NewReader(strings.NewReader(tt.input))
			var out, errOut bytes.Buffer

			u, err := promptForURL(in, &out, &errOut)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("promptForURL() error = %v, want it to contain %q", err, tt.wantErr)
				}
			} else {
				if err != nil {
					t.Fatalf("promptForURL() error = %v", err)
				}
				if got := u.String(); got != tt.wantURL {
					t.Errorf("URL = %q, want %q", got, tt.wantURL)
				}
			}

			if got := out.String(); got != tt.wantOut {
				t.Errorf("out = %q, want %q", got, tt.wantOut)
			}
			if tt.wantErrOut == "" {
				if got := errOut.String(); got != "" {
					t.Errorf("errOut = %q, want empty", got)
				}
			} else if !strings.Contains(errOut.String(), tt.wantErrOut) {
				t.Errorf("errOut = %q, want it to contain %q", errOut.String(), tt.wantErrOut)
			}
		})
	}
}

func TestPromptForURLPreservesBufferedMessages(t *testing.T) {
	in := bufio.NewReader(strings.NewReader("ws://localhost:8080/echo\nfirst\nsecond\n"))
	var out, errOut bytes.Buffer

	u, err := promptForURL(in, &out, &errOut)
	if err != nil {
		t.Fatalf("promptForURL() error = %v", err)
	}
	if u.Path != "/echo" {
		t.Fatalf("path = %q, want /echo", u.Path)
	}

	// The remainder of the buffered input must still be available to the
	// session loop after the URL has been consumed.
	var lines []string
	for {
		line, readErr := in.ReadString('\n')
		if line != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
		if readErr != nil {
			break
		}
	}
	if got := strings.Join(lines, ","); got != "first,second" {
		t.Fatalf("remaining input lines = %q, want first,second", got)
	}
}
