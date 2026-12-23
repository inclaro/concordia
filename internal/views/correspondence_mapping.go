package views

// requiredElements gives the necessary elements of the view: the coverage that its projections require.
func requiredElements(input *CorrespondenceInput, against []string) []string {
	set := map[string]bool{}

	for _, basis := range against {
		var proj *Projection

		switch basis {
		case BasisDeclared:
			proj = input.Declared
		case BasisObserved:
			proj = input.Observed
		}

		if proj == nil {
			continue
		}

		for _, id := range proj.Coverage.Required.Elements {
			set[id] = true
		}
	}

	return sortedKeys(set)
}

// resolveMapping maps the elements and arrows of a diagram structure to CALM IDs (design D10). The key of an
// element is its element_id; only a mapping key that matches no element_id falls back to the label text of
// the node. An identifier that two elements share, and a label that two elements share, are ambiguous: the
// mapped element is not compared, and nothing is guessed.
func resolveMapping(structure *DiagramStructure, mapping map[string]string) *drawn {
	dia := newDrawn()
	byID := elementsByID(structure.Elements)
	assigned, byLabel := dia.assignByID(byID, mapping)

	dia.labelFallback(byLabel, byID, mapping, assigned)
	dia.reportUnmapped(byID, byLabel, assigned)
	dia.placeElements(byID, assigned)
	dia.mapArrows(structure.Arrows, assigned)

	return dia
}

// elementsByID groups diagram elements by their element_id.
func elementsByID(elements []DiagramElement) map[string][]DiagramElement {
	byID := map[string][]DiagramElement{}

	for i := range elements {
		byID[elements[i].ID.ElementID] = append(byID[elements[i].ID.ElementID], elements[i])
	}

	return byID
}

// assignByID maps each element whose element_id is a mapping key. An identifier that two elements share is
// ambiguous. An element without a mapping key is a candidate for the label fallback.
func (d *drawn) assignByID(byID map[string][]DiagramElement, mapping map[string]string) (assigned map[string]string, byLabel map[string][]DiagramElement) {
	assigned = map[string]string{}
	byLabel = map[string][]DiagramElement{}

	for _, key := range sortedKeys(byID) {
		elements := byID[key]
		target, mapped := mapping[key]

		switch {
		case len(elements) > 1:
			d.unknown = append(d.unknown, UnknownReason{Reason: ReasonAmbiguousMapping, Subject: key, Locations: locationsOf(elements)})
			d.holdBack(target)
		case mapped:
			assigned[key] = target
		case elements[0].Label != "":
			byLabel[elements[0].Label] = append(byLabel[elements[0].Label], elements[0])
		}
	}

	return assigned, byLabel
}

// reportUnmapped reports each element that no mapping key reached, neither by identifier nor by label.
func (d *drawn) reportUnmapped(byID, byLabel map[string][]DiagramElement, assigned map[string]string) {
	for _, key := range sortedKeys(byID) {
		if isDecided(key, byID, byLabel, assigned) {
			continue
		}

		d.differences = append(d.differences, Difference{
			Kind: DifferenceUnmapped, Subject: SubjectElement, From: key, Locations: locationsOf(byID[key]),
		})
	}
}

// isDecided says whether the mapping decided an element: it is mapped, ambiguous by identifier, or decided by
// the label fallback.
func isDecided(key string, byID, byLabel map[string][]DiagramElement, assigned map[string]string) bool {
	if _, ok := assigned[key]; ok {
		return true
	}

	return len(byID[key]) > 1 || fellBack(byLabel, &byID[key][0])
}

// placeElements records the places of the boxes of each mapped element under its CALM ID.
func (d *drawn) placeElements(byID map[string][]DiagramElement, assigned map[string]string) {
	for key, target := range assigned {
		for _, e := range byID[key] {
			d.elements[target] = append(d.elements[target], elementLocation(&e))
		}
	}
}

// mapArrows keeps the arrows whose both ends are mapped elements.
func (d *drawn) mapArrows(arrows []DiagramArrow, assigned map[string]string) {
	for i := range arrows {
		arrow := &arrows[i]
		from, fromOK := assigned[arrow.From.ElementID]
		dest, destOK := assigned[arrow.To.ElementID]

		if fromOK && destOK {
			d.arrows = append(d.arrows, arrowFact{
				from: from, to: dest, protocol: arrowProtocol(arrow.Label), loc: Location{Path: arrow.From.File, Line: arrow.Line},
			})
		}
	}
}

// labelFallback maps the elements of a mapping key that is a label. A label that is also an element_id of the
// diagram is not a fallback key: the element with that identifier owns it.
func (d *drawn) labelFallback(
	byLabel map[string][]DiagramElement, byID map[string][]DiagramElement, mapping, assigned map[string]string,
) {
	for _, label := range sortedKeys(byLabel) {
		target, mapped := mapping[label]
		if !mapped || byID[label] != nil {
			delete(byLabel, label)

			continue
		}

		elements := byLabel[label]
		if len(elements) > 1 {
			d.unknown = append(d.unknown, UnknownReason{Reason: ReasonAmbiguousMappingKey, Subject: label, Locations: locationsOf(elements)})
			d.holdBack(target)

			continue
		}

		assigned[elements[0].ID.ElementID] = target
	}
}

// fellBack says whether the label fallback decided an element: it is not unmapped, it is either mapped by its
// label or ambiguous.
func fellBack(byLabel map[string][]DiagramElement, e *DiagramElement) bool {
	return e.Label != "" && byLabel[e.Label] != nil
}

// holdBack keeps a CALM element out of the comparison.
func (d *drawn) holdBack(id string) {
	if id != "" {
		d.skip[id] = true
	}
}

// gaps reports each necessary element that no mapping value points to (a mapping gap, design D10).
func (d *drawn) gaps(required []string, mapping map[string]string) {
	mapped := map[string]bool{}
	for _, target := range mapping {
		mapped[target] = true
	}

	for _, id := range required {
		if !mapped[id] {
			d.unknown = append(d.unknown, UnknownReason{Reason: ReasonMappingGap, Subject: id})
			d.holdBack(id)
		}
	}
}
