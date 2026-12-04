package cli_test

import (
	"os"
	"strings"
	"testing"
)

func TestInstallersEmbedTheReleaseKey(t *testing.T) {
	t.Parallel()

	key, err := os.ReadFile("../../.cosign/cosign.pub")
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"install.sh", "install.ps1"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			installer, err := os.ReadFile("../../" + name)
			if err != nil {
				t.Fatal(err)
			}

			if !strings.Contains(string(installer), strings.TrimSpace(string(key))) {
				t.Error("installer does not embed the release public key")
			}
		})
	}
}
