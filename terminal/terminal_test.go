package terminal

import (
	"bytes"
	"testing"
)

func TestCRLFWriter(t *testing.T) {
	var out bytes.Buffer
	w := NewCRLFWriter(&out)

	if n, err := w.Write([]byte("one\ntwo\r\nthree")); err != nil || n != len("one\ntwo\r\nthree") {
		t.Fatalf("Write() = (%d,%v), want (%d,nil)", n, err, len("one\ntwo\r\nthree"))
	}
	out.Reset()
	// First chunk ends in CR, so the next LF is not doubled.
	if _, err := w.Write([]byte("a\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("\nb\nc")); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "a\r\nb\r\nc"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestFDRejectsNonTerminalValues(t *testing.T) {
	var buf bytes.Buffer
	for _, value := range []any{nil, "stdin", &buf} {
		if _, ok := FD(value); ok {
			t.Errorf("FD(%T) = true, want false", value)
		}
	}
}
