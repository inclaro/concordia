package summarize

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/inclaro/concordia/internal/procexec"
)

const (
	defaultGitCommits     = 200
	gitLogTimeout         = 10 * time.Second
	gitCommitMarker       = "---CONCORDIA-COMMIT---"
	minCommitsForOutlier  = 3
	outlierRatioThreshold = 0.05
	percentScale          = 100.0
)

// CoChangeMatrix tracks module commit counts and pairwise co-change counts from Git history.
type CoChangeMatrix struct {
	moduleCommits map[string]int
	pairCommits   map[edgePairKey]int
}

// MineGitHistory scans up to maxCommits recent Git commits in repoRoot and returns a CoChangeMatrix.
// Returns nil when Git history is unavailable.
func MineGitHistory(ctx context.Context, repoRoot string, maxCommits int) *CoChangeMatrix {
	return MineGitHistoryWithResolver(ctx, repoRoot, maxCommits, InferModuleFromPath)
}

// MineGitHistoryWithResolver scans up to maxCommits recent Git commits in repoRoot
// using moduleOf to map each committed repository path to the exact same module ID
// space used by graph summarization (e.g. bound CALM node IDs).
func MineGitHistoryWithResolver(ctx context.Context, repoRoot string, maxCommits int, moduleOf func(string) string) *CoChangeMatrix {
	if maxCommits <= 0 {
		maxCommits = defaultGitCommits
	}

	if moduleOf == nil {
		moduleOf = InferModuleFromPath
	}

	res, err := procexec.Run(ctx, "git", []string{
		"log", "--name-only", "--pretty=format:" + gitCommitMarker, "-n", strconv.Itoa(maxCommits),
	}, procexec.Options{Dir: repoRoot, Timeout: gitLogTimeout})
	if err != nil || res.Code != 0 {
		return nil
	}

	return ParseGitNameOnlyLog(res.Stdout, moduleOf)
}

// ParseGitNameOnlyLog parses `git log --name-only --pretty=format:---CONCORDIA-COMMIT---` output
// into a CoChangeMatrix using moduleOf to map each repository path to a module ID.
func ParseGitNameOnlyLog(output string, moduleOf func(string) string) *CoChangeMatrix {
	matrix := &CoChangeMatrix{
		moduleCommits: map[string]int{},
		pairCommits:   map[edgePairKey]int{},
	}

	current := map[string]struct{}{}

	for line := range strings.SplitSeq(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if trimmed == gitCommitMarker {
			matrix.recordCommitModules(current)
			current = map[string]struct{}{}

			continue
		}

		if mod := moduleOf(trimmed); mod != "" {
			current[mod] = struct{}{}
		}
	}

	matrix.recordCommitModules(current)

	return matrix
}

func (m *CoChangeMatrix) recordCommitModules(commitMods map[string]struct{}) {
	if len(commitMods) == 0 {
		return
	}

	mods := sortedKeys(commitMods)
	for _, mod := range mods {
		m.moduleCommits[mod]++
	}

	m.recordCoChangePairs(mods)
}

func (m *CoChangeMatrix) recordCoChangePairs(mods []string) {
	for i := range mods {
		for j := i + 1; j < len(mods); j++ {
			m.pairCommits[edgePairKey{from: mods[i], to: mods[j]}]++
		}
	}
}

// CoChangeRatio computes the Jaccard co-change ratio between two modules and reports
// whether both modules have enough commit history to qualify for ArchLint outlier detection.
func (m *CoChangeMatrix) CoChangeRatio(modA, modB string) (ratio float64, eligible bool) {
	if m == nil || modA == modB {
		return 0, false
	}

	commitsA := m.moduleCommits[modA]
	commitsB := m.moduleCommits[modB]

	if commitsA < minCommitsForOutlier || commitsB < minCommitsForOutlier {
		return 0, false
	}

	left, right := modA, modB
	if left > right {
		left, right = right, left
	}

	both := m.pairCommits[edgePairKey{from: left, to: right}]
	union := commitsA + commitsB - both

	if union <= 0 {
		return 0, false
	}

	return float64(both) / float64(union), true
}
