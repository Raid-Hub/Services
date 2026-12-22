package cheat_detection

import "testing"

func TestEveryHeuristicIsRegisteredUnderItsOwnActivityId(t *testing.T) {
	all := []*ActivityHeuristic{
		&LeviathanHeuristic, &EaterOfWorldsHeuristic, &SpireOfStarsHeuristic, &LastWishHeuristic,
		&ScourgeOfThePastHeuristic, &CrownOfSorrowHeuristic, &GardenOfSalvationHeuristic,
		&DeepStoneCryptHeuristic, &VaultOfGlassHeuristic, &VowOfTheDiscipleHeuristic,
		&KingsFallHeuristic, &RootOfNightmaresHeuristic, &CrotasEndHeuristic,
		&SalvationsEdgeHeuristic, &DesertPerpetualHeuristic, &EpicDesertPerpetualHeuristic,
		&PantheonHeuristic, &Pantheon2Heuristic,
	}

	seenBits := map[uint64]string{}
	for _, h := range all {
		if got := getActivityHeuristic(&Instance{Activity: int(h.ActivityId)}); got != h {
			t.Errorf("activity %d resolves to %q, want %q", h.ActivityId, got.RaidName, h.RaidName)
		}
		if other, dup := seenBits[h.RaidBit]; dup {
			t.Errorf("%q and %q share raid bit %b", h.RaidName, other, h.RaidBit)
		}
		seenBits[h.RaidBit] = h.RaidName
	}
}

func TestRaidBitsMatchTheActivityIdSoStoredBitmasksStayReadable(t *testing.T) {
	// Stored cheat_check_bitmask values are read by the API and web app by bit position. Raids
	// 1-16 use bit == activity id; inserting a constant mid-list in types.go would shift every
	// later reason and reinterpret existing rows.
	for _, h := range []*ActivityHeuristic{
		&LeviathanHeuristic, &EaterOfWorldsHeuristic, &SpireOfStarsHeuristic, &LastWishHeuristic,
		&ScourgeOfThePastHeuristic, &CrownOfSorrowHeuristic, &GardenOfSalvationHeuristic,
		&DeepStoneCryptHeuristic, &VaultOfGlassHeuristic, &VowOfTheDiscipleHeuristic,
		&KingsFallHeuristic, &RootOfNightmaresHeuristic, &CrotasEndHeuristic,
		&SalvationsEdgeHeuristic, &DesertPerpetualHeuristic, &EpicDesertPerpetualHeuristic,
	} {
		if want := uint64(1) << uint(h.ActivityId); h.RaidBit != want {
			t.Errorf("%s raid bit = %b, want 1<<%d", h.RaidName, h.RaidBit, h.ActivityId)
		}
	}

	pinned := map[string][2]uint64{
		"Pantheon2":          {Pantheon2, 1 << 34},
		"RestrictedPGCR":     {RestrictedPGCR, 1 << 46},
		"TimeDilation":       {TimeDilation, 1 << 51},
		"Solo":               {Solo, 1 << 53},
		"TooFast":            {TooFast, 1 << 60},
		"TooFewPlayersFresh": {TooFewPlayersFresh, 1 << 62},
	}
	for name, v := range pinned {
		if v[0] != v[1] {
			t.Errorf("%s = %b, want %b", name, v[0], v[1])
		}
	}
}

func TestUnknownActivityGetsNoLowmanOrKillRules(t *testing.T) {
	instance := newInstance(999, Standard, 1, 0, true, cleanDate)

	result, _ := applyHeuristic(instance)

	if hasBits(result.Reason, TooFewPlayersFresh) || hasBits(result.Reason, UnlikelyLowman) {
		t.Fatalf("reason = %b, an unregistered activity must not be lowman-flagged", result.Reason)
	}
}
