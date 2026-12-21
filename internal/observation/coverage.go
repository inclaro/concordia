package observation

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/fsutil"
)

// FileCoverageInput is the input of ComputeFileCoverage.
type FileCoverageInput struct {
	// WorkspaceFiles are the files of the workspace (git list of files).
	WorkspaceFiles []string
	Include        []string
	Exclude        []string
	// CbmFiles are the file paths of the CBM File nodes.
	CbmFiles   []string
	DirtyFiles []string
	// Sizes are the sizes in bytes of the workspace files, by "/" path. A file without
	// an entry has the size 0.
	Sizes map[string]int64
	// ScopeGlobs, when not nil, keeps only the files that also match one of
	// these globs. An empty, non-nil list keeps no file.
	ScopeGlobs []string
}

const noExtension = "(none)"

// posixPath is a workspace-relative "/" path used for coverage classification.
type posixPath string

// extname gives the extension of a "/" path as Node.js path.extname does: a
// dot at the start of the base name is not an extension.
func (p posixPath) extname() string {
	base := path.Base(string(p))
	if base == ".." {
		return ""
	}

	i := strings.LastIndex(base, ".")
	if i <= 0 {
		return ""
	}

	return base[i:]
}

// language gives the language key of a file: its lower-case extension, or noExtension.
func (p posixPath) language() string {
	if ext := strings.ToLower(p.extname()); ext != "" {
		return ext
	}

	return noExtension
}

// LanguageGap is a language (file extension) of a rule scope whose coverage is below the requirement.
type LanguageGap struct {
	Language string
	Ratio    float64
}

// checkedLanguages gives the languages that LanguageGaps checks: the ones of
// the CBM files, and of the excluded and stale files of cov.
func checkedLanguages(cov *FileCoverage, cbmFiles []string) map[string]struct{} {
	checked := make(map[string]struct{})

	for _, f := range cbmFiles {
		checked[posixPath(fsutil.ToPosix(f)).language()] = struct{}{}
	}

	for _, f := range slices.Concat(cov.Excluded, cov.Stale) {
		checked[posixPath(f).language()] = struct{}{}
	}

	return checked
}

type languageGapCheck struct {
	lang     string
	stats    LanguageCoverage
	required float64
}

// evaluate gives the gap of one language, and whether its ratio is below required.
func (g languageGapCheck) evaluate() (LanguageGap, bool) {
	if g.stats.Total == 0 {
		return LanguageGap{}, false
	}

	ratio := float64(g.stats.Covered) / float64(g.stats.Total)

	return LanguageGap{Language: g.lang, Ratio: ratio}, ratio < g.required
}

// LanguageGaps gives the languages of cov with Covered/Total below required, sorted by language.
// A language is checked only when cbmFiles has at least one file of it, or when a file of it
// in cov.Excluded or cov.Stale exists. Languages that CBM never indexes are left to the total ratio.
func LanguageGaps(cov *FileCoverage, cbmFiles []string, required float64) []LanguageGap {
	checked := checkedLanguages(cov, cbmFiles)
	gaps := []LanguageGap{}

	for _, lang := range sortedKeys(cov.Languages) {
		if _, ok := checked[lang]; !ok {
			continue
		}

		check := languageGapCheck{lang: lang, stats: cov.Languages[lang], required: required}
		if gap, below := check.evaluate(); below {
			gaps = append(gaps, gap)
		}
	}

	return gaps
}

// coverageClassifier decides which files are in the scope of a coverage and
// how a file in scope is counted.
type coverageClassifier struct {
	// matchInclude is nil without Include globs, matchScope without ScopeGlobs.
	matchInclude func(string) bool
	matchScope   func(string) bool
	matchExclude func(string) bool
	// cbm are the CBM files, and cbmLanguages their languages.
	cbm          map[string]struct{}
	cbmLanguages map[string]struct{}
	dirty        map[string]struct{}
}

type scopedFile struct {
	path posixPath
	size int64
}

