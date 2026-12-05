package logger_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/logger"
)

func TestTraceUsesConfiguredClock(t *testing.T) {
	t.Setenv("CONCORDIA_NOW", "2026-01-02T03:04:05Z")

	var out bytes.Buffer

	log := logger.New(logger.Options{Out: &out, Trace: true})
	log.Trace(logger.TraceEvent{})

	if !strings.Contains(out.String(), `"ts":"2026-01-02T03:04:05.000Z"`) {
		t.Fatalf("trace = %s", out.String())
	}
}
