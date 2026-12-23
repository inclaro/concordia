package diag_test

import (
	"testing"

	"github.com/inclaro/concordia/internal/diag"
)

func TestWithCauseCapturesTheGivenList(t *testing.T) {
	causes := []diag.Diagnostic{{Message: "original"}}
	option := diag.WithCause(causes)
	causes[0].Message = "changed"

	got := diag.New(diag.WRK010, diag.Detail("bad"), option)
	if got.Cause[0].Message != "original" {
		t.Fatal("cause changed after creating the option")
	}
}
