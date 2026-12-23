package cli

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/diag"
)

func TestModelValidateJUnitEscapesControlCharacters(t *testing.T) {
	t.Parallel()

	text := renderModelValidateJUnit([]diag.Diagnostic{diag.New(diag.INT001, diag.Detail("bad\x1b<&"))})
	if strings.ContainsRune(text, '\x1b') || !strings.Contains(text, "&lt;&amp;") {
		t.Errorf("unsafe XML: %q", text)
	}
}
