package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inclaro/concordia/internal/cli"
)

func TestReceiptApplyParsesForgeSlashCommandAndWritesReceipt(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	res := runIn(t, dir,
		"receipt", "apply",
		"--comment", "/concordia ratify wit-a1b2c3d4e5f6 Approved migration edge for Q4",
		"--actor", "principal-architect",
		"--pr", "42",
		"--commit", "deadbeef1234",
		"--format", "json",
	)
	if res.Code != 0 {
		t.Fatalf("receipt apply failed (%d): stdout=%s stderr=%s", res.Code, res.Stdout, res.Stderr)
	}

	receipt := decodeDecisionReceipt(t, res.Stdout)
	assertDecisionReceiptMetadata(t, &receipt)
	assertReceiptYAMLTokens(t, filepath.Join(dir, filepath.FromSlash(receipt.OutputPath)), []string{
		"origin: human-ratified",
		"signatureMethod: github-oidc-cosign",
		"Approved migration edge for Q4",
	})
}

func decodeDecisionReceipt(t *testing.T, raw string) cli.DecisionReceipt {
	t.Helper()

	var receipt cli.DecisionReceipt
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		t.Fatalf("decode receipt json: %v\n%s", err, raw)
	}

	return receipt
}

func assertDecisionReceiptMetadata(t *testing.T, receipt *cli.DecisionReceipt) {
	t.Helper()

	if receipt.Kind != "WitnessRatificationReceipt" || receipt.TargetID != "wit-a1b2c3d4e5f6" {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}

	if receipt.Provenance.Actor != "principal-architect" || receipt.Provenance.PullRequest != 42 {
		t.Fatalf("unexpected provenance: %+v", receipt.Provenance)
	}
}

func assertReceiptYAMLTokens(t *testing.T, path string, tokens []string) {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read written receipt: %v", err)
	}

	text := string(raw)
	for _, token := range tokens {
		if !strings.Contains(text, token) {
			t.Errorf("receipt YAML missing %q:\n%s", token, text)
		}
	}
}
