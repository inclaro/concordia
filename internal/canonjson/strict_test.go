package canonjson_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/canonjson"
)

func TestCanonicalizeRejectsAmbiguousJSON(t *testing.T) {
	for _, tc := range []struct{ name, input, problem string }{
		{"objects", `{"a":1} {"b":2}`, "trailing data"},
		{"array", `[1] 2`, "trailing data"},
		{"garbage", `{} x`, "trailing data"},
		{"duplicate", `{"a":1,"a":2}`, `duplicate key "a"`},
		{"nested", `{"a":{"b":1,"b":1}}`, `duplicate key "b"`},
		{"escaped", `{"a":1,"\u0061":2}`, `duplicate key "a"`},
		{"overflow", `1e400`, "out of range"},
		{"incomplete", `[1`, "unexpected end"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := canonjson.Canonicalize([]byte(tc.input))
			if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("error = %v, want %q", err, tc.problem)
			}
		})
	}
}

func TestCanonicalizeNormalizesNumbers(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"fraction", "1.0", "1"}, {"exponent", "1e0", "1"},
		{"negative integer zero", "-0", "0"}, {"negative float zero", "-0.0", "0"},
		{"large exponent", "1e21", "1e+21"}, {"small exponent", "1e-7", "1e-7"},
		{"fixed boundary", "0.000001", "0.000001"}, {"integer fidelity", "9007199254740993", "9007199254740993"},
		{"large fixed", "1e20", "100000000000000000000"}, {"negative small", "-1e-7", "-1e-7"},
		{"shortest", "333333333.33333329", "333333333.3333333"},
		{"smallest", "5e-324", "5e-324"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := canonjson.Canonicalize([]byte(tc.input))
			if err != nil || string(got) != tc.want+"\n" {
				t.Fatalf("Canonicalize = %q, %v; want %s", got, err, tc.want)
			}

			if got := marshal(t, json.Number(tc.input)); got != tc.want+"\n" {
				t.Fatalf("Marshal = %q", got)
			}
		})
	}
}

func TestMarshalNormalizesFloat64(t *testing.T) {
	for _, value := range []float64{1e-7, 1e-6, 1e20, 1e21, math.Copysign(0, -1)} {
		text, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}

		if value == 0 {
			text = []byte("0")
		}

		if got := marshal(t, value); got != string(text)+"\n" {
			t.Fatalf("Marshal(%g) = %q, want %s", value, got, text)
		}
	}
}
