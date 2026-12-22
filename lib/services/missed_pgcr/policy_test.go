package missed_pgcr

import "testing"

func TestNotFoundIsArchivedOnlyAtOrBelowTheCutoff(t *testing.T) {
	policy := Policy{CutoffID: 1000}

	for _, c := range []struct {
		id   int64
		want Disposition
	}{
		{999, DispositionArchived},
		{1000, DispositionArchived},
		{1001, DispositionPending},
	} {
		if got := policy.Route(c.id, OutcomeNotFound); got != c.want {
			t.Errorf("not found at id %d with cutoff 1000: got %s, want %s", c.id, got, c.want)
		}
	}
}

func TestRealFailureOfAnOldIDNeverArchivesIt(t *testing.T) {
	policy := Policy{CutoffID: 1000}

	if got := policy.Route(5, OutcomeFailed); got != DispositionFailed {
		t.Fatalf("got %s, want failed: a failure says nothing about whether the PGCR exists", got)
	}
}

func TestResolvedOutcomesAreRecovered(t *testing.T) {
	policy := Policy{CutoffID: 1000}

	for _, o := range []Outcome{OutcomeStored, OutcomeNonRaid, OutcomeRequeued} {
		if got := policy.Route(5, o); got != DispositionRecovered {
			t.Errorf("%s: got %s, want recovered", o, got)
		}
	}
}

func TestNoCutoffArchivesNothing(t *testing.T) {
	if got := (Policy{}).Route(1, OutcomeNotFound); got != DispositionPending {
		t.Fatalf("got %s, want pending: with no instance old enough, no id is old", got)
	}
}
