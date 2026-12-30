package activity_modifier

import (
	"strings"
	"testing"
)

func parseDefinitions(records string) ([]Definition, error) {
	return ParseDefinitions(strings.NewReader(`{"steps":[{"step":1,"tables":{"activity_modifier_definition":[` + records + `]}}]}`))
}

const solarDefinition = `{"hash":426976067,"name":"Solar Surge","description":"Bonus to outgoing Solar damage.","icon_path":"/solar.png"}`

func TestParseDefinitionsReadsAMissingIconAsNone(t *testing.T) {
	got, err := parseDefinitions(solarDefinition + `,{"hash":1,"name":"Iconless","description":""}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].IconPath == nil || *got[0].IconPath != "/solar.png" || got[1].IconPath != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestParseDefinitionsRejectsBadRecords(t *testing.T) {
	for name, records := range map[string]string{
		"no hash":           `{"name":"Solar Surge","description":""}`,
		"no name":           `{"hash":1,"description":""}`,
		"repeated hash":     solarDefinition + "," + solarDefinition,
		"misspelled field":  `{"hash":1,"name":"A","descripton":""}`,
		"nothing to record": ``,
	} {
		if _, err := parseDefinitions(records); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
