package cli

import (
	"bytes"
	"testing"
)

// TestSafeLogWriter: a job's log reaches the terminal with its controls
// escaped, but for newlines, tabs and carriage returns, whatever the writes it arrives in.
func TestSafeLogWriter(t *testing.T) {
	log := "pushed by eve\x1b]0;pwned\x07\n\tnumpy \x1b[2Jé\xff ok\r\n"
	want := "pushed by eve\\x1b]0;pwned\\x07\n\tnumpy \\x1b[2Jé\ufffd ok\r\n"

	for size := 1; size <= len(log); size++ {
		var out bytes.Buffer

		w := &safeLogWriter{w: &out}
		for i := 0; i < len(log); i += size {
			if _, err := w.Write([]byte(log[i:min(i+size, len(log))])); err != nil {
				t.Fatal(err)
			}
		}

		w.flush()

		if out.String() != want {
			t.Fatalf("writes of %d bytes: %q, want %q", size, out.String(), want)
		}
	}

	var out bytes.Buffer

	w := &safeLogWriter{w: &out}
	_, _ = w.Write([]byte("cut \xc3"))
	w.flush()

	if out.String() != "cut \ufffd" {
		t.Fatalf("a log that ends in a cut character: %q", out.String())
	}
}
