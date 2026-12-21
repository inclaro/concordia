// Package sarif ingests SARIF 2.1.0 scanner outputs (Semgrep, Trivy, Checkov,
// Kyverno, Kubescape, Gitleaks) and binds their findings to CALM elements via
// Concordia's BindingSet so external security scanners compose cleanly with
// architectural obligations (Stage 4.1).
package sarif

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

// ErrDigestMismatch indicates the SARIF file SHA-256 did not match the declared pin.
var ErrDigestMismatch = errors.New("sarif digest mismatch")

// ErrUnsupportedVersion indicates a SARIF document is not version 2.1.0.
var ErrUnsupportedVersion = errors.New("unsupported sarif version")

// ErrInvalidSARIF indicates a SARIF document is structurally incomplete.
var ErrInvalidSARIF = errors.New("invalid sarif document")

// Status is the outcome of evaluating a SARIF scanner source.
type Status string

const (
	StatusPass      Status = "pass"
	StatusViolation Status = "violation"
	StatusUnknown   Status = "unknown"

	sarifVersion210 = "2.1.0"
)

// Finding is one ingested SARIF result bound to zero or more CALM node IDs.
type Finding struct {
	ScannerID   string   `json:"scannerId"`
	Tool        string   `json:"tool"`
	RuleID      string   `json:"ruleId"`
	Level       string   `json:"level"`
	Message     string   `json:"message"`
	FilePath    string   `json:"filePath"`
	MapsToClaim string   `json:"mapsToClaim"`
	Environment string   `json:"environment,omitempty"`
	CalmNodes   []string `json:"calmNodes"`
	StartLine   int      `json:"startLine,omitempty"`
}

// Report is the normalized result of ingesting one declared AssuranceScanner.
type Report struct {
	ScannerID   string              `json:"scannerId"`
	Tool        string              `json:"tool"`
	File        string              `json:"file"`
	Digest      string              `json:"digest"`
	MapsToClaim string              `json:"mapsToClaim"`
	Environment string              `json:"environment,omitempty"`
	Status      Status              `json:"status"`
	Integrity   assurance.Integrity `json:"integrity"`
	Error       string              `json:"error,omitempty"`
	Findings    []Finding           `json:"findings"`
}

type sarifLog struct {
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name string `json:"name"`
}

