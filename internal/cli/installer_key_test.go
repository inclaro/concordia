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
		for _, problem := range checkKeylessInstaller(installer) {
			t.Error(problem)
		}

		return
	}

	if !strings.Contains(installer, trimmedKey) {
		t.Error("installer does not embed the release public key")
	}
}

func checkKeylessInstaller(installer string) []string {
	var problems []string

	if !strings.Contains(installer, "verify-blob") {
		problems = append(problems, "keyless installer does not invoke cosign verify-blob")
	}

	if !strings.Contains(installer, "--certificate-oidc-issuer") {
		problems = append(problems, "keyless installer does not verify with Sigstore OIDC issuer")
	}

	if !hasExactCertificateIdentityFlag(installer) {
		problems = append(problems, "keyless installer does not pin an exact --certificate-identity")
	}

	if strings.Contains(installer, "--certificate-identity-regexp") {
		problems = append(problems, "keyless installer must not use --certificate-identity-regexp")
	}

	if strings.Contains(installer, "BEGIN PUBLIC KEY") {
		problems = append(problems, "keyless installer unexpectedly embeds a public key")
	}

	return problems
}

func hasExactCertificateIdentityFlag(installer string) bool {
	if strings.Contains(installer, "--certificate-identity ") {
		return true
	}

	return strings.Contains(installer, "'--certificate-identity'")
}

func TestCheckKeylessInstaller(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		installer string
		wantErr   bool
	}{
		{
			name:      "valid shell installer",
			installer: `cosign verify-blob --bundle "$sig" --certificate-identity "https://github.com/org/repo/.github/workflows/release.yml@refs/tags/$tag" --certificate-oidc-issuer https://token.actions.githubusercontent.com "$file"`,
		},
		{
			name:      "valid powershell installer",
			installer: `'verify-blob', '--bundle', $sig, '--certificate-identity', "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag", '--certificate-oidc-issuer', 'https://token.actions.githubusercontent.com', $file`,
		},
		{
			name:      "missing identity flag",
			installer: `cosign verify-blob --certificate-oidc-issuer https://token.actions.githubusercontent.com "$file"`,
			wantErr:   true,
		},
		{
			name:      "rejects regexp identity",
			installer: `cosign verify-blob --certificate-identity "id" --certificate-identity-regexp '.*' --certificate-oidc-issuer https://token.actions.githubusercontent.com "$file"`,
			wantErr:   true,
		},
		{
			name:      "missing issuer flag",
			installer: `cosign verify-blob --certificate-identity "id" "$file"`,
			wantErr:   true,
		},
		{
			name:      "rejects embedded key",
			installer: "-----BEGIN PUBLIC KEY-----\ncosign verify-blob --certificate-identity \"id\" --certificate-oidc-issuer https://token.actions.githubusercontent.com",
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			problems := checkKeylessInstaller(tc.installer)
			if tc.wantErr && len(problems) == 0 {
				t.Fatalf("expected problems for %q, got none", tc.name)
			}

			if !tc.wantErr && len(problems) > 0 {
				t.Fatalf("unexpected problems for %q: %v", tc.name, problems)
			}
		})
	}
}