func newCoverageClassifier(input *FileCoverageInput) *coverageClassifier {
	classifier := &coverageClassifier{
		matchExclude: fsutil.GlobMatcher(input.Exclude),
		cbm:          make(map[string]struct{}, len(input.CbmFiles)),
		cbmLanguages: make(map[string]struct{}),
		dirty:        make(map[string]struct{}, len(input.DirtyFiles)),
	}

	if len(input.Include) > 0 {
		classifier.matchInclude = fsutil.GlobMatcher(input.Include)
	}

	if input.ScopeGlobs != nil {
		classifier.matchScope = fsutil.GlobMatcher(input.ScopeGlobs)
	}

	for _, f := range input.CbmFiles {
		posix := fsutil.ToPosix(f)
		classifier.cbm[posix] = struct{}{}
		classifier.cbmLanguages[posixPath(posix).language()] = struct{}{}
	}

	for _, f := range input.DirtyFiles {
		classifier.dirty[fsutil.ToPosix(f)] = struct{}{}
	}

	return classifier
}

// inScope says whether a file matches the Include and ScopeGlobs filters.
func (c *coverageClassifier) inScope(file posixPath) bool {
	raw := string(file)
	if c.matchInclude != nil && !c.matchInclude(raw) {
		return false
	}

	return c.matchScope == nil || c.matchScope(raw)
}

// count adds one file in scope to the coverage.
func (c *coverageClassifier) count(cov *FileCoverage, entry scopedFile) {
	file := string(entry.path)
	cov.Total++
	cov.Bytes.Total += entry.size

	ext := entry.path.language()

	lang := cov.Languages[ext]
	lang.Total++

	excluded := c.matchExclude(file)
	_, isDirty := c.dirty[file]
	_, isIndexed := c.cbm[file]

	switch {
	case excluded:
		cov.Excluded = append(cov.Excluded, file)
	case isDirty:
		cov.Stale = append(cov.Stale, file)
	case !isIndexed:
		cov.Unindexed = append(cov.Unindexed, file)
	default:
		cov.Covered++
		cov.Bytes.Covered += entry.size
		lang.Covered++
	}

	if _, supported := c.cbmLanguages[ext]; !excluded && !supported {
		cov.Unsupported = append(cov.Unsupported, file)
	}

	cov.Languages[ext] = lang
}

type coverageFraction struct {
	covered float64
	total   float64
}

// ratio gives covered/total, or 1 for an empty total.
func (f coverageFraction) ratio() float64 {
	if f.total > 0 {
		return f.covered / f.total
	}

	return 1
}

// ComputeFileCoverage gives the file coverage of a scope. Files that match
// Exclude STAY in the total: they are counted as not covered and listed in
// Excluded. A file is covered when CBM has a File node for it, it is not
// excluded, and it is not dirty.
func ComputeFileCoverage(input *FileCoverageInput) FileCoverage {
	classifier := newCoverageClassifier(input)

	cov := FileCoverage{
		Excluded:    []string{},
		Stale:       []string{},
		Unindexed:   []string{},
		Unsupported: []string{},
		Languages:   map[string]LanguageCoverage{},
	}

	for _, file := range uniqueSortedPosix(input.WorkspaceFiles) {
		p := posixPath(file)
		if classifier.inScope(p) {
			classifier.count(&cov, scopedFile{path: p, size: input.Sizes[file]})
		}
	}

	cov.Ratio = coverageFraction{covered: float64(cov.Covered), total: float64(cov.Total)}.ratio()
	cov.Bytes.Ratio = coverageFraction{covered: float64(cov.Bytes.Covered), total: float64(cov.Bytes.Total)}.ratio()
	cov.EmptyScope = cov.Total == 0

	return cov
}

// FileSizes gives the size in bytes of each file below root. The files are "/" paths
// relative to root. A file that cannot be read is left out.
func FileSizes(root string, files []string) map[string]int64 {
	sizes := make(map[string]int64, len(files))

	for _, f := range files {
		posix := fsutil.ToPosix(f)

		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(posix)))
		if err != nil || info.IsDir() {
			continue
		}

		sizes[posix] = info.Size()
	}

	return sizes
}

func uniqueSortedPosix(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = fsutil.ToPosix(f)
	}

	slices.SortFunc(out, canonjson.CompareUTF16)

	return slices.Compact(out)
}