type sarifResult struct {
	Message   sarifMessage    `json:"message"`
	RuleID    string          `json:"ruleId"`
	Level     string          `json:"level"`
	Locations []sarifLocation `json:"locations"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	PhysicalLocation *sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation *sarifArtifactLocation `json:"artifactLocation"`
	Region           *sarifRegion           `json:"region"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

// IngestFile reads and parses a SARIF 2.1.0 report at root/scanner.File and binds
// its result locations through bindings to CALM nodes.
func IngestFile(root string, scanner *workspace.AssuranceScanner, bindings []binding.Binding) (*Report, error) {
	fullPath := filepath.Join(root, filepath.FromSlash(scanner.File))

	data, err := os.ReadFile(filepath.Clean(fullPath))
	if err != nil {
		return nil, fmt.Errorf("read sarif %s: %w", scanner.File, err)
	}

	return IngestBytes(data, scanner, bindings)
}

// IngestBytes parses SARIF 2.1.0 bytes, verifies any declared SHA-256 digest, filters
// by scanner.RuleIDs, and binds each finding's file path via bindings.
func IngestBytes(data []byte, scanner *workspace.AssuranceScanner, bindings []binding.Binding) (*Report, error) {
	actualDigest := digest.OfBytes(data)
	integrity := assurance.IntegrityNotVerified

	if scanner.SHA256 != "" {
		want := scanner.SHA256
		if !strings.HasPrefix(want, digest.Prefix) {
			want = digest.Prefix + want
		}

		if actualDigest != want {
			return nil, fmt.Errorf("%w: got %s, want %s", ErrDigestMismatch, actualDigest, want)
		}

		integrity = assurance.IntegrityDigest
	}

	var logDoc sarifLog
	if err := json.Unmarshal(data, &logDoc); err != nil {
		return nil, fmt.Errorf("parse sarif %s: %w", scanner.File, err)
	}

	if logDoc.Version != sarifVersion210 {
		return nil, fmt.Errorf("%w: got %q, want %s", ErrUnsupportedVersion, logDoc.Version, sarifVersion210)
	}

	if logDoc.Runs == nil {
		return nil, fmt.Errorf("%w: %s missing runs array", ErrInvalidSARIF, scanner.File)
	}

	rawFindings := extractFindings(&logDoc, scanner)
	bound := bindFindings(rawFindings, bindings)

	status := StatusPass
	if len(bound) > 0 {
		status = StatusViolation
	}

	return &Report{
		ScannerID:   scanner.ID,
		Tool:        scanner.Tool,
		File:        scanner.File,
		Digest:      actualDigest,
		MapsToClaim: scanner.MapsToClaim,
		Environment: scanner.Environment,
		Status:      status,
		Integrity:   integrity,
		Findings:    bound,
	}, nil
}

func extractFindings(logDoc *sarifLog, scanner *workspace.AssuranceScanner) []Finding {
	findings := make([]Finding, 0, len(logDoc.Runs))

	for i := range logDoc.Runs {
		findings = append(findings, extractRunFindings(&logDoc.Runs[i], scanner)...)
	}

	return findings
}

func extractRunFindings(run *sarifRun, scanner *workspace.AssuranceScanner) []Finding {
	toolName := scanner.Tool
	if toolName == "" {
		toolName = run.Tool.Driver.Name
	}

	findings := make([]Finding, 0, len(run.Results))

	for i := range run.Results {
		if finding, ok := findingFromResult(&run.Results[i], scanner, toolName); ok {
			findings = append(findings, finding)
		}
	}

	return findings
}

func findingFromResult(res *sarifResult, scanner *workspace.AssuranceScanner, toolName string) (Finding, bool) {
	if len(scanner.RuleIDs) > 0 && !slices.Contains(scanner.RuleIDs, res.RuleID) {
		return Finding{}, false
	}

	filePath, startLine := primaryLocation(res.Locations)

	level := res.Level
	if level == "" {
		level = "warning"
	}

	return Finding{
		ScannerID:   scanner.ID,
		Tool:        toolName,
		RuleID:      res.RuleID,
		Level:       level,
		Message:     strings.TrimSpace(res.Message.Text),
		FilePath:    filePath,
		StartLine:   startLine,
		MapsToClaim: scanner.MapsToClaim,
		Environment: scanner.Environment,
		CalmNodes:   []string{},
	}, true
}

func primaryLocation(locs []sarifLocation) (filePath string, startLine int) {
	for i := range locs {
		if locPath, locLine, ok := extractLocation(&locs[i]); ok {
			return locPath, locLine
		}
	}

	return "", 0
}

func extractLocation(loc *sarifLocation) (filePath string, startLine int, ok bool) {
	phys := loc.PhysicalLocation
	if phys == nil || phys.ArtifactLocation == nil {
		return "", 0, false
	}

	if phys.ArtifactLocation.URI == "" {
		return "", 0, false
	}

	uri := strings.TrimPrefix(phys.ArtifactLocation.URI, "file://")
	uri = strings.TrimPrefix(fsutil.ToPosix(uri), "./")

	line := 0
	if phys.Region != nil {
		line = phys.Region.StartLine
	}

	return uri, line, true
}

func bindFindings(findings []Finding, bindings []binding.Binding) []Finding {
	if len(findings) == 0 || len(bindings) == 0 {
		return findings
	}

	nodes := observedFindingNodes(findings)
	set := binding.Resolve(bindings, nodes, nil)
	applyResolvedBindings(findings, &set)

	return findings
}

func observedFindingNodes(findings []Finding) []observation.ObservedNode {
	nodes := make([]observation.ObservedNode, 0, len(findings))

	for i := range findings {
		if findings[i].FilePath == "" {
			continue
		}

		nodes = append(nodes, observation.ObservedNode{
			ObservedID: fmt.Sprintf("sarif:%d", i),
			Label:      "File",
			FilePath:   findings[i].FilePath,
		})
	}

	return nodes
}

func applyResolvedBindings(findings []Finding, set *binding.Set) {
	for i := range findings {
		if calmIDs := set.ByObserved[fmt.Sprintf("sarif:%d", i)]; len(calmIDs) > 0 {
			sorted := slices.Clone(calmIDs)
			slices.SortFunc(sorted, canonjson.CompareUTF16)
			findings[i].CalmNodes = sorted
		}
	}
}
