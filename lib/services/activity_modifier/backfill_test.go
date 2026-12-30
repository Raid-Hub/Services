package activity_modifier

import (
	"slices"
	"strings"
	"testing"
)

const header = "starts_at,ends_at,activity_ids,version_id,modifiers,source\n"

func parse(rows string) ([]BackfillRange, error) {
	return ParseBackfill(strings.NewReader(header+rows), at("2027-01-05T00:00:00Z"))
}

func TestParseBackfillExpandsActivities(t *testing.T) {
	got, err := parse("2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10+12,4,426976067+3810297122,post\n" +
		"2021-07-06T17:00:00Z,2023-02-28T17:00:00Z,9,4,2751349583+68890788,fixed\n")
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
		"modifier name":            "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,4,Solar,post\n",
		"range ends before start":  "2023-04-04T17:00:00Z,2023-03-28T17:00:00Z,10,4,426976067,post\n",
		"range past the last week": "2026-12-29T00:00:00Z,2027-01-05T17:00:00Z,10,4,426976067,post\n",
		"same activity overlaps":   "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,4,426976067,post\n2023-04-01T17:00:00Z,2023-04-08T17:00:00Z,9+10,4,2691200658,post\n",
		"repeated modifier":        "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,4,426976067+426976067,post\n",
		"no activity":              "2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,,4,426976067,post\n",
	} {
		if _, err := parse(rows); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseBackfillSkipsCommentsAndReportsTheFileLine(t *testing.T) {
	got, err := ParseBackfill(strings.NewReader("# legend\n"+header+"# Vow: Solar\n2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,4,426976067,post\n"), at("2027-01-05T00:00:00Z"))
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d ranges, err %v", len(got), err)
	}
	_, err = parse("# Vow: Solar\n2023-03-28T17:00:00Z,2023-04-04T17:00:00Z,10,4,Solar,post\n")
	if err == nil || !strings.Contains(err.Error(), "line 3:") {
		t.Errorf("error = %v, want line 3", err)
	}
}

func TestParseBackfillKeepsVersionsOfARaidApart(t *testing.T) {
	got, err := parse("2018-07-17T17:00:00Z,2018-07-24T17:00:00Z,2,3,426976067,post\n" +
		"2018-07-17T17:00:00Z,2018-07-24T17:00:00Z,2,4,2691200658,post\n")
	if err != nil {
		t.Fatal(err)
	}
	if got[0].VersionID != 3 || got[1].VersionID != 4 {
		t.Errorf("versions = %d, %d", got[0].VersionID, got[1].VersionID)
	}
}
