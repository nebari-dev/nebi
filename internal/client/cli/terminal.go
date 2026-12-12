package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// terminalSafe is s with every character that can change what a terminal
// shows written as a Go escape: the C0 controls (\n, \t, \x1b and the
// others), DEL, the C1 controls, the Unicode bidirectional controls, the
// line and paragraph separators, and a byte that is not UTF-8. Human
// output passes it every value that comes from a file or a server, which a
// teammate may have written, so a value such as "numpy\x1b[2J" is printed
// as those characters and cannot clear the screen, move the cursor, set
// the window title or reorder a line. JSON output keeps the values exact.
//
// A backslash is kept as it is, so a value that holds the text "\x1b" and
// one that holds the character look the same; neither reaches the
// terminal as a control.
func terminalSafe(s string) string {
	if !needsEscape(s) {
		return s
	}

	var b strings.Builder

	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])

		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case unsafeRune(r):
			b.WriteString(escapeRune(r))
		default:
			b.WriteString(s[i : i+size])
		}

		i += size
	}

	return b.String()
}

// needsEscape says whether terminalSafe changes s.
func needsEscape(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}

	return strings.ContainsFunc(s, unsafeRune)
}

// unsafeRune says whether terminalSafe escapes r.
func unsafeRune(r rune) bool {
	switch {
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		// The bidirectional controls: ALM, LRM, RLM, LRE to RLO, LRI to PDI.
		return true
	case r == 0x2028, r == 0x2029:
		return true
	}

	return false
}

// escapeRune is r as Go writes it in a quoted string: \n, \t and \r by
// name, another ASCII control as \xNN, and the others (C1 controls
// included, so they differ from a byte that is not UTF-8) as \uNNNN.
func escapeRune(r rune) string {
	switch r {
	case '\n':
		return `\n`
	case '\t':
		return `\t`
	case '\r':
		return `\r`
	}

	if r < 0x80 {
		return fmt.Sprintf(`\x%02x`, r)
	}

	return fmt.Sprintf(`\u%04x`, r)
}
