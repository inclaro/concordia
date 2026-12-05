package strictjson_test

import (
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/strictjson"
)

func TestObjectRejectsAmbiguousJSON(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, data, want string }{
		{"duplicate", `{"a":1,"a":2}`, `duplicate key "a"`},
		{"escaped duplicate", `{"a":1,"\u0061":2}`, `duplicate key "a"`},
		{"case", `{"A":1}`, `unknown key "A"`},
		{"trailing", `{"a":1}{}`, "trailing data"},
		{"trailing garbage", `{"a":1}x`, "trailing data"},
		{"array", `[]`, "object"},
		{"null", `null`, "object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := strictjson.Object([]byte(tt.data), []string{"a"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Object = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestObjectPreservesRawValues(t *testing.T) {
	t.Parallel()

	got, err := strictjson.Object([]byte(` {"a":{"n":1e999},"A":[true,null]} `), nil)
	if err != nil {
		t.Fatal(err)
	}

	if string(got["a"]) != `{"n":1e999}` || string(got["A"]) != `[true,null]` {
		t.Fatalf("values = %s", got)
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, data string
		valid      bool
	}{
		{"nested duplicate", `{"a":{"b":1,"b":2}}`, false},
		{"array duplicate", `[{"a":1,"a":2}]`, false},
		{"trailing", `{} {}`, false},
		{"incomplete object", `{"a":`, false},
		{"missing value", `{"a":}`, false},
		{"trailing comma", `[1,]`, false},
		{"wrong closer", `{"a":1]`, false},
		{"empty", ``, false},
		{"separate objects", `[{"a":1},{"a":2}]`, true},
		{"large number", `1e999`, true},
		{"scalar", `null`, true},
		{"depth limit", strings.Repeat("[", 10000) + "0" + strings.Repeat("]", 10000), true},
		{"excess depth", strings.Repeat("[", 10001) + "0" + strings.Repeat("]", 10001), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := strictjson.Check([]byte(tt.data))
			if (err == nil) != tt.valid {
				t.Fatalf("Check error = %v, want valid %v", err, tt.valid)
			}
		})
	}
}
