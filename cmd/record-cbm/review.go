package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// reviewFixtureFile is relative to the module root.
	reviewFixtureFile = "test/fixtures/review/cbm-0.12.1/fixture.json"
)

// reviewVariant is one recording of the review fixture (see fixture.json).
type reviewVariant struct {
	Name      string   `json:"name"`
	Recording string   `json:"recording"`
	Message   string   `json:"message"`
	Remove    []string `json:"remove"`
	Reuse     bool     `json:"reuse"`
}

// reviewFixture is fixture.json: the recorded repository and its variants.
type reviewFixture struct {
	Repository string          `json:"repository"`
	Project    string          `json:"project"`
	Variants   []reviewVariant `json:"variants"`
}

// recordReview records the variants of the review fixture that are not reused: the infrastructure repository with
// some files removed (a Secret manifest that a workload still refers to, O5). The recordings that are reused are not
// touched, so no other recording changes.
func recordReview(ctx context.Context, root string) error {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(reviewFixtureFile))) //nolint:gosec // a fixed path below the module root.
	if err != nil {
		return fmt.Errorf("read %s: %w", reviewFixtureFile, err)
	}

	var fixture reviewFixture
	if err = json.Unmarshal(data, &fixture); err != nil {
		return fmt.Errorf("parse %s: %w", reviewFixtureFile, err)
	}

	for i := range fixture.Variants {
		if fixture.Variants[i].Reuse {
			continue
		}

		if err = recordReviewVariant(ctx, root, &fixture, &fixture.Variants[i]); err != nil {
			return fmt.Errorf("%s: %w", fixture.Variants[i].Recording, err)
		}
	}

	return nil
}

// recordReviewVariant copies the repository, removes the files, commits it, and records the adapter session and the
// whole graph of the real CBM on it (recordSession), like the infra recording.
func recordReviewVariant(ctx context.Context, root string, fixture *reviewFixture, variant *reviewVariant) error {
	return recordFixture(ctx, root, &fixtureSpec{
		fixture: fixture.Repository, project: fixture.Project, message: variant.Message,
		remove: variant.Remove, output: variant.Recording, record: recordAdapter,
	})
}
