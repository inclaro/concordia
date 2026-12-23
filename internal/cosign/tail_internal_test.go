package cosign

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLastCharsPreservesUTF8(t *testing.T) {
	for _, n := range []int{0, 1, 3, 5} {
		got := lastChars(strings.Repeat("é", 4), n)
		if !utf8.ValidString(got) {
			t.Fatalf("tail %d = %q", n, got)
		}
	}
}
