package views

import "github.com/inclaro/concordia/internal/intent"

// rasterCorrespondence has no structure to read. Without a depiction it is presence-only; with one, the
// depiction is compared when it is bound to the digest of the committed image.
func rasterCorrespondence(input *CorrespondenceInput, res *CorrespondenceResult) {
	res.Method = MethodPresenceOnly

	if input.View.Source != nil {
		res.Source = Location{Path: input.View.Source.Path}
	}

	if input.View.Mapping == nil || input.View.Mapping.Depicts == nil {
		res.Unknown = append(res.Unknown, UnknownReason{Reason: ReasonPresenceOnly, Subject: res.Source.Path})

		return
	}

	res.Method = MethodSupplementalMapping
	depicts := input.View.Mapping.Depicts

	switch {
	case input.ImageDigest == "":
		res.Unknown = append(res.Unknown, UnknownReason{Reason: ReasonImageUnavailable, Subject: res.Source.Path})

		return
	case input.ImageDigest != depicts.Digest:
		res.Unknown = append(res.Unknown, UnknownReason{Reason: ReasonSupplementalStale, Subject: res.Source.Path})

		return
	}

	drawn := newDrawn()

	for _, id := range depicts.Elements {
		drawn.elements[id] = []Location{res.Source}
	}

	drawn.claimArrows(input, depicts.Relationships, res)
	drawn.run(input, res)
}

// claimArrows turns the relationships that a raster image claims to show into arrows, by the model.
func (d *drawn) claimArrows(input *CorrespondenceInput, relationships []string, res *CorrespondenceResult) {
	if len(relationships) == 0 {
		return
	}

	lay := newLayout(input.View, input.Model, input.Bindings)
	declared := relationshipsByID(input.Model)

	for _, id := range relationships {
		rel := declared[id]
		if rel == nil {
			d.unknown = append(d.unknown, UnknownReason{Reason: ReasonDepictedUnknown, Subject: id})

			continue
		}

		d.arrows = append(d.arrows, claimedArrows(lay, rel, res.Source)...)
	}
}

// relationshipsByID indexes the declared relationships of the model; a nil model declares none.
func relationshipsByID(model *intent.ArchitectureModel) map[string]*intent.RelationshipDeclaration {
	declared := map[string]*intent.RelationshipDeclaration{}
	if model == nil {
		return declared
	}

	for i := range model.Relationships {
		declared[model.Relationships[i].ID] = &model.Relationships[i]
	}

	return declared
}

// claimedArrows gives the arrows of one claimed relationship, from its source to each target as the layout
// rolls them up.
func claimedArrows(lay *layout, rel *intent.RelationshipDeclaration, loc Location) []arrowFact {
	from, fromOK := lay.rollUp(rel.Source)
	if !fromOK {
		return nil
	}

	var arrows []arrowFact

	for _, target := range rel.Targets {
		if dest, ok := lay.rollUp(target); ok {
			arrows = append(arrows, arrowFact{from: from, to: dest, protocol: rel.Protocol, loc: loc})
		}
	}

	return arrows
}
