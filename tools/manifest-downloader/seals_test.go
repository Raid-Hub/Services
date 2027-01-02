package main

import (
	"encoding/json"
	"testing"
)

func sealFixture(t *testing.T) sealManifest {
	t.Helper()
	var manifest sealManifest
	err := json.Unmarshal([]byte(`{
		"Nodes": {
			"1": {"displayProperties": {"name": "Legacy Titles"}},
			"2": {"parentNodeHashes": [1], "completionRecordHash": 10, "children": {"records": [{"recordHash": 11}]}},
			"3": {"children": {"records": [{"recordHash": 11}, {"recordHash": 12}]}},
			"4": {"completionRecordHash": 10}
		},
		"Records": {
			"10": {"titleInfo": {"titlesByGender": {"Male": "Godslayer"}}},
			"11": {"objectiveHashes": [20]},
			"12": {}
		},
		"Objectives": {"20": {"progressDescription": "Abyss encounter completed"}}
	}`), &manifest)
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func TestSealEntryListsARaidTriumphOnceUnderTheSeal(t *testing.T) {
	entry, err := sealFixture(t).entry(sealDefinition{Key: "k", NodeHash: 2, RaidNodeHash: 3}, "en", false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range entry.Triumphs {
		got = append(got, item.Section)
	}
	if len(got) != 2 || got[0] != "seal" || got[1] != "other" || entry.Triumphs[1].Hash != 12 {
		t.Errorf("got %v", entry.Triumphs)
	}
}

func TestSealUnderLegacyTitlesIsLegacy(t *testing.T) {
	manifest := sealFixture(t)
	if !manifest.isLegacy(2) || manifest.isLegacy(4) {
		t.Errorf("legacy: node 2 = %v, node 4 = %v", manifest.isLegacy(2), manifest.isLegacy(4))
	}
}

func TestOnlyEnglishObjectiveLabelsAreShortened(t *testing.T) {
	manifest := sealFixture(t)
	if got := manifest.triumph(11, "seal", "en").Objectives[20]; got != "Abyss" {
		t.Errorf("en label %q", got)
	}
	if got := manifest.triumph(11, "seal", "es").Objectives[20]; got != "Abyss encounter completed" {
		t.Errorf("es label %q", got)
	}
}
