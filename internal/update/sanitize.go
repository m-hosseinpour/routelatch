package update

import "strings"

// sanitizeText neutralizes control and bidirectional formatting characters and
// bounds the length of untrusted text before it is embedded in an error that a
// user-facing surface may display.
func sanitizeText(s string) string {
	const (
		maxRunes = 120
		ellipsis = "..."
	)
	var b strings.Builder
	written := 0
	for _, r := range s {
		if written >= maxRunes {
			b.WriteString(ellipsis)
			break
		}
		switch {
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
			b.WriteByte('?')
		case r == '\u061c', r == '\u200b', r == '\u200e', r == '\u200f',
			r == '\u2028', r == '\u2029',
			r >= '\u202a' && r <= '\u202e',
			r >= '\u2066' && r <= '\u2069':
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
		written++
	}
	return b.String()
}
