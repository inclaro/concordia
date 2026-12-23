package binding_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/workspace"
)

func TestLoadAllowsTerraformForEachAddressWithSlashesInKey(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	bindFile := filepath.Join(dir, "bindings.yaml")

	content := `apiVersion: concordia.io/v1alpha1
kind: BindingSet
bindings:
  - id: tf-s3-asset
    architectureRef: calm:node:assets-bucket
    match:
      any:
        - kind: infraResource
          environment: prod
          address: 'aws_s3_object.asset["images/logo.png"]'
`
	if err := os.WriteFile(bindFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	wsp := &workspace.Workspace{
		Root:         dir,
		Bindings:     workspace.Files{Files: []string{"bindings.yaml"}},
		Environments: []workspace.Environment{{ID: "prod"}},
	}
	model := &intent.ArchitectureModel{
		Nodes: []intent.NodeDeclaration{{ID: "assets-bucket", NodeType: "database"}},
	}

	loaded, err := binding.Load(wsp, model)
	if err != nil {
		t.Fatalf("binding.Load: %v", err)
	}

	if len(loaded.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics for Terraform for_each address, got %+v", loaded.Diagnostics)
	}

	if len(loaded.Bindings) != 1 {
		t.Fatalf("bindings = %d, want 1", len(loaded.Bindings))
	}
}
