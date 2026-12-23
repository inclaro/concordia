package workspace_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestVerifyLockOrdersPackFailures(t *testing.T) {
	t.Parallel()

	packs := []workspace.PackRef{{Source: "b", SHA256: "new"}, {Source: "a", SHA256: "new"}}
	lock := &workspace.Lockfile{Packs: []workspace.LockPack{{Source: "a", SHA256: "old"}, {Source: "b", SHA256: "old"}}}
	_, _, err := workspace.VerifyLock(lock, &workspace.VerifyContext{Packs: packs})

	var failure *diag.Error
	if !errors.As(err, &failure) {
		t.Fatalf("error = %v", err)
	}

	if !strings.Contains(failure.Diagnostic.Message, "pack a ") {
		t.Fatalf("first diagnostic = %+v", failure.Diagnostic)
	}

	if len(failure.Diagnostic.Cause) != 1 {
		t.Fatalf("causes = %+v", failure.Diagnostic.Cause)
	}

	if !strings.Contains(failure.Diagnostic.Cause[0].Message, "pack b ") {
		t.Fatalf("second diagnostic = %+v", failure.Diagnostic.Cause[0])
	}

	if packs[0].Source != "b" {
		t.Fatal("mutated caller pack order")
	}
}
