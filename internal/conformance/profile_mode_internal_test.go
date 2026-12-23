package conformance

import (
	"testing"

	"github.com/inclaro/concordia/internal/observation"
)

func TestCbmProfileMode(t *testing.T) {
	t.Parallel()

	profile := &observation.CapabilityProfile{ID: "cbm-0.13.0"}

	tests := []struct {
		name string
		conn *observation.Connection
		want string
	}{
		{name: "nil conn", conn: nil, want: ""},
		{name: "probed", conn: &observation.Connection{Executable: "/bin/cbm", Assessment: observation.BuildAssessment{Probed: true, Profile: profile}}, want: "probed"},
		{name: "pinned with profile and exe", conn: &observation.Connection{Executable: "/bin/cbm", Assessment: observation.BuildAssessment{Profile: profile}}, want: "pinned"},
		{name: "unmatched build with exe is empty", conn: &observation.Connection{Executable: "/bin/cbm", SHA256: "sha256:def"}, want: ""},
		{name: "profile without exe or sha is empty", conn: &observation.Connection{Assessment: observation.BuildAssessment{Profile: profile}}, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := cbmProfileMode(tc.conn); got != tc.want {
				t.Fatalf("cbmProfileMode() = %q, want %q", got, tc.want)
			}
		})
	}
}
