package adr

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diag"
	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/intent"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

// lifecycleInputSuffix follows the path of the workspace file in the input path of the lifecycle profile: the
// profile is a part of the workspace file, recorded as `<workspace file>#adr.lifecycle`.
const lifecycleInputSuffix = "#adr.lifecycle"

// defaultWorkspaceFile names the workspace file when the workspace has no path (a workspace built in memory).
const defaultWorkspaceFile = "concordia.yaml"

// lifecycleInputPath gives the input path of the lifecycle profile: the workspace file path relative to the
// workspace root, as the run records it in `inputs.workspace.path`, followed by `#adr.lifecycle`.
func lifecycleInputPath(wspace *workspace.Workspace) string {
	if wspace.Path == "" {
		return defaultWorkspaceFile + lifecycleInputSuffix
	}

	rel, err := fsutil.ToPosixRelative(wspace.Root, wspace.Path)
	if err != nil {
		rel = filepath.Base(wspace.Path)
	}

	return rel + lifecycleInputSuffix
}

// Declarations are the validated ADR governance declarations of a workspace.
type Declarations struct {
	Register  *Register
	Lifecycle *Lifecycle
	// Subjects are the resolved subject refs of each entry, keyed by EntryKey.
	Subjects map[string][]string
	Triggers []workspace.ADRTrigger
	// Inputs are the material inputs: one per register file and one for the lifecycle profile, sorted by path.
	Inputs []conformance.InputRef
}

// ValidateTriggers checks the scope triggers: unique IDs, at least one of `paths` and `architecture` per trigger,
// and valid globs. A problem gives a CO-ADR-005 error with exit code 2.
func ValidateTriggers(triggers []workspace.ADRTrigger) error {
	seen := map[string]struct{}{}

	for i := range triggers {
		if err := validateTrigger(i, &triggers[i], seen); err != nil {
			return err
		}
	}

	return nil
}

func validateTrigger(index int, trig *workspace.ADRTrigger, seen map[string]struct{}) error {
	if _, dup := seen[trig.ID]; dup {
		return triggerProblem(index, trig, "duplicate trigger ID")
	}

	seen[trig.ID] = struct{}{}

	if len(trig.Paths) == 0 && len(trig.Architecture) == 0 {
		return triggerProblem(index, trig, "needs paths or architecture kinds")
	}

	return validateTriggerPaths(index, trig)
}

func validateTriggerPaths(index int, trig *workspace.ADRTrigger) error {
	for _, glob := range trig.Paths {
		if !doublestar.ValidatePattern(glob) {
			return triggerProblem(index, trig, fmt.Sprintf("invalid glob %q", glob))
		}
	}

	return nil
}

func triggerProblem(index int, trig *workspace.ADRTrigger, detail string) error {
	return diag.Fail(diag.ADR005, diag.Detail(fmt.Sprintf("adr.triggers[%d] %q: %s", index, trig.ID, detail)))
}

// LoadDeclarations loads and validates the ADR declarations of the workspace: the lifecycle profile, the triggers,
// the register (schema, duplicates), the subjects of each entry against the model, and the rule links against the
// compiled packs. It reads files only; no Git, CBM, or network. It gives nil and no error when the workspace has no
// `adr` key or lists no register file.
func LoadDeclarations(wspace *workspace.Workspace, model *intent.ArchitectureModel, compiled *policy.CompileResult) (*Declarations, error) {
	if wspace.ADR == nil || len(wspace.ADR.Files) == 0 {
		return nil, nil //nolint:nilnil // no `adr` configuration is a valid state: nothing is declared.
	}

	lifecycle, err := loadWorkspaceLifecycleAndTriggers(wspace.ADR)
	if err != nil {
		return nil, err
	}

	reg, subjects, err := loadAndValidateRegister(wspace, model, compiled)
	if err != nil {
		return nil, err
	}

	inputs, err := buildDeclarationInputs(wspace, reg, lifecycle)
	if err != nil {
		return nil, err
	}

	triggers := wspace.ADR.Triggers
	if triggers == nil {
		triggers = []workspace.ADRTrigger{}
	}

	return &Declarations{Register: reg, Lifecycle: lifecycle, Subjects: subjects, Triggers: triggers, Inputs: inputs}, nil
}

func loadWorkspaceLifecycleAndTriggers(cfg *workspace.ADR) (*Lifecycle, error) {
	lifecycle, err := NewLifecycle(cfg.Lifecycle.Active, cfg.Lifecycle.StatusMap)
	if err != nil {
		return nil, err
	}

	if err := ValidateTriggers(cfg.Triggers); err != nil {
		return nil, err
	}

	return lifecycle, nil
}

func loadAndValidateRegister(wspace *workspace.Workspace, model *intent.ArchitectureModel, compiled *policy.CompileResult) (*Register, map[string][]string, error) {
	reg, err := LoadRegister(wspace.Root, wspace.ADR.Files)
	if err != nil {
		return nil, nil, err
	}

	subjects, err := resolveRegisterSubjects(model, reg)
	if err != nil {
		return nil, nil, err
	}

	if err := ValidateLinks(reg, compiled); err != nil {
		return nil, nil, err
	}

	return reg, subjects, nil
}

func resolveRegisterSubjects(model *intent.ArchitectureModel, reg *Register) (map[string][]string, error) {
	subjects := make(map[string][]string, len(reg.Entries))

	for i := range reg.Entries {
		refs, err := ResolveSubjects(model, &reg.Entries[i])
		if err != nil {
			return nil, err
		}

		subjects[EntryKey(&reg.Entries[i])] = refs
	}

	return subjects, nil
}

func buildDeclarationInputs(wspace *workspace.Workspace, reg *Register, lifecycle *Lifecycle) ([]conformance.InputRef, error) {
	profile, err := canonjson.Marshal(map[string]any{
		"active":    lifecycle.Active(),
		"statusMap": wspace.ADR.Lifecycle.StatusMap,
	})
	if err != nil {
		return nil, fmt.Errorf("adr: digest lifecycle profile: %w", err)
	}

	inputs := make([]conformance.InputRef, 0, len(reg.Files)+1)
	for _, f := range reg.Files {
		inputs = append(inputs, conformance.InputRef{Path: f.Path, Digest: f.Digest})
	}

	inputs = append(inputs, conformance.InputRef{Path: lifecycleInputPath(wspace), Digest: digest.OfBytes(profile)})
	slices.SortFunc(inputs, func(a, b conformance.InputRef) int { return canonjson.CompareUTF16(a.Path, b.Path) })

	return inputs, nil
}
