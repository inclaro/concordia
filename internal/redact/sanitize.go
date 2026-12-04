package redact

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Sanitize makes text from repository content, provider output, or node names safe to print to a
// terminal, or to write to SARIF or JUnit. It replaces each ANSI escape character and other
// control character, DEL, C1 control, invalid UTF-8 byte, and invisible or bidirectional
// formatting character with a visible escape such as `\x1b` or `\u202e`. Newline and tab stay.
// Text without such characters is returned unchanged.
func Sanitize(text string) string { return sanitize(text, false) }

// SanitizeLine is Sanitize for text that must stay on one line (a node name, a message in a
// list): a newline is escaped too, as `\n`. Tab stays.
func SanitizeLine(text string) string { return sanitize(text, true) }

func sanitize(text string, oneLine bool) string {
	if !needsEscape(text, oneLine) {
		return text
	}

	var out strings.Builder

	for i := 0; i < len(text); {
		char, size := utf8.DecodeRuneInString(text[i:])

		switch {
		case char == utf8.RuneError && size <= 1:
			fmt.Fprintf(&out, `\x%02x`, text[i])
		case char == '\n' && oneLine:
			out.WriteString(`\n`)
		case char == '\r':
			out.WriteString(`\r`)
		case isUnsafe(char):
			out.WriteString(escapeRune(char))
		default:
			out.WriteRune(char)
		}

		i += size
	}

	return out.String()
}

func needsEscape(text string, oneLine bool) bool {
	if !utf8.ValidString(text) {
		return true
	}

	for _, r := range text {
		if isUnsafe(r) || oneLine && r == '\n' {
			return true
		}
	}

	return false
}

// unsafeRanges are invisible formatting characters that can disguise displayed text.
var unsafeRanges = [...][2]rune{
	{0x200b, 0x200f}, {0x2028, 0x202e}, {0x2060, 0x2064},
	{0x2066, 0x2069}, {0xfeff, 0xfeff}, {0xE0000, 0xE007F},
}

// isUnsafe excludes newline and tab, which the caller handles separately.
func isUnsafe(char rune) bool {
	if char == '\n' || char == '\t' {
		return false
	}

	for _, span := range unsafeRanges {
		if char >= span[0] && char <= span[1] {
			return true
		}
	}

	return unicode.Is(unicode.Cc, char)
}

// latin1Max is the first rune that needs four hex digits.
const latin1Max = 0x100

func escapeRune(r rune) string {
	if r < latin1Max {
		return fmt.Sprintf(`\x%02x`, r)
	}

	return fmt.Sprintf(`\u%04x`, r)
}
