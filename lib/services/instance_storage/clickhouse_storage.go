package instance_storage

import (
	"context"

	"raidhub/lib/database/clickhouse"
	"raidhub/lib/dto"
	"raidhub/lib/services/instance_replication"
)

// StoreToClickHouse stores the instance data to ClickHouse as one row per instance
// with the players Nested column populated. Materialized views (e.g. weapon_meta_by_hour_mv)
// read from instance and populate analytics tables.
func StoreToClickHouse(inst *dto.Instance) error {
	conn := clickhouse.DB
	ctx := context.Background()

	batch, err := conn.PrepareBatch(ctx, "INSERT INTO instance")
	if err != nil {
		return err
	}
	defer batch.Abort()

	if err := batch.Append(instance_replication.ClickHouseRow(inst)...); err != nil {
		return err
	}
	return batch.Send()
}
