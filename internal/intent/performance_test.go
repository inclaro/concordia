package intent_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/intent"
)

func BenchmarkIntentSchemas2000(b *testing.B) {
	run := intent.PerformanceInputs()[0]
	for b.Loop() {
		run()
	}
}

func BenchmarkIntentPatterns2000(b *testing.B) {
	run := intent.PerformanceInputs()[1]
	for b.Loop() {
		run()
	}
}

func BenchmarkIntentInterfaces2000(b *testing.B) {
	run := intent.PerformanceInputs()[2]
	for b.Loop() {
		run()
	}
}

func BenchmarkIntentDescendants2000(b *testing.B) {
	run := intent.PerformanceInputs()[3]
	for b.Loop() {
		run()
	}
}

func TestIntentPerformanceEquivalence(t *testing.T) {
	intent.CheckPerformanceEquivalence(t)
}
