package policy

import "testing"

func TestConflictSortObligationTieBreakers(t *testing.T) {
	r := ConflictReport{Conflicts: []Conflict{{AffirmativeObligation: "b"}, {AffirmativeObligation: "a", NegativeObligation: "z"}, {AffirmativeObligation: "a", NegativeObligation: "a"}}, Losses: []Loss{{By: Supersession{PrecedenceID: "b"}}, {By: Supersession{PrecedenceID: "a"}}}}
	sortReport(&r)

	got := [4]string{r.Conflicts[0].AffirmativeObligation, r.Conflicts[0].NegativeObligation, r.Conflicts[2].AffirmativeObligation, r.Losses[0].By.PrecedenceID}
	if got != [4]string{"a", "a", "b", "a"} {
		t.Fatalf("report=%+v", r)
	}
}
