package pgcr_processing

import (
	"raidhub/lib/web/bungie"
	"testing"
)

const regularRaidHash uint32 = 1374392663

func stat(v float32) bungie.DestinyHistoricalStatsValue {
	return bungie.DestinyHistoricalStatsValue{Basic: bungie.DestinyHistoricalStatsValuePair{Value: v}}
}

func newPGCR(hash uint32, startedFromBeginning bool, deathsPerPlayer ...float32) *bungie.DestinyPostGameCarnageReport {
	entries := make([]bungie.DestinyPostGameCarnageReportEntry, 0, len(deathsPerPlayer))
	for i, deaths := range deathsPerPlayer {
		entries = append(entries, bungie.DestinyPostGameCarnageReportEntry{
			Player: bungie.DestinyPostGameCarnageReportPlayer{
				DestinyUserInfo: bungie.DestinyUserInfo{MembershipId: int64(4611686018000000000 + i)},
			},
			CharacterId: int64(2305843009000000000 + i),
			Values: map[string]bungie.DestinyHistoricalStatsValue{
				"playerCount":             stat(float32(len(deathsPerPlayer))),
				"activityDurationSeconds": stat(600),
				"completionReason":        stat(0),
				"completed":               stat(1),
				"deaths":                  stat(deaths),
				"timePlayedSeconds":       stat(600),
			},
			Extended: &bungie.DestinyPostGameCarnageReportExtendedData{
				Values: map[string]bungie.DestinyHistoricalStatsValue{},
			},
		})
	}
	return &bungie.DestinyPostGameCarnageReport{
		ActivityDetails: bungie.DestinyHistoricalStatsActivity{
			InstanceId:           1,
			ReferenceId:          hash,
			DirectorActivityHash: hash,
		},
		Period:                          "2026-12-20T10:00:00Z",
		ActivityWasStartedFromBeginning: &startedFromBeginning,
		Entries:                         entries,
	}
}

func TestMorgethSurpassingDeathlessClearIsFlawless(t *testing.T) {
	inst, _, err := parsePGCRToInstance(newPGCR(morgethSurpassingHash, false, 0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if inst.Fresh != nil {
		t.Fatalf("fresh is unknown for this activity, got %v", *inst.Fresh)
	}
	if inst.Flawless == nil || !*inst.Flawless {
		t.Fatalf("deathless completed Morgeth Surpassing must be flawless, got %v", inst.Flawless)
	}
}

func TestMorgethSurpassingWithDeathIsNotFlawless(t *testing.T) {
	inst, _, err := parsePGCRToInstance(newPGCR(morgethSurpassingHash, false, 0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if inst.Flawless == nil || *inst.Flawless {
		t.Fatalf("a death must make the clear not flawless, got %v", inst.Flawless)
	}
}

func TestRegularRaidFlawlessStillRequiresFresh(t *testing.T) {
	cases := []struct {
		name  string
		fresh bool
		want  bool
	}{
		{"fresh deathless clear", true, true},
		{"checkpoint deathless clear", false, false},
	}
	for _, c := range cases {
		inst, _, err := parsePGCRToInstance(newPGCR(regularRaidHash, c.fresh, 0, 0))
		if err != nil {
			t.Fatal(err)
		}
		if inst.Flawless == nil || *inst.Flawless != c.want {
			t.Errorf("%s: flawless = %v, want %v", c.name, inst.Flawless, c.want)
		}
	}
}
