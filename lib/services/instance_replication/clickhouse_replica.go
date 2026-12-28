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

// Write inserts the batch's instances and removals. instance_replica has the instance table's columns,
// then version and is_deleted.
func (r ClickHouseReplica) Write(ctx context.Context, batch Batch) error {
	insert, err := r.conn.PrepareBatch(ctx, "INSERT INTO instance_replica")
	if err != nil {
		return fmt.Errorf("preparing replica insert: %w", err)
	}
	defer insert.Abort()

	for _, inst := range batch.Instances {
		row := append(ClickHouseRow(inst), batch.Version, uint8(0))
		if err := insert.Append(row...); err != nil {
			return fmt.Errorf("adding instance %d: %w", inst.InstanceId, err)
		}
	}
	for _, removal := range batch.Removals() {
		// ClickHouse needs every column; only the ID and completion date identify the row being removed.
		removed := &dto.Instance{InstanceId: removal.InstanceId, DateStarted: removal.DateCompleted, DateCompleted: removal.DateCompleted}
		row := append(ClickHouseRow(removed), batch.Version, uint8(1))
		if err := insert.Append(row...); err != nil {
			return fmt.Errorf("adding removal of instance %d: %w", removal.InstanceId, err)
		}
	}
	if err := insert.Send(); err != nil {
		return fmt.Errorf("sending %d changes: %w", len(batch.Changes), err)
	}
	return nil
}
