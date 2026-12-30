package activity_modifier

import (
	"slices"
	"strings"
	"testing"
)

const header = "starts_at,ends_at,activity_ids,modifiers,source\n"

func parse(rows string) ([]BackfillRange, error) {
	return ParseBackfill(strings.NewReader(header+rows), at("2026-12-29T17:00:00Z"))
}

func TestParseBackfillExpandsActivitiesAndNamedSurges(t *testing.T) {
	got, err := parse("2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10+12,Solar+Strand,post\n" +
		"2021-07-06T17:00:00Z,2023-02-28T17:00:00Z,9,2751349583+68890788,fixed\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d ranges, want 3", len(got))
	}
	if got[1].ActivityID != 12 || !slices.Equal(got[1].Hashes, []int64{solar, strand}) {
		t.Errorf("second activity = %+v", got[1])
	}
	if !slices.Equal(got[2].Hashes, []int64{68890788, 2751349583}) {
		t.Errorf("numeric hashes = %v", got[2].Hashes)
	}
}

func TestParseBackfillRejectsBadRows(t *testing.T) {
	for name, rows := range map[string]string{
		"unknown surge name":          "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,Solr,post\n",
		"range ends before start":     "2023-04-04T17:00:00Z,2023-03-28T17:00:00Z,10,Solar,post\n",
		"range reaches the collector": "2026-12-29T00:00:00Z,2026-12-30T00:00:00Z,10,Solar,post\n",
		"same activity overlaps":      "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,Solar,post\n2023-04-01T17:00:00Z,2023-04-08T17:00:00Z,9+10,Arc,post\n",
		"repeated modifier":           "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,Solar+Solar,post\n",
		"no activity":                 "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,,Solar,post\n",
	} {
		if _, err := parse(rows); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
