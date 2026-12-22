package missed_pgcr

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestReportShowsCountsAndRowsWithoutCollapsingIDs(t *testing.T) {
	var out bytes.Buffer
	Report{
		TableRows: 27896,
		SpoolIDs:  11,
		RowsLimit: 50,
		RowsShown: 2,
		Rows: []ArchivedRow{
			{17141409366, time.Date(2026, 12, 29, 1, 2, 3, 0, time.UTC), ReasonPGCRNotFound},
			{17141409367, time.Date(2026, 12, 29, 1, 2, 3, 0, time.UTC), ReasonPGCRNotFound},
		},
	}.Write(&out)

	for _, want := range []string{"rows: 27896", "waiting:     11", "17141409366  2026-12-29T01:02:03Z  pgcr_not_found", "17141409367  "} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("report missing %q:\n%s", want, out.String())
		}
	}
}
