package cli_test

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestInstallersEmbedTheReleaseKey(t *testing.T) {
	t.Parallel()

	key, err := os.ReadFile("../../.cosign/cosign.pub")
	keyless := errors.Is(err, os.ErrNotExist)

	if err != nil && !keyless {
		t.Fatal(err)
	}

	trimmedKey := strings.TrimSpace(string(key))

	for _, name := range []string{"install.sh", "install.ps1"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			installer, readErr := os.ReadFile("../../" + name)
			if readErr != nil {
				t.Fatal(readErr)
			}

			assertInstallerVerification(t, string(installer), trimmedKey, keyless)
		})
	}
}

func assertInstallerVerification(t *testing.T, installer, trimmedKey string, keyless bool) {
	t.Helper()

	if keyless {
		if !strings.Contains(installer, "--certificate-oidc-issuer") {
			t.Error("keyless installer does not verify with Sigstore OIDC issuer")
		}

		if strings.Contains(installer, "BEGIN PUBLIC KEY") {
			t.Error("keyless installer unexpectedly embeds a public key")
		}

		return
	}

	if !strings.Contains(installer, trimmedKey) {
		t.Error("installer does not embed the release public key")
	}
}
