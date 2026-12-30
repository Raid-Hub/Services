package activity_modifier

import (
	"slices"
	"strings"
	"testing"
)

func parse(records string) ([]BackfillRange, error) {
	file := `{"steps":[{"step":1,"tables":{"activity_modifier":[` + records + `]}}]}`
	return ParseBackfill(strings.NewReader(file), at("2027-01-05T00:00:00Z"))
}

func record(activity, version, starts, ends, hashes string) string {
	return `{"activity_id":` + activity + `,"version_id":` + version + `,"starts_at":"` + starts + `","ends_at":"` + ends + `","modifier_hashes":[` + hashes + `]}`
}

const (
	march28 = "2023-03-28T17:00:00Z"
	april1  = "2023-04-01T17:00:00Z"
	april4  = "2023-04-04T17:00:00Z"
)

func TestParseBackfillKeepsVersionsOfARaidApart(t *testing.T) {
	got, err := parse(record("2", "3", march28, april4, "3810297122,426976067") + "," + record("2", "4", march28, april4, "2691200658"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].VersionID != 3 || got[1].VersionID != 4 {
		t.Fatalf("got %+v", got)
	}
	if !slices.Equal(got[0].Hashes, []int64{solar, strand}) {
		t.Errorf("hashes = %v", got[0].Hashes)
	}
}

func TestParseBackfillRejectsBadRecords(t *testing.T) {
	for name, records := range map[string]string{
		"range ends before start":  record("10", "4", april4, march28, "426976067"),
		"range past the last week": record("10", "4", march28, "2027-01-05T17:00:00Z", "426976067"),
		"same activity overlaps":   record("10", "4", march28, april4, "426976067") + "," + record("10", "4", april1, "2023-04-08T17:00:00Z", "2691200658"),
		"repeated modifier":        record("10", "4", march28, april4, "426976067,426976067"),
		"no modifiers":             record("10", "4", march28, april4, ""),
		"no activity":              record("0", "4", march28, april4, "426976067"),
		"misspelled field":         `{"activity":10}`,
	} {
		if _, err := parse(records); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
