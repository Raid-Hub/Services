package instance_replication

import (
	"context"
	"fmt"
	"raidhub/lib/dto"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type ClickHouseReplica struct {
	conn driver.Conn
}

func NewClickHouseReplica(conn driver.Conn) ClickHouseReplica {
	return ClickHouseReplica{conn: conn}
}

// Write inserts the batch's instances and removals.
func (r ClickHouseReplica) Write(ctx context.Context, batch Batch) error {
	insert, err := r.conn.PrepareBatch(ctx, "INSERT INTO instance_replica")
	if err != nil {
		return fmt.Errorf("preparing replica insert: %w", err)
	}
	defer insert.Abort()

	for _, inst := range batch.Instances {
		if err := insert.Append(r.row(inst, batch.Version, 0)...); err != nil {
			return fmt.Errorf("adding instance %d: %w", inst.InstanceId, err)
		}
	}
	for _, removal := range batch.Removals() {
		// ClickHouse needs every column; only the ID and completion date identify the row being removed.
		removed := Instance{Instance: dto.Instance{
			InstanceId: removal.InstanceId, DateStarted: removal.DateCompleted, DateCompleted: removal.DateCompleted, SkullHashes: []uint32{},
		}}
		if err := insert.Append(r.row(removed, batch.Version, 1)...); err != nil {
			return fmt.Errorf("adding removal of instance %d: %w", removal.InstanceId, err)
		}
	}
	if err := insert.Send(); err != nil {
		return fmt.Errorf("sending %d changes: %w", len(batch.Changes), err)
	}
	return nil
}

// row returns the values in the column order of instance_replica: the instance table's columns, then its own.
func (r ClickHouseReplica) row(inst Instance, version uint64, isDeleted uint8) []any {
	return append(inst.columns(), version, isDeleted)
}

// columns returns the values in the column order of instance_live.
func (i Instance) columns() []any {
	return append(ClickHouseRow(&i.Instance), boolToUInt8(i.IsWhitelisted), i.SeasonId, i.SkullHashes)
}
