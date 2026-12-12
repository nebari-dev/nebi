package cli

import (
	"io"
	"unicode/utf8"
)

// safeLogWriter writes a job's log to a terminal with the characters
// terminalSafe escapes written as escapes, but for newlines, tabs and
// carriage returns, which keep the log's layout and pixi's progress lines;
// none of them changes the terminal's state. A job's log holds text a teammate wrote, such as
// who pushed a version or its description, and pixi's output for a
// manifest a teammate wrote: an escape sequence in it must not clear the
// screen or set the window title. A byte that is not UTF-8 is written as
// U+FFFD, as a log read from the app arrives, so both paths print the
// same. A character split across two writes is held until the next.
type safeLogWriter struct {
	w io.Writer
	// held is the start of a character the last write ended in.
	held []byte
}

func (s *safeLogWriter) Write(p []byte) (int, error) {
	data := append(s.held, p...)
	s.held = nil

	// Hold back an incomplete character at the end.
	for i := max(0, len(data)-utf8.UTFMax+1); i < len(data); i++ {
		if utf8.RuneStart(data[i]) && !utf8.FullRune(data[i:]) {
			s.held = append([]byte(nil), data[i:]...)
			data = data[:i]

			break
		}
	}

	if _, err := io.WriteString(s.w, logSafe(data)); err != nil {
		return 0, err
	}

	return len(p), nil
}

// flush writes a character the log ended in the middle of, as U+FFFD.
func (s *safeLogWriter) flush() {
	if len(s.held) > 0 {
		_, _ = io.WriteString(s.w, logSafe(s.held))
		s.held = nil
	}
}

// logSafe is data as safeLogWriter writes it.
func logSafe(data []byte) string {
	out := make([]byte, 0, len(data))

	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])

		switch {
		case r == utf8.RuneError && size == 1:
			out = utf8.AppendRune(out, utf8.RuneError)
		case r != '\n' && r != '\t' && r != '\r' && unsafeRune(r):
			out = append(out, escapeRune(r)...)
		default:
			out = append(out, data[i:i+size]...)
		}

		i += size
	}

	return string(out)
}
