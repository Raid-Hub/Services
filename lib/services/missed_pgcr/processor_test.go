package missed_pgcr

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
)

type fakeLedger struct {
	mu          sync.Mutex
	archived    map[int64]bool
	stored      map[int64]bool
	archiveErr  error
	archiveCall []int64
}

func (l *fakeLedger) Archived(_ context.Context, ids IDs) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, id := range ids {
		if l.archived[id] {
			out[id] = true
		}
	}
	return out, nil
}

func (l *fakeLedger) Stored(_ context.Context, ids IDs) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, id := range ids {
		if l.stored[id] {
			out[id] = true
		}
	}
	return out, nil
}

func (l *fakeLedger) Archive(_ context.Context, id int64, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.archiveCall = append(l.archiveCall, id)
	return l.archiveErr
}

type fakeResolver struct {
	mu       sync.Mutex
	outcomes map[int64]Outcome
	resolved []int64
}

func (r *fakeResolver) Resolve(_ context.Context, id int64) Outcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resolved = append(r.resolved, id)
	return r.outcomes[id]
}

type fakeSpool struct {
	mu       sync.Mutex
	requeued []int64
}

func (s *fakeSpool) Requeue(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requeued = append(s.requeued, id)
}

func sorted(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

func TestEachResultTypeIsRoutedToItsDestination(t *testing.T) {
	ledger := &fakeLedger{archived: map[int64]bool{}, stored: map[int64]bool{}}
	resolver := &fakeResolver{outcomes: map[int64]Outcome{
		10: OutcomeStored,   // recovered
		20: OutcomeNotFound, // old: moves to the table
		30: OutcomeNotFound, // young: back to the spool
		40: OutcomeFailed,   // real failure: back to the spool
	}}
	spool := &fakeSpool{}
	p := NewProcessor(ledger, resolver, spool, Policy{CutoffID: 25}, 2)

	summary, err := p.Process(context.Background(), IDs{10, 20, 30, 40}, ProcessOptions{})

	if err != nil {
		t.Fatal(err)
	}
	if summary.Recovered != 1 || summary.MovedToTable != 1 || summary.StillPending != 1 || summary.Failed != 1 {
		t.Fatalf("got %+v", summary)
	}
	if !reflect.DeepEqual(ledger.archiveCall, []int64{20}) {
		t.Fatalf("archived %v, want only 20", ledger.archiveCall)
	}
	if !reflect.DeepEqual(sorted(spool.requeued), []int64{30, 40}) {
		t.Fatalf("requeued %v, want 30 and 40: recovered and archived ids must not return to the spool", spool.requeued)
	}
	if !reflect.DeepEqual(summary.FailedIDs, IDs{40}) {
		t.Fatalf("failed ids %v", summary.FailedIDs)
	}
}

func TestIDsAlreadyInTheTableAreNeverFetchedOrRequeued(t *testing.T) {
	ledger := &fakeLedger{archived: map[int64]bool{7: true}, stored: map[int64]bool{}}
	resolver := &fakeResolver{outcomes: map[int64]Outcome{}}
	spool := &fakeSpool{}
	p := NewProcessor(ledger, resolver, spool, Policy{}, 1)

	summary, err := p.Process(context.Background(), IDs{7, 8}, ProcessOptions{})

	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(resolver.resolved, []int64{8}) {
		t.Fatalf("resolved %v, want only 8", resolver.resolved)
	}
	if summary.SkippedArchived != 1 || slices.Contains(spool.requeued, 7) {
		t.Fatalf("got %+v requeued %v", summary, spool.requeued)
	}
}

func TestIDAlreadyStoredIsRecoveredWithoutAFetch(t *testing.T) {
	ledger := &fakeLedger{archived: map[int64]bool{}, stored: map[int64]bool{5: true}}
	resolver := &fakeResolver{outcomes: map[int64]Outcome{}}
	p := NewProcessor(ledger, resolver, &fakeSpool{}, Policy{}, 1)

	summary, _ := p.Process(context.Background(), IDs{5}, ProcessOptions{})

	if summary.Recovered != 1 || len(resolver.resolved) != 0 {
		t.Fatalf("got %+v, resolved %v", summary, resolver.resolved)
	}
}

func TestIDNewerThanLatestStaysInTheSpoolWithoutAFetchOrAFailure(t *testing.T) {
	ledger := &fakeLedger{archived: map[int64]bool{}, stored: map[int64]bool{}}
	resolver := &fakeResolver{outcomes: map[int64]Outcome{}}
	spool := &fakeSpool{}
	p := NewProcessor(ledger, resolver, spool, Policy{CutoffID: 1000}, 1)

	summary, _ := p.Process(context.Background(), IDs{500}, ProcessOptions{LatestID: 100})

	if summary.StillPending != 1 || summary.Failed != 0 || len(resolver.resolved) != 0 || !reflect.DeepEqual(spool.requeued, []int64{500}) {
		t.Fatalf("got %+v resolved %v requeued %v", summary, resolver.resolved, spool.requeued)
	}
}

func TestFailedArchiveWriteReturnsTheIDToTheSpool(t *testing.T) {
	ledger := &fakeLedger{archived: map[int64]bool{}, stored: map[int64]bool{}, archiveErr: errors.New("db down")}
	resolver := &fakeResolver{outcomes: map[int64]Outcome{3: OutcomeNotFound}}
	spool := &fakeSpool{}
	p := NewProcessor(ledger, resolver, spool, Policy{CutoffID: 100}, 1)

	summary, _ := p.Process(context.Background(), IDs{3}, ProcessOptions{})

	if summary.Failed != 1 || summary.MovedToTable != 0 || !reflect.DeepEqual(spool.requeued, []int64{3}) {
		t.Fatalf("got %+v requeued %v: an id that could not be recorded must not be lost", summary, spool.requeued)
	}
}
