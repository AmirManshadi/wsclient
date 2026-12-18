package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRunHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		t.Run(arg, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(context.Background(), []string{arg}, strings.NewReader(""), &out, &errOut)

			if code != 0 {
				t.Fatalf("run() code = %d, want 0", code)
			}
			if errOut.Len() != 0 {
				t.Errorf("stderr = %q, want empty", errOut.String())
			}
			for _, want := range []string{
				"Usage: wsclient [options] [ws://host/path]",
				"-H, --header \"Name: Value\"",
				"-timeout duration",
				"cannot be set with -H",
			} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("help output missing %q:\n%s", want, out.String())
				}
			}
		})
	}
}

func TestParseFlagsHeaderAliasesAndDefaults(t *testing.T) {
	cfg, help, err := parseFlags([]string{
		"-H", "X-One: 1",
		"--header", "X-Two: 2",
		"ws://example.com/chat",
	})
	if err != nil {
		t.Fatalf("parseFlags() error = %v", err)
	}
	if help {
		t.Fatal("parseFlags() help = true, want false")
	}
	if cfg.timeout != defaultHandshakeTimeout {
		t.Errorf("timeout = %s, want %s", cfg.timeout, defaultHandshakeTimeout)
	}
	if cfg.rawURL != "ws://example.com/chat" {
		t.Errorf("rawURL = %q, want ws://example.com/chat", cfg.rawURL)
	}
	if got := strings.Join(cfg.rawHeaders, "|"); got != "X-One: 1|X-Two: 2" {
		t.Errorf("rawHeaders = %q, want [X-One: 1 X-Two: 2]", got)
	}
}

func TestRunUsageErrors(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		input       string
		wantErr     string
		wantOut     string
		wantHintOut bool
	}{
		{
			name:        "unknown flag",
			args:        []string{"-nope"},
			wantErr:     "flag provided but not defined",
			wantHintOut: true,
		},
		{
			name:        "missing flag value",
			args:        []string{"-H"},
			wantErr:     "flag needs an argument",
			wantHintOut: true,
		},
		{
			name:        "invalid timeout",
			args:        []string{"-timeout", "soon", "ws://example.com"},
			wantErr:     "invalid value",
			wantHintOut: true,
		},
		{
			name:    "negative timeout",
			args:    []string{"-timeout", "-1s", "ws://example.com"},
			wantErr: "timeout must not be negative",
		},
		{
			name:        "too many URLs",
			args:        []string{"ws://one.example", "ws://two.example"},
			wantErr:     "expected at most one URL argument, got 2",
			wantHintOut: true,
		},
		{
			name:    "header without colon",
			args:    []string{"-H", "NoColon", "ws://example.com"},
			wantErr: "expected \"Name: Value\"",
		},
		{
			name:    "invalid header name",
			args:    []string{"-H", "Bad Name: x", "ws://example.com"},
			wantErr: "invalid header name",
		},
		{
			name:    "handshake-managed header",
			args:    []string{"-H", "Upgrade: websocket", "ws://example.com"},
			wantErr: "managed automatically",
		},
		{
			name:    "framing header",
			args:    []string{"-H", "Content-Length: 5", "ws://example.com"},
			wantErr: "managed automatically",
		},
		{
			name:    "empty host header",
			args:    []string{"-H", "Host:", "ws://example.com"},
			wantErr: "requires a non-empty value",
		},
		{
			name:    "http URL",
			args:    []string{"http://example.com/ws"},
			wantErr: "URL scheme must be ws:// or wss://",
		},
		{
			name:    "credentials in URL",
			args:    []string{"ws://user:pass@example.com/ws"},
			wantErr: "must not include a username or password",
		},
		{
			name:    "no URL and no input",
			wantErr: "no URL provided",
			wantOut: "WebSocket URL: \n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(context.Background(), tt.args, strings.NewReader(tt.input), &out, &errOut)

			if code != 2 {
				t.Fatalf("run() code = %d, want 2\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
			}
			if !strings.Contains(errOut.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tt.wantErr)
			}
			if tt.wantHintOut && !strings.Contains(errOut.String(), "Run 'wsclient -h' for usage.") {
				t.Errorf("stderr = %q, want usage hint", errOut.String())
			}
			if tt.wantOut != "" && out.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out.String(), tt.wantOut)
			}
			if tt.wantOut == "" && (strings.Contains(out.String(), "Request Headers") || strings.Contains(out.String(), "Response")) {
				t.Errorf("stdout should not contain connection sections on usage errors:\n%s", out.String())
			}
		})
	}
}

func TestRunAppliesHostUserAgentAndCustomHeaders(t *testing.T) {
	seen := make(chan capturedRequest, 1)
	baseURL := startTestServer(t, echoHandler(seen))

	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{
		"-H", "Host: virtual.example",
		"-H", "User-Agent:",
		"-H", "Origin: https://client.example",
		"-H", "Cookie: session=abc",
		"-H", "Sec-WebSocket-Protocol: chat",
		baseURL + "/headers",
	}, strings.NewReader(""), &out, &errOut)

	if code != 0 {
		t.Fatalf("run() code = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", errOut.String())
	}

	wantRequestSection := "Request Headers\n---------------\n" +
		"GET /headers HTTP/1.1\n" +
		"Host: virtual.example\n" +
		"Connection: Upgrade\n" +
		"Cookie: session=abc\n" +
		"Origin: https://client.example\n" +
		"Sec-WebSocket-Key: <generated>\n" +
		"Sec-WebSocket-Protocol: chat\n" +
		"Sec-WebSocket-Version: 13\n" +
		"Upgrade: websocket\n\n"
	if !strings.Contains(out.String(), wantRequestSection) {
		t.Errorf("stdout missing overridden request headers section.\nwant:\n%s\ngot:\n%s", wantRequestSection, out.String())
	}
	if strings.Contains(out.String(), "Sec-Websocket-Protocol") {
		t.Errorf("stdout should use the conventional Sec-WebSocket-Protocol spelling:\n%s", out.String())
	}
	if strings.Contains(out.String(), "User-Agent") {
		t.Errorf("stdout should omit a blank User-Agent header:\n%s", out.String())
	}

	req := <-seen
	if req.host != "virtual.example" {
		t.Errorf("server saw Host %q, want virtual.example", req.host)
	}
	if got := req.header.Get("User-Agent"); got != "" {
		t.Errorf("server saw User-Agent %q, want empty", got)
	}
	if got := req.header.Get("Origin"); got != "https://client.example" {
		t.Errorf("server saw Origin %q, want https://client.example", got)
	}
	if got := req.header.Get("Cookie"); got != "session=abc" {
		t.Errorf("server saw Cookie %q, want session=abc", got)
	}
	if got := req.header.Get("Sec-Websocket-Protocol"); got != "chat" {
		t.Errorf("server saw Sec-Websocket-Protocol %q, want chat", got)
	}
}
