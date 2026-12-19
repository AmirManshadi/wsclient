// Package wsurl validates and prompts for ws:// and wss:// URLs.
package wsurl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// Parse validates and normalizes a ws:// or wss:// URL.
func Parse(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("URL is required")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}

	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return nil, fmt.Errorf("URL scheme must be ws:// or wss:// (got %q)", u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, errors.New("URL must include a host")
	}
	if u.User != nil {
		return nil, errors.New("URL must not include a username or password; send credentials with -H 'Authorization: ...' instead")
	}
	if u.Fragment != "" {
		return nil, errors.New("URL must not include a fragment")
	}

	return u, nil
}

// Prompt reads a URL from in, reprompting after invalid input. It uses
// the same reader that later supplies messages so buffered input is not lost.
func Prompt(in *bufio.Reader, out, errOut io.Writer) (*url.URL, error) {
	for {
		fmt.Fprint(out, "WebSocket URL: ")

		line, err := in.ReadString('\n')
		fmt.Fprintln(out)

		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("reading URL: %w", err)
		}
		if err != nil && len(line) == 0 {
			return nil, errors.New("no URL provided")
		}

		u, parseErr := Parse(line)
		if parseErr == nil {
			return u, nil
		}

		fmt.Fprintf(errOut, "Error: %v\n", parseErr)
		if err != nil {
			// EOF with an invalid final line: there is nothing left to read.
			return nil, errors.New("no valid URL provided")
		}
	}
}
