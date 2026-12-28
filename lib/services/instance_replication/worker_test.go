package instance_replication

import (
	"context"
	"errors"
	"raidhub/lib/dto"
	"reflect"
	"testing"
	"time"
)

var (
	noon = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	one  = noon.Add(time.Hour)
)

// Naming a live row as removed would hide a real run; missing a stale one would count a run twice.
func TestRemovals(t *testing.T) {
	cases := []struct {
		name      string
		changes   []Change
		instances []Instance
		want      []Removal
	}{
		{"an edit that keeps the date removes nothing", []Change{{InstanceId: 7, StaleDateCompleted: &noon}},
			[]Instance{{Instance: dto.Instance{InstanceId: 7, DateCompleted: noon.In(time.FixedZone("", 3600))}}}, nil},
		{"a moved date removes only the old row", []Change{{InstanceId: 7, StaleDateCompleted: &noon}, {InstanceId: 7, StaleDateCompleted: &one}},
			[]Instance{{Instance: dto.Instance{InstanceId: 7, DateCompleted: one}}}, []Removal{{7, noon}}},
		{"a deleted run is removed", []Change{{InstanceId: 7}, {InstanceId: 7, StaleDateCompleted: &noon}},
			nil, []Removal{{7, noon}}},
		{"another run at the same time does not protect a deleted one", []Change{{InstanceId: 7, StaleDateCompleted: &noon}},
			[]Instance{{Instance: dto.Instance{InstanceId: 8, DateCompleted: noon}}}, []Removal{{7, noon}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (Batch{Changes: c.changes, Instances: c.instances}).Removals(); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Removals = %v, want %v", got, c.want)
			}
		})
	}
}

type fakeOutbox struct {
	queued []Change
	busy   bool
}

func (o *fakeOutbox) Acquire(context.Context) (bool, error) { return !o.busy, nil }
func (o *fakeOutbox) Next(context.Context, int) (Batch, error) {
	return Batch{Changes: o.queued}, nil
}
func (o *fakeOutbox) Clear(_ context.Context, changes []Change) error {
	o.queued = o.queued[len(changes):]
	return nil
}
func (o *fakeOutbox) Release() {}

type fakeReplica struct {
	err     error
	written []Change
}

func (r *fakeReplica) Write(_ context.Context, batch Batch) error {
	if r.err == nil {
		r.written = append(r.written, batch.Changes...)
	}
	return r.err
}

func TestChangesStayQueuedUntilClickHouseAcceptsThem(t *testing.T) {
	outbox := &fakeOutbox{queued: []Change{{Seq: 1, InstanceId: 7}}}
	replica := &fakeReplica{err: errors.New("clickhouse is down")}
	worker := NewWorker(outbox, replica)

	if _, err := worker.CopyNext(context.Background()); err == nil || len(outbox.queued) != 1 {
		t.Fatalf("after a failed write: err = %v, queued = %d, want an error and 1", err, len(outbox.queued))
	}

	replica.err = nil
	if _, err := worker.CopyNext(context.Background()); err != nil || len(outbox.queued) != 0 || len(replica.written) != 1 {
		t.Fatalf("after recovery: err = %v, queued = %d, written = %d", err, len(outbox.queued), len(replica.written))
	}
}

// A second process writing alongside the first could replace a newer copy with an older one.
func TestNothingIsCopiedWhileAnotherProcessHoldsTheOutbox(t *testing.T) {
	outbox := &fakeOutbox{queued: []Change{{Seq: 1, InstanceId: 7}}, busy: true}
	replica := &fakeReplica{}

	if _, err := NewWorker(outbox, replica).CopyNext(context.Background()); err != nil || len(replica.written) != 0 {
		t.Fatalf("err = %v, written = %d, want nothing written", err, len(replica.written))
	}
}
