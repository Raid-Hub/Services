package main

import (
	"encoding/json"
	"slices"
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
			"10": {"titleInfo": {"titlesByGender": {"Male": "Godslayer"}}}
		}
	}`), &manifest)
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func TestSealEntryListsARaidTriumphOnceUnderTheSeal(t *testing.T) {
	entry, err := sealFixture(t).entry(sealDefinition{Key: "k", NodeHash: 2, RaidNodeHash: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(entry.Triumphs, []int64{11}) || !slices.Equal(entry.OtherTriumphs, []int64{12}) {
		t.Errorf("seal %v, other %v", entry.Triumphs, entry.OtherTriumphs)
	}
}

func TestSealUnderLegacyTitlesIsLegacy(t *testing.T) {
	manifest := sealFixture(t)
	if !manifest.isLegacy(2) || manifest.isLegacy(4) {
		t.Errorf("legacy: node 2 = %v, node 4 = %v", manifest.isLegacy(2), manifest.isLegacy(4))
	}
}
