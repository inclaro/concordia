package policy

import "github.com/inclaro/concordia/internal/diag"

// StructuredLeafForTest compiles properties without the policy schema precheck.
func StructuredLeafForTest(fields map[string]any) *diag.Diagnostic {
	var c compiler

	_, problem := c.structuredLeaf(DimensionWorkload, fields, "/workload")

	return problem
}
