package redact_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/redact"
)

func TestRedactAliasSecrets(t *testing.T) {
	cases := []struct{ name, in string }{
		{"scalar", "shared: &s hunter2hunter2\ndb_password: *s\n"},
		{"quoted scalar", "shared: &s \"hunter2hunter2\"\ndb_password: *s\n"},
		{"block scalar", "shared: &s |\n  hunter2hunter2\ndb_password: *s\n"},
		{"merge", "base: &m\n  password: hunter2hunter2\nprod:\n  <<: *m\n"},
		{"secret merge", "base: &m\n  data:\n    value: hunter2hunter2\nprod:\n  kind: Secret\n  <<: *m\n"},
		{"merge sequence", "base: &m\n  data:\n    value: hunter2hunter2\nprod:\n  kind: Secret\n  <<: [*m]\n"},
		{"collection", "base: &m\n  value: hunter2hunter2\ncredentials: *m\n"},
		{"nested scalar", "base: &s hunter2hunter2\ncredentials:\n  value: *s\n"},
		{"cycle", "a: &a\n  b: *a\n  password: hunter2hunter2\n"},
		{"sensitive cycle", "credentials: &a\n  b: *a\n  value: hunter2hunter2\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := redact.Default().Redact("values.yaml", tc.in)
			if strings.Contains(got, "hunter2hunter2") {
				t.Fatalf("secret remains: %s", got)
			}
		})
	}
}

func TestRedactSensitiveReferences(t *testing.T) {
	cases := []struct {
		name, key, value string
		keep             bool
	}{
		{"embedded marker", "password", "prefix [REDACTED:token] realsecret123", false},
		{"marker", "password", "[REDACTED:token]", true},
		{"shell concatenation", "password", "$(a) hardcoded_secret $(b)", false},
		{"template default", "password", `{{ .Values.pw | default "hardcoded" }}`, false},
		{"shell reference", "password", "$(vault read pw)", true},
		{"nested shell reference", "password", "$(vault read $(path))", true},
		{"template reference", "password", "{{ .Values.pw }}", true},
		{"url key", "DB_PASSWORD_URL", "literal-secret", false},
		{"uri key", "DB_PASSWORD_URI", "literal-secret", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := redact.Default().RedactValue(tc.key, tc.value)
			if (got == tc.value) != tc.keep {
				t.Fatalf("RedactValue = %q, keep = %v", got, tc.keep)
			}
		})
	}
}

func TestRedactAdditionalTokenShapes(t *testing.T) {
	cases := []struct{ name, secret string }{
		{"hugging face", "hf_" + strings.Repeat("a", 34)},
		{"slack", "https://hooks.slack.com/services/T123/B456/abcdef"},
		{"discord", "https://discord.com/api/webhooks/123/abc_def"},
		{"pypi", "pypi-AgEIcHlwaS5vcmc" + strings.Repeat("a", 50)},
		{"vault", "hvs." + strings.Repeat("a", 24)},
		{"age", "AGE-SECRET-KEY-1" + strings.Repeat("Q", 58)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := redact.Default().RedactValue("", tc.secret)
			if strings.Contains(got, tc.secret) {
				t.Fatalf("secret remains: %s", got)
			}
		})
	}
}

func TestRedactAdditionalVariableFiles(t *testing.T) {
	for _, ext := range []string{"tf", "hcl", "toml", "ini", "properties", "ps1"} {
		t.Run(ext, func(t *testing.T) {
			got, _ := redact.Default().Redact("main."+ext, "password = \"hunter2hunter2\"\n")
			if strings.Contains(got, "hunter2hunter2") {
				t.Fatalf("secret remains: %s", got)
			}
		})
	}
}

func TestSanitizeUnicodeTags(t *testing.T) {
	if got := redact.Sanitize("a\U000E0041b"); strings.ContainsRune(got, '\U000E0041') {
		t.Fatalf("tag remains: %q", got)
	}
}
