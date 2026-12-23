package diag

import "testing"

func TestFailAppliesOptionsOnce(t *testing.T) {
	calls := 0

	e := Fail(WRK010, Detail("bad"), func(o *options) { calls++; o.suggestion = "once" })
	if calls != 1 || e.Diagnostic.Suggestion != "once" {
		t.Fatalf("calls=%d error=%+v", calls, e)
	}
}
func TestCauseDoesNotAliasCaller(t *testing.T) {
	causes := []Diagnostic{{Message: "original"}}
	d := New(WRK010, Detail("bad"), WithCause(causes))

	causes[0].Message = "changed"
	if d.Cause[0].Message != "original" {
		t.Fatal("cause aliases caller")
	}
}
