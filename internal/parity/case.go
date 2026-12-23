// Package parity compares `concordia model validate` with `calm validate` of
// the CALM CLI. A case is a directory with documents and a file case.json; the
// recorded upstream outcome of each run is in expected.json of the case.
package parity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Validation modes of a run.
const (
	ModeArchitecture            = "architecture"
	ModeArchitectureWithPattern = "architecture-with-pattern"
	ModePattern                 = "pattern"
	ModeTimeline                = "timeline"
)

// File names in a case directory.
const (
	CaseFile     = "case.json"
	ExpectedFile = "expected.json"
)

// Case is the file case.json of one parity case.
type Case struct {
	Origin string `json:"origin"` // "concordia" or "upstream:<path in upstream>"
	Runs   []Run  `json:"runs"`
}

// Run is one validation in a case. Paths are relative to the case directory and use "/".
type Run struct {
	Name         string `json:"name"`
	Mode         string `json:"mode"` // "architecture", "architecture-with-pattern", "pattern", "timeline"
	Architecture string `json:"architecture,omitempty"`
	Pattern      string `json:"pattern,omitempty"`
	Timeline     string `json:"timeline,omitempty"`
	URLMapping   string `json:"urlMapping,omitempty"`
}

// LoadCase reads and checks the case.json of a case directory.
func LoadCase(dir string) (Case, error) {
	data, err := os.ReadFile(filepath.Join(dir, CaseFile)) //nolint:gosec // the case directory comes from the caller.
	if err != nil {
		return Case{}, fmt.Errorf("read case: %w", err)
	}

	var parsed Case
	if err := json.Unmarshal(data, &parsed); err != nil {
		return Case{}, fmt.Errorf("parse %s: %w", filepath.Join(dir, CaseFile), err)
	}

	if len(parsed.Runs) == 0 {
		return Case{}, fmt.Errorf("%s: no runs", dir)
	}

	names := map[string]bool{}

	for i := range parsed.Runs {
		run := &parsed.Runs[i]
		if run.Name == "" {
			return Case{}, fmt.Errorf("%s: run %d has no name", dir, i)
		}

		if names[run.Name] {
			return Case{}, fmt.Errorf("%s: duplicate run name %q", dir, run.Name)
		}

		names[run.Name] = true

		if err := checkRun(dir, run); err != nil {
			return Case{}, fmt.Errorf("%s: run %q: %w", dir, run.Name, err)
		}
	}

	return parsed, nil
}

var modeRequiredFields = map[string][3]bool{
	ModeArchitecture:            {true, false, false},
	ModeArchitectureWithPattern: {true, true, false},
	ModePattern:                 {false, true, false},
	ModeTimeline:                {false, false, true},
}

type runField struct {
	name  string
	value string
}

type caseRunCheck struct {
	run *Run
	dir string
}

// checkRun checks that the run has exactly the files of its mode and that they exist.
func checkRun(dir string, run *Run) error {
	check := &caseRunCheck{dir: dir, run: run}
	if err := check.checkModeFields(); err != nil {
		return err
	}

	return check.checkFilesExist()
}

func (c *caseRunCheck) checkModeFields() error {
	want, ok := modeRequiredFields[c.run.Mode]
	if !ok {
		return fmt.Errorf("unknown mode %q", c.run.Mode)
	}

	fields := []runField{
		{"architecture", c.run.Architecture},
		{"pattern", c.run.Pattern},
		{"timeline", c.run.Timeline},
	}

	for i, f := range fields {
		if err := c.checkField(f, want[i]); err != nil {
			return err
		}
	}

	return nil
}

func (c *caseRunCheck) checkField(field runField, required bool) error {
	if required {
		if field.value == "" {
			return fmt.Errorf("mode %s needs %s", c.run.Mode, field.name)
		}

		return nil
	}

	if field.value != "" {
		return fmt.Errorf("mode %s does not allow %s", c.run.Mode, field.name)
	}

	return nil
}

func (c *caseRunCheck) checkFilesExist() error {
	files := []runField{
		{value: c.run.Architecture},
		{value: c.run.Pattern},
		{value: c.run.Timeline},
		{value: c.run.URLMapping},
	}

	for _, f := range files {
		if err := c.checkFile(f); err != nil {
			return err
		}
	}

	return nil
}

func (c *caseRunCheck) checkFile(field runField) error {
	if field.value == "" {
		return nil
	}

	if _, err := os.Stat(filepath.Join(c.dir, filepath.FromSlash(field.value))); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("missing file %s", field.value)
		}

		return fmt.Errorf("stat %s: %w", field.value, err)
	}

	return nil
}
