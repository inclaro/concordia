package observation_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/inclaro/concordia/internal/observation"
)

func TestParseVersionPrereleaseAndFloorProfile(t *testing.T) {
	t.Parallel()

	version, ok := observation.ParseVersion("codebase-memory-mcp 0.13.2-rc.1\n")
	if !ok || version != "0.13.2-rc.1" {
		t.Fatalf("ParseVersion = (%q, %v), want (0.13.2-rc.1, true)", version, ok)
	}

	cases := []struct {
		version       string
		wantProfileID string
		wantProbed    bool
	}{
		{version: "0.13.0", wantProfileID: "cbm-0.13.0", wantProbed: false},
		{version: "0.13.2-rc.1", wantProfileID: "cbm-0.13.0", wantProbed: true},
		{version: "0.12.5", wantProfileID: "cbm-0.12.1", wantProbed: true},
	}

	for _, tc := range cases {
		assertSupportedProfileBuild(t, tc.version, tc.wantProfileID, tc.wantProbed)
	}
}

func assertSupportedProfileBuild(t *testing.T, version, wantProfileID string, wantProbed bool) {
	t.Helper()

	assessment, diags, err := observation.AssessBuild(version)
	if err != nil {
		t.Fatalf("AssessBuild(%s): %v", version, err)
	}

	if assessment.Support != observation.VersionSupported {
		t.Fatalf("AssessBuild(%s) support = %s, want %s", version, assessment.Support, observation.VersionSupported)
	}

	if assessment.Probed != wantProbed {
		t.Fatalf("AssessBuild(%s) probed = %v, want %v", version, assessment.Probed, wantProbed)
	}

	if len(diags) != 0 {
		t.Fatalf("AssessBuild(%s) diags = %+v, want none", version, diags)
	}

	if assessment.Profile == nil || assessment.Profile.ID != wantProfileID {
		t.Fatalf("AssessBuild(%s) profile = %+v, want %s", version, assessment.Profile, wantProfileID)
	}
}

func TestCandidateExecutablesDeduplicatesSymlinks(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("symlink test uses unix binary name")
	}

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	realBin := filepath.Join(dir1, "codebase-memory-mcp")

	if err := os.WriteFile(realBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	linkBin := filepath.Join(dir2, "codebase-memory-mcp")
	if err := os.Symlink(realBin, linkBin); err != nil {
		t.Fatal(err)
	}

	found := observation.CandidateExecutables(dir1+string(os.PathListSeparator)+dir2, "")

	resolved, err := filepath.EvalSymlinks(realBin)
	if err != nil {
		t.Fatal(err)
	}

	matches := 0

	for _, p := range found {
		if p == resolved {
			matches++
		}
	}

	if matches != 1 {
		t.Fatalf("resolved binary appeared %d times in %v, want 1", matches, found)
	}
}
