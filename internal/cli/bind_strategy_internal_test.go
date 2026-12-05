package cli

import (
	"strings"
	"testing"
)

func TestParseStrategiesAcceptsAllAndRejectsOthers(t *testing.T) {
	got, err := parseStrategies("path,package,build,route,cluster,deployment")
	if err != nil || len(got) != 6 {
		t.Fatalf("got %v, %v", got, err)
	}

	_, err = parseStrategies("path,nope")
	if err == nil || !strings.Contains(err.Error(), "--strategy accepts only 'path', 'package', 'build', 'route', 'cluster' and 'deployment', got 'path,nope'") {
		t.Fatalf("error = %v", err)
	}
}
