package cosign

import (
	"strings"
	"unicode/utf8"
)

func lastChars(text string, n int) string {
	text = strings.TrimSpace(text)
	if len(text) > n {
		tail := text[len(text)-n:]
		for tail != "" && !utf8.RuneStart(tail[0]) {
			tail = tail[1:]
		}

		return tail
	}

	return text
}
