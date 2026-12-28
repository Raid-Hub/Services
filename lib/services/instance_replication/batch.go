// Package instance_replication copies changed instances from Postgres to ClickHouse.
package instance_replication

import (
	"raidhub/lib/dto"
	"time"
)

// Change is one outbox entry: an instance whose Postgres rows were written.
type Change struct {
	Seq        int64
	InstanceId int64
	// OldDateCompleted is the run's date before it was updated or deleted, nil for other changes. ClickHouse identifies
	// a run by date and ID, so the old date is needed to remove the row the run had before.
	OldDateCompleted *time.Time
}

// Batch is a set of changes with the current state of their instances, all read from one snapshot.
type Batch struct {
	// Version orders copies of the same instance in ClickHouse: the highest wins.
	Version   uint64
	Changes   []Change
	Instances []Instance
	OldestAge time.Duration
}

// Instance is a stored run with the columns ingest does not set.
type Instance struct {
	dto.Instance
	IsWhitelisted bool
	SeasonId      uint16
}

// Removal is a ClickHouse row that no longer exists in Postgres. ClickHouse identifies a row by both fields.
type Removal struct {
	InstanceId    int64
	DateCompleted time.Time
}

func (b Batch) instanceIds() []int64 {
	seen := make(map[int64]bool, len(b.Changes))
	var ids []int64
	for _, c := range b.Changes {
		if !seen[c.InstanceId] {
			seen[c.InstanceId] = true
			ids = append(ids, c.InstanceId)
		}
	}
	return ids
}

// Removals lists the rows left behind by instances that were deleted or whose completion date moved.
// It never names the row an instance has now, because that removal would hide the live copy.
func (b Batch) Removals() []Removal {
	type key struct{ instanceId, completed int64 }
	skip := make(map[key]bool, len(b.Instances))
	for _, inst := range b.Instances {
		skip[key{inst.InstanceId, inst.DateCompleted.Unix()}] = true
	}

	var removals []Removal
	for _, c := range b.Changes {
		if c.OldDateCompleted == nil {
			continue
		}
		k := key{c.InstanceId, c.OldDateCompleted.Unix()}
		if skip[k] {
			continue
		}
		skip[k] = true
		removals = append(removals, Removal{InstanceId: c.InstanceId, DateCompleted: *c.OldDateCompleted})
	}
	return removals
}
