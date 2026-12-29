package instance_replication

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// copiedRow is a run as one database holds it. Contents is equal for two rows exactly when every copied column is.
type copiedRow struct {
	InstanceId    int64
	DateCompleted time.Time
	Contents      string
}

// newCopiedRow takes the columns of instance_live in order. Players, characters and weapons have no order in Postgres,
// so they are compared sorted.
func newCopiedRow(columns []any) copiedRow {
	row := copiedRow{InstanceId: columns[0].(int64), DateCompleted: columns[7].(time.Time)}
	contents := make([]any, len(columns))
	for i, column := range columns {
		switch v := column.(type) {
		case time.Time:
			contents[i] = v.Unix()
		case []map[string]any:
			contents[i] = sortedPlayers(v)
		default:
			contents[i] = v
		}
	}
	row.Contents = fmt.Sprint(contents...)
	return row
}

func sortedPlayers(players []map[string]any) []map[string]any {
	return sortedBy(players, "membership_id", func(player map[string]any) {
		player["characters"] = sortedBy(player["characters"].([]map[string]any), "character_id", func(character map[string]any) {
			character["weapons"] = sortedBy(character["weapons"].([]map[string]any), "weapon_hash", func(map[string]any) {})
		})
	})
}

func sortedBy(rows []map[string]any, key string, each func(map[string]any)) []map[string]any {
	for _, row := range rows {
		each(row)
	}
	slices.SortFunc(rows, func(a, b map[string]any) int {
		return cmp.Compare(fmt.Sprint(a[key]), fmt.Sprint(b[key]))
	})
	return rows
}

// Differences are the runs ClickHouse does not hold as Postgres does.
type Differences struct {
	Missing []Change
	Changed []Change
	// Extra are ClickHouse rows with no Postgres row for that run and date.
	Extra []Change
}

func newDifferences(inPostgres, inClickHouse []copiedRow) Differences {
	type key struct{ instanceId, completed int64 }
	copies := make(map[key]copiedRow, len(inClickHouse))
	for _, row := range inClickHouse {
		copies[key{row.InstanceId, row.DateCompleted.Unix()}] = row
	}

	var d Differences
	for _, row := range inPostgres {
		k := key{row.InstanceId, row.DateCompleted.Unix()}
		found, ok := copies[k]
		delete(copies, k)
		if !ok {
			d.Missing = append(d.Missing, Change{InstanceId: row.InstanceId})
		} else if found.Contents != row.Contents {
			d.Changed = append(d.Changed, Change{InstanceId: row.InstanceId})
		}
	}
	for _, row := range copies {
		d.Extra = append(d.Extra, Change{InstanceId: row.InstanceId, OldDateCompleted: &row.DateCompleted})
	}
	return d
}

// foundIn keeps the differences that an earlier comparison of the same runs also found.
func (d Differences) foundIn(earlier Differences) Differences {
	before := map[int64]bool{}
	for _, change := range earlier.all() {
		before[change.InstanceId] = true
	}
	isNew := func(change Change) bool { return !before[change.InstanceId] }
	return Differences{
		Missing: slices.DeleteFunc(d.Missing, isNew),
		Changed: slices.DeleteFunc(d.Changed, isNew),
		Extra:   slices.DeleteFunc(d.Extra, isNew),
	}
}

func (d Differences) all() []Change {
	return slices.Concat(d.Missing, d.Changed, d.Extra)
}
