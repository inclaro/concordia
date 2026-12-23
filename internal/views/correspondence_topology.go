package views

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// compare gives the differences between the diagram and the selected projections. `missing` and `incorrect`
// are judged against each projection; `extra` against all of them: an element or an arrow is extra only when no
// selected projection has it.
func (d *drawn) compare(selections []selection, required []string, complete bool) []Difference {
	out := make([]Difference, 0, len(selections)+1)

	arrows := d.arrowsByPair()
	consumed := map[pair]bool{}

	for _, s := range selections {
		out = append(out, d.compareElements(&s, required)...)
		out = append(out, d.compareRelationships(&s, arrows, consumed)...)
	}

	if complete {
		out = append(out, d.extraElements(selections)...)
		out = append(out, d.extraArrows(selections, arrows, consumed)...)
	}

	return out
}

func (d *drawn) arrowsByPair() map[pair][]arrowFact {
	byPair := map[pair][]arrowFact{}

	for _, a := range d.arrows {
		if !d.skip[a.from] && !d.skip[a.to] {
			byPair[pair{a.from, a.to}] = append(byPair[pair{a.from, a.to}], a)
		}
	}

	return byPair
}

// compareElements reports each necessary element that the projection shows and the diagram does not.
func (d *drawn) compareElements(sel *selection, required []string) []Difference {
	shown := projectedElementIDs(sel.proj)

	var out []Difference

	for _, id := range required {
		if shown[id] && d.isMissing(id) {
			out = append(out, Difference{Kind: DifferenceMissing, Subject: SubjectElement, Basis: sel.basis, From: id})
		}
	}

	return out
}

// isMissing says whether a comparable CALM element has no box in the diagram.
func (d *drawn) isMissing(id string) bool {
	return !d.skip[id] && d.elements[id] == nil
}

// projectedElementIDs gives the IDs of the elements that a projection shows.
func projectedElementIDs(p *Projection) map[string]bool {
	shown := make(map[string]bool, len(p.Elements))
	for i := range p.Elements {
		shown[p.Elements[i].ID] = true
	}

	return shown
}

// extraElements reports each diagram element that no selected projection shows.
func (d *drawn) extraElements(selections []selection) []Difference {
	known := map[string]bool{}

	for _, s := range selections {
		maps.Copy(known, projectedElementIDs(s.proj))
	}

	var out []Difference

	for _, id := range sortedKeys(d.elements) {
		if !known[id] && !d.skip[id] {
			out = append(out, Difference{Kind: DifferenceExtra, Subject: SubjectElement, From: id, Locations: sortedLocations(d.elements[id])})
		}
	}

	return out
}

// rowsByPair groups the relationships of a projection by tail and head.
func rowsByPair(p *Projection) map[pair][]*ProjectionRelationship {
	rows := map[pair][]*ProjectionRelationship{}

	for i := range p.Relationships {
		row := &p.Relationships[i]
		rows[pair{row.From, row.To}] = append(rows[pair{row.From, row.To}], row)
	}

	return rows
}

// compareRelationships reports the relationships of one projection that the diagram lacks (`missing`), draws
// the other way round, or draws with another protocol (`incorrect`). The reversed arrow of an `incorrect`
// direction is consumed: it is not also `extra`.
func (d *drawn) compareRelationships(sel *selection, arrows map[pair][]arrowFact, consumed map[pair]bool) []Difference {
	rows := rowsByPair(sel.proj)

	var out []Difference

	for _, key := range sortedPairs(rows) {
		if d.skip[key.from] || d.skip[key.to] {
			continue
		}

		reversed := pair{key.to, key.from}
		drawnArrows, drawnHere := arrows[key]
		base := Difference{Subject: SubjectRelationship, Basis: sel.basis, From: key.from, To: key.to}

		switch {
		case drawnHere:
			if detail, wrong := protocolMismatch(drawnArrows, rows[key]); wrong {
				base.Kind, base.Detail, base.Locations = DifferenceIncorrect, detail, arrowLocations(drawnArrows)
				out = append(out, base)
			}
		case len(arrows[reversed]) > 0 && rows[reversed] == nil:
			consumed[reversed] = true
			base.Kind, base.Detail, base.Locations = DifferenceIncorrect, "direction", arrowLocations(arrows[reversed])
			out = append(out, base)
		default:
			base.Kind = DifferenceMissing
			out = append(out, base)
		}
	}

	return out
}

// extraArrows reports each drawn pair that no selected projection has, and that is not the reversed arrow of an
// incorrect direction.
func (d *drawn) extraArrows(selections []selection, arrows map[pair][]arrowFact, consumed map[pair]bool) []Difference {
	known := selectedPairs(selections)

	var out []Difference

	for _, p := range sortedPairs(arrows) {
		if !known[p] && !consumed[p] {
			out = append(out, Difference{
				Kind: DifferenceExtra, Subject: SubjectRelationship, From: p.from, To: p.to, Locations: arrowLocations(arrows[p]),
			})
		}
	}

	return out
}

func selectedPairs(selections []selection) map[pair]bool {
	known := map[pair]bool{}

	for _, s := range selections {
		for p := range rowsByPair(s.proj) {
			known[p] = true
		}
	}

	return known
}

// protocolMismatch says whether an arrow carries a protocol that the rows of the same pair do not have. It is
// compared only when both sides carry a protocol.
func protocolMismatch(arrows []arrowFact, rows []*ProjectionRelationship) (string, bool) {
	held := heldProtocols(rows)
	if len(held) == 0 {
		return "", false
	}

	for _, a := range arrows {
		if a.protocol == "" || slices.ContainsFunc(held, func(p string) bool { return strings.EqualFold(p, a.protocol) }) {
			continue
		}

		slices.Sort(held)

		return "protocol " + a.protocol + " " + strings.Join(held, ","), true
	}

	return "", false
}

// heldProtocols gives the non-empty protocols that the rows of a pair carry.
func heldProtocols(rows []*ProjectionRelationship) []string {
	var held []string

	for _, row := range rows {
		if p := strings.TrimSpace(deref(row.Protocol)); p != "" {
			held = append(held, p)
		}
	}

	return held
}

// protocolWords are the labels that name a transport or wire protocol. An arrow label is a protocol only when it
// is one of these, or when it ends in a bracketed technology as in the C4 notation `Description [HTTPS]`.
// Any other label is a description that the comparison does not read.
var protocolWords = map[string]bool{
	"http": true, "https": true, "grpc": true, "tcp": true, "udp": true, "tls": true, "amqp": true, "mqtt": true,
	"kafka": true, "jdbc": true, "sql": true, "graphql": true, "rest": true, "soap": true, "ws": true, "wss": true,
	"websocket": true, "ssh": true, "sftp": true, "ftp": true, "smtp": true, "redis": true, "nats": true,
}

var bracketTechnology = regexp.MustCompile(`\[([^\[\]]+)\]\s*$`)

// arrowProtocol gives the protocol that an arrow label carries, or "" when the label is a description.
func arrowProtocol(label string) string {
	label = strings.TrimSpace(label)

	if m := bracketTechnology.FindStringSubmatch(label); m != nil {
		return strings.TrimSpace(m[1])
	}

	if protocolWords[strings.ToLower(label)] {
		return label
	}

	return ""
}

func sortedPairs[V any](set map[pair]V) []pair {
	out := slices.Collect(maps.Keys(set))
	slices.SortFunc(out, func(a, b pair) int { return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to)) })

	return out
}
