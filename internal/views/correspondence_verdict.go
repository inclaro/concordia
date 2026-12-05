package views

import (
	"cmp"
	"slices"

	"github.com/inclaro/concordia/internal/conformance"
)

// run compares the drawn diagram with the selected projections and adds the result to res.
func (d *drawn) run(input *CorrespondenceInput, res *CorrespondenceResult) {
	selections := d.selections(input, res)
	complete := len(selections) == len(res.Against)

	for _, s := range selections {
		res.Compared = append(res.Compared, s.basis)
	}

	required := requiredElements(input, res.Against)

	res.Differences = append(res.Differences, d.differences...)
	res.Differences = append(res.Differences, d.compare(selections, required, complete)...)
	res.Unknown = append(res.Unknown, d.unknown...)
}

// selections gives the projections that `comparison.against` selects and that are available. A selected
// projection that is not available is an `unknown` reason. The coverage that the observed projection lost
// holds subjects back from the comparison.
func (d *drawn) selections(input *CorrespondenceInput, res *CorrespondenceResult) []selection {
	var selections []selection

	for _, basis := range res.Against {
		var proj *Projection

		reason := ReasonDeclaredUnavailable

		switch basis {
		case BasisDeclared:
			proj = input.Declared
		case BasisObserved:
			proj, reason = input.Observed, ReasonObservedUnavailable
		}

		if proj == nil {
			d.unknown = append(d.unknown, UnknownReason{Reason: reason, Subject: input.View.ID})

			continue
		}

		selections = append(selections, selection{basis: basis, proj: proj})

		if basis == BasisObserved {
			d.observedCoverage(proj, requiredElements(input, res.Against), res)
		}
	}

	return selections
}

// observedCoverage reports the coverage that the observed projection lost, the entities that it left out as
// ambiguous, and the necessary elements that touch unbound evidence. Each holds the affected elements back.
func (d *drawn) observedCoverage(obs *Projection, required []string, res *CorrespondenceResult) {
	res.Lost = append(res.Lost, obs.Coverage.Lost...)

	d.lostCoverage(obs.Coverage.Lost)

	if obs.ObservedPart != nil {
		d.ambiguousEntities(obs.Ambiguous)
	}

	if obs.Coverage.Unbound != nil {
		d.unboundEvidence(obs.Coverage.Unbound.Elements, required)
	}
}

// lostCoverage reports the lost coverage; only a lost binding holds its subject back.
func (d *drawn) lostCoverage(lost []LostCoverage) {
	for _, l := range lost {
		if l.Kind != LostBinding {
			d.unknown = append(d.unknown, UnknownReason{Reason: ReasonCoverageLost, Subject: l.Subject})

			continue
		}

		d.unknown = append(d.unknown, UnknownReason{Reason: ReasonNoBinding, Subject: l.Subject})
		d.holdBack(l.Subject)
	}
}

// ambiguousEntities reports the entities that the observed projection left out as ambiguous and holds back
// each candidate.
func (d *drawn) ambiguousEntities(entities []AmbiguousEntity) {
	for _, entity := range entities {
		d.unknown = append(d.unknown, UnknownReason{Reason: ReasonAmbiguousBinding, Subject: entity.Entity, Candidates: entity.Candidates})

		for _, candidate := range entity.Candidates {
			d.holdBack(candidate)
		}
	}
}

// unboundEvidence reports each necessary element that touches unbound evidence.
func (d *drawn) unboundEvidence(unbound, required []string) {
	for _, id := range unbound {
		if slices.Contains(required, id) {
			d.unknown = append(d.unknown, UnknownReason{Reason: ReasonUnboundEvidence, Subject: id})
			d.holdBack(id)
		}
	}
}

// differenceKinds are the kinds of difference in the order of the result.
var differenceKinds = []string{DifferenceMissing, DifferenceExtra, DifferenceIncorrect, DifferenceUnmapped}

// finish sorts the result and sets its status, reasons and next action.
func (r *CorrespondenceResult) finish() {
	slices.SortStableFunc(r.Differences, func(a, b Difference) int {
		return cmp.Or(
			cmp.Compare(slices.Index(differenceKinds, a.Kind), slices.Index(differenceKinds, b.Kind)), cmp.Compare(a.Subject, b.Subject),
			cmp.Compare(a.Basis, b.Basis), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To),
		)
	})

	slices.SortStableFunc(r.Unknown, func(a, b UnknownReason) int {
		return cmp.Or(
			cmp.Compare(a.Reason, b.Reason), cmp.Compare(a.Subject, b.Subject),
			slices.Compare(a.Candidates, b.Candidates), slices.CompareFunc(a.Locations, b.Locations, compareLocation),
		)
	})

	r.Unknown = slices.CompactFunc(r.Unknown, func(a, b UnknownReason) bool {
		return a.Reason == b.Reason && a.Subject == b.Subject &&
			slices.Equal(a.Candidates, b.Candidates) && slices.Equal(a.Locations, b.Locations)
	})

	slices.Sort(r.Compared)
	r.Compared = slices.Compact(r.Compared)

	reasons := map[string]bool{}
	for i := range r.Unknown {
		reasons[r.Unknown[i].Reason] = true
	}

	for i := range r.Differences {
		reasons[r.Differences[i].Kind+" "+r.Differences[i].Subject] = true
	}

	r.Reasons = sortedKeys(reasons)

	switch {
	case len(r.Differences) > 0:
		r.Status = StatusViolation
	case len(r.Unknown) > 0:
		r.Status = StatusUnknown
	default:
		r.Status = StatusPass
	}

	r.NextAction = r.nextAction()
}

func compareLocation(a, b Location) int {
	return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line))
}

// nextAction gives the next-action category (design D10): a difference needs corrected intent, a binding
// problem a resolved binding, a mapping or evidence problem supplied evidence, and a lost capability a fixed
// analysis configuration.
func (r *CorrespondenceResult) nextAction() string {
	if len(r.Differences) > 0 {
		return NextActionCorrectIntent
	}

	actions := map[string]bool{}

	for i := range r.Unknown {
		actions[unknownReasonAction(r.Unknown[i].Reason)] = true
	}

	for _, action := range []string{conformance.NextActionResolveBinding, NextActionSupplyEvidence, NextActionFixAnalysis} {
		if actions[action] {
			return action
		}
	}

	return ""
}

// unknownReasonAction gives the next-action category of one reason that correspondence is unknown.
func unknownReasonAction(reason string) string {
	switch reason {
	case ReasonNoBinding, ReasonAmbiguousBinding:
		return conformance.NextActionResolveBinding
	case ReasonCoverageLost, ReasonObservedUnavailable, ReasonDeclaredUnavailable:
		return NextActionFixAnalysis
	}

	return NextActionSupplyEvidence
}
