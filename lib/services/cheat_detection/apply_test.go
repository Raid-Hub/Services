package cheat_detection

import (
	"testing"
	"time"
)

func TestLegitimateClearIsNotFlagged(t *testing.T) {
	instance := newInstance(1, Standard, 6, 400, true, cleanDate)

	result, players := applyHeuristic(instance)

	if result.Probability > Threshold {
		t.Fatalf("instance probability = %v (%q), want <= %v", result.Probability, result.Explanation, Threshold)
	}
	for id, p := range players {
		if p.Probability > Threshold {
			t.Fatalf("player %d probability = %v (%q), want <= %v", id, p.Probability, p.Explanation, Threshold)
		}
	}
}

func TestFreshClearBelowMinimumPlayersIsFlagged(t *testing.T) {
	// Leviathan fresh requires 4 players. A 3-player fresh clear reaching 0.995 is what lets
	// BlacklistFlaggedInstances (>= 0.95) remove the clear from leaderboards.
	instance := newInstance(1, Standard, 3, 400, true, cleanDate)

	result, _ := applyHeuristic(instance)

	if result.Probability < 0.95 {
		t.Fatalf("probability = %v, want >= 0.95", result.Probability)
	}
	if !hasBits(result.Reason, LeviathanHeuristic.RaidBit|TooFewPlayersFresh) {
		t.Fatalf("reason = %b, missing Leviathan|TooFewPlayersFresh", result.Reason)
	}
}

func TestFreshClearAtMinimumPlayersIsNotFlaggedWhenChanceIsZero(t *testing.T) {
	instance := newInstance(1, Standard, 4, 400, true, cleanDate)

	result, _ := applyHeuristic(instance)

	if result.Probability > Threshold {
		t.Fatalf("probability = %v (%q), want <= %v", result.Probability, result.Explanation, Threshold)
	}
}

func TestFlawlessRaisesLowmanChanceAboveFlagThreshold(t *testing.T) {
	// Salvation's Edge 3-man fresh has a 0.03 base chance (under Threshold); flawless takes the
	// square root, 0.17. A change to the flawless adjustment would stop flagging flawless lowmans.
	plain := newInstance(14, Standard, 3, 600, true, cleanDate)
	flawless := newInstance(14, Standard, 3, 600, true, cleanDate)
	flawless.Flawless = ptr(true)

	plainResult, _ := applyHeuristic(plain)
	flawlessResult, _ := applyHeuristic(flawless)

	if plainResult.Probability > Threshold {
		t.Fatalf("non-flawless 3-man probability = %v, want <= %v", plainResult.Probability, Threshold)
	}
	if flawlessResult.Probability <= Threshold || !hasBits(flawlessResult.Reason, UnlikelyLowman) {
		t.Fatalf("flawless 3-man probability = %v reason = %b, want flagged UnlikelyLowman", flawlessResult.Probability, flawlessResult.Reason)
	}
}

func TestFastTwoPlayerCheckpointIsFlaggedButSlowOneIsNot(t *testing.T) {
	// Vault of Glass 2-man checkpoint has a 1:45 floor.
	fast := newInstance(9, Standard, 2, 100, false, cleanDate)
	fast.DurationSeconds = 60
	for i := range fast.Players {
		fast.Players[i].TimePlayedSeconds = 60
		fast.Players[i].Characters[0].TimePlayedSeconds = 60
	}
	slow := newInstance(9, Standard, 2, 100, false, cleanDate)

	fastResult, _ := applyHeuristic(fast)
	slowResult, _ := applyHeuristic(slow)

	if fastResult.Probability <= Threshold || !hasBits(fastResult.Reason, FastLowmanCheckpoint) {
		t.Fatalf("fast checkpoint probability = %v reason = %b, want flagged FastLowmanCheckpoint", fastResult.Probability, fastResult.Reason)
	}
	if hasBits(slowResult.Reason, FastLowmanCheckpoint) {
		t.Fatalf("slow checkpoint reason = %b, must not carry FastLowmanCheckpoint", slowResult.Reason)
	}
}

func TestSoloFreshMasterVoGIsPossibleOnlyFromFirstVerifiedClear(t *testing.T) {
	// Before 2025-10-07 a solo fresh Master VoG is treated as impossible (0.995); after it, 0.25.
	before := newInstance(9, Master, 1, 1500, true, time.Date(2025, time.October, 6, 12, 0, 0, 0, time.UTC))
	after := newInstance(9, Master, 1, 1500, true, time.Date(2025, time.October, 8, 12, 0, 0, 0, time.UTC))

	beforeResult, _ := applyHeuristic(before)
	afterResult, _ := applyHeuristic(after)

	if beforeResult.Probability < 0.99 || !hasBits(beforeResult.Reason, TooFewPlayersFresh) {
		t.Fatalf("pre-window solo probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", beforeResult.Probability, beforeResult.Reason)
	}
	if afterResult.Probability >= 0.99 || hasBits(afterResult.Reason, TooFewPlayersFresh) {
		t.Fatalf("post-window solo probability = %v reason = %b, want below the impossible tier", afterResult.Probability, afterResult.Reason)
	}
	if !hasBits(afterResult.Reason, UnlikelyLowman|Solo) {
		t.Fatalf("post-window solo reason = %b, want UnlikelyLowman|Solo", afterResult.Reason)
	}
}

func TestBubblePushOffWindowSkipsLowmanOnlyWhereTheGlitchApplied(t *testing.T) {
	inWindow := time.Date(2026, time.June, 20, 12, 0, 0, 0, time.UTC)
	afterPatch := time.Date(2026, time.June, 24, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		activity int
		version  int
		fresh    bool
		players  int
		date     time.Time
		flagged  bool
	}{
		{"desert perpetual fresh inside window is skipped", 15, Standard, true, 1, inWindow, false},
		{"desert perpetual fresh after the patch is flagged", 15, Standard, true, 1, afterPatch, true},
		{"vault of glass checkpoint inside window is skipped", 9, Standard, false, 1, inWindow, false},
		{"vault of glass fresh inside window is still flagged", 9, Standard, true, 1, inWindow, true},
		{"pantheon 2 insurrection prime inside window is skipped", 102, pantheonVersionInsurrectionPrimeRevolutionary, true, 1, inWindow, false},
		{"pantheon 2 calus inside window is still flagged", 102, pantheonVersionCalusResplendent, true, 1, inWindow, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			instance := newInstance(tt.activity, tt.version, tt.players, 1500, tt.fresh, tt.date)

			result, _ := applyHeuristic(instance)

			got := hasBits(result.Reason, TooFewPlayersFresh) || hasBits(result.Reason, TooFewPlayersCheckpoint) || hasBits(result.Reason, UnlikelyLowman)
			if got != tt.flagged {
				t.Fatalf("lowman flagged = %v (reason %b, probability %v), want %v", got, result.Reason, result.Probability, tt.flagged)
			}
		})
	}
}

func TestMorgethSurpassingNeverFlagsLowman(t *testing.T) {
	instance := newInstance(102, pantheonVersionMorgethSurpassing, 1, 1500, true, cleanDate)

	result, _ := applyHeuristic(instance)

	if hasBits(result.Reason, TooFewPlayersFresh) || hasBits(result.Reason, UnlikelyLowman) {
		t.Fatalf("reason = %b, finisher knock-off solo clears must not be lowman-flagged", result.Reason)
	}
}

func TestKnownProblemWindowsProduceNoFlags(t *testing.T) {
	tests := []struct {
		name string
		date time.Time
	}{
		{"craftening", crafteningStart.Add(time.Hour)},
		{"quickfang", quickfangStart.Add(time.Hour)},
		{"bow mod", bowModStart.Add(time.Hour)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			instance := newInstance(1, Standard, 3, 400, true, tt.date)

			result, players := applyHeuristic(instance)

			if result.Probability != 0 || len(players) != 0 {
				t.Fatalf("probability = %v players = %d, want an empty result inside the window", result.Probability, len(players))
			}
		})
	}

	outside := newInstance(1, Standard, 3, 400, true, crafteningEnd.Add(24*time.Hour))
	if result, _ := applyHeuristic(outside); result.Probability <= Threshold {
		t.Fatalf("clear a day after the window probability = %v, want flagged", result.Probability)
	}
}

func TestIncompleteLastWishAndKingsFallAreSkipped(t *testing.T) {
	for _, activity := range []int{4, 11} {
		instance := newInstance(activity, Standard, 6, 400, false, cleanDate)
		instance.Completed = false

		result, players := applyHeuristic(instance)

		if result.Probability != 0 || len(players) != 0 {
			t.Fatalf("activity %d: probability = %v players = %d, want an empty result", activity, result.Probability, len(players))
		}
	}

	other := newInstance(1, Standard, 6, 400, false, cleanDate)
	other.Completed = false
	if _, players := applyHeuristic(other); len(players) == 0 {
		t.Fatal("incomplete Leviathan must still be evaluated per player")
	}
}

func TestTimeDilationFlagsMeasuredTimeShorterThanPlayedTime(t *testing.T) {
	dilated := newInstance(1, Standard, 6, 400, false, cleanDate)
	for i := range dilated.Players {
		dilated.Players[i].TimePlayedSeconds = 300
		dilated.Players[i].Characters[0].TimePlayedSeconds = 300
	}
	sentinel := newInstance(1, Standard, 6, 400, false, cleanDate)
	for i := range sentinel.Players {
		sentinel.Players[i].TimePlayedSeconds = 300
		sentinel.Players[i].Characters[0].TimePlayedSeconds = 32767
	}

	dilatedResult, _ := applyHeuristic(dilated)
	sentinelResult, _ := applyHeuristic(sentinel)

	if !hasBits(dilatedResult.Reason, TimeDilation) {
		t.Fatalf("reason = %b, want TimeDilation when players were present for a fraction of the run", dilatedResult.Reason)
	}
	if hasBits(sentinelResult.Reason, TimeDilation) {
		t.Fatalf("reason = %b, the 32767 time-played sentinel must not be read as time dilation", sentinelResult.Reason)
	}
}

func TestInstanceLowmanFlagImplicatesCarriesButNotAPassenger(t *testing.T) {
	instance := newInstance(1, Standard, 3, 400, true, cleanDate)
	passenger := &instance.Players[2]
	passenger.TimePlayedSeconds = 20
	passenger.Characters[0].Kills = 0
	passenger.Characters[0].TimePlayedSeconds = 20

	_, players := applyHeuristic(instance)

	for _, id := range []int64{instance.Players[0].MembershipId, instance.Players[1].MembershipId} {
		p := players[id]
		if p.Probability <= Threshold || !hasBits(p.Reason, TooFewPlayersFresh) {
			t.Fatalf("carry %d probability = %v reason = %b, want flagged TooFewPlayersFresh", id, p.Probability, p.Reason)
		}
	}
	if p := players[passenger.MembershipId]; p.Probability > Threshold {
		t.Fatalf("passenger probability = %v (%q), want <= %v", p.Probability, p.Explanation, Threshold)
	}
}

func TestOneCheaterFlagsThePlayerButTwoFlagTheInstance(t *testing.T) {
	build := func(cheaters int) *Instance {
		instance := newInstance(1, Standard, 6, 400, false, cleanDate)
		for i := 0; i < cheaters; i++ {
			p := &instance.Players[i]
			p.TimePlayedSeconds = 600
			c := &p.Characters[0]
			c.Kills, c.GrenadeKills, c.TimePlayedSeconds = 3000, 2000, 600
		}
		return instance
	}

	oneInstance, onePlayers := applyHeuristic(build(1))
	twoInstance, twoPlayers := applyHeuristic(build(2))

	if p := onePlayers[1000]; p.Probability <= Threshold || !hasBits(p.Reason, PlayerTotalKills|PlayerGrenadeKills) {
		t.Fatalf("lone cheater probability = %v reason = %b, want flagged for kills and grenades", p.Probability, p.Reason)
	}
	if oneInstance.Probability > Threshold || hasBits(oneInstance.Reason, TwoPlusCheaters) {
		t.Fatalf("one cheater flagged the whole instance: probability = %v reason = %b", oneInstance.Probability, oneInstance.Reason)
	}
	if twoInstance.Probability <= Threshold || !hasBits(twoInstance.Reason, TwoPlusCheaters) {
		t.Fatalf("two cheaters: probability = %v reason = %b, want instance flagged TwoPlusCheaters", twoInstance.Probability, twoInstance.Reason)
	}
	if twoPlayers[1005].Probability > Threshold {
		t.Fatalf("bystander probability = %v, want <= %v", twoPlayers[1005].Probability, Threshold)
	}
}

func TestSoloResultIsMergedOntoTheOnlyPlayer(t *testing.T) {
	instance := newInstance(9, Master, 1, 1500, true, time.Date(2025, time.October, 6, 12, 0, 0, 0, time.UTC))

	result, players := applyHeuristic(instance)

	p, ok := players[instance.Players[0].MembershipId]
	if !ok || len(players) != 1 {
		t.Fatalf("players = %v, want exactly the solo player", players)
	}
	if p.Probability != result.Probability || !hasBits(p.Reason, Solo) || !hasBits(result.Reason, Solo) {
		t.Fatalf("player %v / instance %v disagree for a solo clear", p, result)
	}
}

var (
	beforePatch970 = time.Date(2026, time.June, 8, 12, 0, 0, 0, time.UTC)
	afterPatch970  = time.Date(2026, time.June, 10, 12, 0, 0, 0, time.UTC)
)

func TestSoloMasterSalvationsEdgeCheckpointIsPossibleOnlyFromPatch970(t *testing.T) {
	before, _ := applyHeuristic(newInstance(14, Master, 1, 100, false, beforePatch970))
	after, _ := applyHeuristic(newInstance(14, Master, 1, 100, false, afterPatch970))

	if before.Probability < 0.99 || !hasBits(before.Reason, TooFewPlayersCheckpoint) {
		t.Fatalf("pre-patch solo Master checkpoint probability = %v reason = %b, want >= 0.99 with TooFewPlayersCheckpoint", before.Probability, before.Reason)
	}
	if after.Probability >= 0.99 || hasBits(after.Reason, TooFewPlayersCheckpoint) {
		t.Fatalf("post-patch solo Master checkpoint probability = %v reason = %b, want below the impossible tier", after.Probability, after.Reason)
	}
}

func TestMasterSalvationsEdgeCheckpointFloorIsOneMinute(t *testing.T) {
	ninetySeconds, _ := applyHeuristic(withDuration(newInstance(14, Master, 1, 100, false, afterPatch970), 90))
	thirtySeconds, _ := applyHeuristic(withDuration(newInstance(14, Master, 1, 100, false, afterPatch970), 30))

	if hasBits(ninetySeconds.Reason, FastLowmanCheckpoint) {
		t.Fatalf("90 second solo reason = %b, must not carry FastLowmanCheckpoint", ninetySeconds.Reason)
	}
	if !hasBits(thirtySeconds.Reason, FastLowmanCheckpoint) {
		t.Fatalf("30 second solo reason = %b, want FastLowmanCheckpoint", thirtySeconds.Reason)
	}
}

func TestDuoFreshSalvationsEdgeIsPossibleOnlyFromPatch970(t *testing.T) {
	before, _ := applyHeuristic(newInstance(14, Standard, 2, 1500, true, beforePatch970))
	after, _ := applyHeuristic(newInstance(14, Standard, 2, 1500, true, afterPatch970))

	if before.Probability < 0.99 || !hasBits(before.Reason, TooFewPlayersFresh) {
		t.Fatalf("pre-patch duo fresh probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", before.Probability, before.Reason)
	}
	if after.Probability >= 0.99 || hasBits(after.Reason, TooFewPlayersFresh) {
		t.Fatalf("post-patch duo fresh probability = %v reason = %b, want below the impossible tier", after.Probability, after.Reason)
	}
}

func TestSoloFreshSalvationsEdgeStaysImpossible(t *testing.T) {
	result, _ := applyHeuristic(newInstance(14, Master, 1, 1500, true, afterPatch970))

	if result.Probability < 0.99 || !hasBits(result.Reason, TooFewPlayersFresh) {
		t.Fatalf("solo fresh probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", result.Probability, result.Reason)
	}
}

func TestSoloFreshVaultOfGlassIsImpossibleFromPatch970(t *testing.T) {
	for _, version := range []int{Standard, Master} {
		before, _ := applyHeuristic(newInstance(9, version, 1, 1500, true, beforePatch970))
		after, _ := applyHeuristic(newInstance(9, version, 1, 1500, true, afterPatch970))

		if before.Probability >= 0.99 || hasBits(before.Reason, TooFewPlayersFresh) {
			t.Fatalf("version %d pre-patch solo fresh probability = %v reason = %b, want below the impossible tier", version, before.Probability, before.Reason)
		}
		if after.Probability < 0.99 || !hasBits(after.Reason, TooFewPlayersFresh) {
			t.Fatalf("version %d post-patch solo fresh probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", version, after.Probability, after.Reason)
		}
	}
}

func TestDuoFreshGardenOfSalvationIsPossibleOnlyFromFirstEncounterClip(t *testing.T) {
	before, _ := applyHeuristic(newInstance(7, Standard, 2, 1500, true, duoGardenOfSalvationFirstEncounter.Add(-time.Hour)))
	after, _ := applyHeuristic(newInstance(7, Standard, 2, 1500, true, duoGardenOfSalvationFirstEncounter.Add(time.Hour)))

	if before.Probability < 0.99 || !hasBits(before.Reason, TooFewPlayersFresh) {
		t.Fatalf("duo fresh before the first clip probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", before.Probability, before.Reason)
	}
	if after.Probability >= 0.99 || hasBits(after.Reason, TooFewPlayersFresh) {
		t.Fatalf("duo fresh after the first clip probability = %v reason = %b, want below the impossible tier", after.Probability, after.Reason)
	}
}

func TestFarmedFreshDesertPerpetualClearWithNoKillsFlagsEveryFinisher(t *testing.T) {
	instance := withDuration(newInstance(15, Standard, 6, 0, true, cleanDate), 175)
	instance.Players[5].Finished = false

	_, players := applyHeuristic(instance)

	for _, p := range instance.Players[:5] {
		if got := players[p.MembershipId]; got.Probability <= Threshold || !hasBits(got.Reason, TotalInstanceKills) {
			t.Fatalf("finisher %d probability = %v reason = %b, want flagged TotalInstanceKills", p.MembershipId, got.Probability, got.Reason)
		}
	}
	if got := players[instance.Players[5].MembershipId]; got.Probability > players[instance.Players[0].MembershipId].Probability/2 {
		t.Fatalf("player who did not finish probability = %v, want well below a finisher", got.Probability)
	}
}

func TestFreshDesertPerpetualClearWithOrdinaryKillsIsNotFlaggedForAPlayerWhoDidNotFight(t *testing.T) {
	instance := newInstance(15, Standard, 6, 120, true, cleanDate)
	idle := &instance.Players[5]
	idle.Characters[0].Kills = 0

	_, players := applyHeuristic(instance)

	if got := players[idle.MembershipId]; got.Probability > Threshold {
		t.Fatalf("idle player probability = %v (%q), want <= %v", got.Probability, got.Explanation, Threshold)
	}
}

func TestCheckpointCompletionWithAFewKillsDoesNotFlagPlayersForKills(t *testing.T) {
	instance := withDuration(newInstance(9, Standard, 3, 0, false, cleanDate), 100)

	_, players := applyHeuristic(instance)

	for id, p := range players {
		if hasBits(p.Reason, TotalInstanceKills) {
			t.Fatalf("player %d reason = %b (%q), want no TotalInstanceKills for a short checkpoint completion", id, p.Reason, p.Explanation)
		}
	}
}

func TestPantheonClearWithNoKillsIsNotFlagged(t *testing.T) {
	instance := withDuration(newInstance(102, Standard, 6, 0, true, cleanDate), 150)

	result, players := applyHeuristic(instance)

	if hasBits(result.Reason, TotalInstanceKills) {
		t.Fatalf("instance reason = %b, want no TotalInstanceKills for an activity with no kill floor", result.Reason)
	}
	for id, p := range players {
		if hasBits(p.Reason, TotalInstanceKills) {
			t.Fatalf("player %d reason = %b, want no TotalInstanceKills", id, p.Reason)
		}
	}
}

func TestSoloKingsFallCheckpointIsNotImpossibleOnceGlitchLowmanStarted(t *testing.T) {
	before, _ := applyHeuristic(newInstance(11, Standard, 1, 400, false, beforePatch970))
	after, _ := applyHeuristic(withDuration(newInstance(11, Standard, 1, 400, false, afterPatch970), 700))

	if before.Probability < 0.99 || !hasBits(before.Reason, TooFewPlayersCheckpoint) {
		t.Fatalf("pre-reset solo checkpoint probability = %v reason = %b, want >= 0.99 with TooFewPlayersCheckpoint", before.Probability, before.Reason)
	}
	if hasBits(after.Reason, TooFewPlayersCheckpoint) || after.Probability > Threshold {
		t.Fatalf("post-reset solo checkpoint probability = %v reason = %b (%q), want unflagged", after.Probability, after.Reason, after.Explanation)
	}
}

func TestSoloDeepStoneCheckpointUnderFifteenMinutesIsNotFlaggedAfterTheReset(t *testing.T) {
	result, players := applyHeuristic(withDuration(newInstance(8, Standard, 1, 400, false, afterPatch970), 420))

	if result.Probability > Threshold {
		t.Fatalf("instance probability = %v (%q), want <= %v", result.Probability, result.Explanation, Threshold)
	}
	for id, p := range players {
		if p.Probability > Threshold {
			t.Fatalf("player %d probability = %v (%q), want <= %v", id, p.Probability, p.Explanation, Threshold)
		}
	}
}

func TestDuoCheckpointUnderTwentySecondsIsStillFlaggedAfterTheReset(t *testing.T) {
	result, _ := applyHeuristic(withDuration(newInstance(9, Standard, 2, 400, false, afterPatch970), 10))

	if !hasBits(result.Reason, FastLowmanCheckpoint) || result.Probability <= Threshold {
		t.Fatalf("10 second duo checkpoint probability = %v reason = %b, want flagged FastLowmanCheckpoint", result.Probability, result.Reason)
	}
}

func TestSoloFreshKingsFallStaysImpossibleAfterTheReset(t *testing.T) {
	result, _ := applyHeuristic(newInstance(11, Standard, 1, 1500, true, afterPatch970))

	if result.Probability < 0.99 || !hasBits(result.Reason, TooFewPlayersFresh) {
		t.Fatalf("solo fresh probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", result.Probability, result.Reason)
	}
}

func TestSoloFreshVaultOfGlassIsPossibleAgainFromTheGlitchEra(t *testing.T) {
	between, _ := applyHeuristic(newInstance(9, Master, 1, 1500, true, soloFreshVaultOfGlassGlitchEra.Add(-48*time.Hour)))
	after, _ := applyHeuristic(newInstance(9, Master, 1, 1500, true, soloFreshVaultOfGlassGlitchEra.Add(48*time.Hour)))

	if between.Probability < 0.99 || !hasBits(between.Reason, TooFewPlayersFresh) {
		t.Fatalf("solo fresh before the glitch era probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", between.Probability, between.Reason)
	}
	if after.Probability >= 0.99 || hasBits(after.Reason, TooFewPlayersFresh) {
		t.Fatalf("solo fresh in the glitch era probability = %v reason = %b, want below the impossible tier", after.Probability, after.Reason)
	}
}

func TestKnownStrategyWindowDoesNotFlagALowKillDesertPerpetualClear(t *testing.T) {
	inside := bubblePushOffGlitchStart.Add(5 * 24 * time.Hour)
	outside := bubblePushOffGlitchEnd.Add(5 * 24 * time.Hour)
	build := func(at time.Time) *Instance {
		instance := withDuration(newInstance(15, Standard, 1, 5, true, at), 650)
		return instance
	}

	inWindow, _ := applyHeuristic(build(inside))
	afterWindow, _ := applyHeuristic(build(outside))

	if hasBits(inWindow.Reason, TotalInstanceKills) {
		t.Fatalf("clear inside the bubble push-off window reason = %b (%q), want no TotalInstanceKills", inWindow.Reason, inWindow.Explanation)
	}
	if !hasBits(afterWindow.Reason, TotalInstanceKills) {
		t.Fatalf("same clear after the window reason = %b, want TotalInstanceKills", afterWindow.Reason)
	}
}

func TestSoloCheckpointWithFewKillsIsNotFlaggedForKillsAfterTheReset(t *testing.T) {
	build := func(at time.Time, players int) *Instance {
		return withDuration(newInstance(9, Standard, players, 3, false, at), 600)
	}

	afterSolo, _ := applyHeuristic(build(afterPatch970, 1))
	beforeSolo, _ := applyHeuristic(build(beforePatch970, 1))
	afterFullTeam, _ := applyHeuristic(build(afterPatch970, 6))

	if hasBits(afterSolo.Reason, TotalInstanceKills) {
		t.Fatalf("solo after reset reason = %b, want no TotalInstanceKills", afterSolo.Reason)
	}
	if !hasBits(beforeSolo.Reason, TotalInstanceKills) {
		t.Fatalf("solo before reset reason = %b, want TotalInstanceKills", beforeSolo.Reason)
	}
	if !hasBits(afterFullTeam.Reason, TotalInstanceKills) {
		t.Fatalf("full team after reset reason = %b, want TotalInstanceKills kept for a full team", afterFullTeam.Reason)
	}
}

func TestSoloFreshLastWishQueenswalkClearIsNotFlaggedAfterTheReset(t *testing.T) {
	build := func(at time.Time) *Instance {
		return withDuration(newInstance(4, Standard, 1, 20, true, at), 300)
	}

	afterReset, players := applyHeuristic(build(afterPatch970))
	beforeReset, _ := applyHeuristic(build(beforePatch970))

	if afterReset.Probability > Threshold {
		t.Fatalf("solo fresh Last Wish after reset probability = %v (%q), want <= %v", afterReset.Probability, afterReset.Explanation, Threshold)
	}
	for id, p := range players {
		if p.Probability > Threshold {
			t.Fatalf("player %d probability = %v (%q), want <= %v", id, p.Probability, p.Explanation, Threshold)
		}
	}
	if beforeReset.Probability <= Threshold {
		t.Fatalf("same clear before the reset probability = %v, want flagged", beforeReset.Probability)
	}
}

func TestKnownStrategyWindowStillFlagsAFullTeamClearWithNoKills(t *testing.T) {
	inside := bubblePushOffGlitchStart.Add(5 * 24 * time.Hour)

	result, _ := applyHeuristic(withDuration(newInstance(15, Standard, 6, 0, true, inside), 175))

	if !hasBits(result.Reason, TotalInstanceKills) {
		t.Fatalf("full team zero kill clear inside the window reason = %b, want TotalInstanceKills", result.Reason)
	}
}

func TestTrioFreshInsurrectionPrimeIsNotFlagged(t *testing.T) {
	// Trio fresh Insurrection Prime (version 134) is legitimate, flawless or not. The world's
	// first trio flawless was published 2026-07-22; there is no date cutoff on this allowance.
	completed := time.Date(2026, time.July, 22, 12, 0, 0, 0, time.UTC)
	flawless := withDuration(newInstance(102, pantheonVersionInsurrectionPrimeRevolutionary, 3, 1500, true, completed), 70*60)
	flawless.Flawless = ptr(true)
	plain := withDuration(newInstance(102, pantheonVersionInsurrectionPrimeRevolutionary, 3, 1500, true, completed), 70*60)

	flawlessResult, flawlessPlayers := applyHeuristic(flawless)
	plainResult, plainPlayers := applyHeuristic(plain)

	if flawlessResult.Probability > Threshold || hasBits(flawlessResult.Reason, TooFewPlayersFresh) || hasBits(flawlessResult.Reason, UnlikelyLowman) {
		t.Fatalf("trio fresh flawless probability = %v reason = %b (%q), want unflagged", flawlessResult.Probability, flawlessResult.Reason, flawlessResult.Explanation)
	}
	for id, p := range flawlessPlayers {
		if p.Probability > Threshold {
			t.Fatalf("trio fresh flawless player %d probability = %v (%q), want <= %v", id, p.Probability, p.Explanation, Threshold)
		}
	}
	if plainResult.Probability > Threshold || hasBits(plainResult.Reason, TooFewPlayersFresh) || hasBits(plainResult.Reason, UnlikelyLowman) {
		t.Fatalf("trio fresh probability = %v reason = %b (%q), want unflagged", plainResult.Probability, plainResult.Reason, plainResult.Explanation)
	}
	for id, p := range plainPlayers {
		if p.Probability > Threshold {
			t.Fatalf("trio fresh player %d probability = %v (%q), want <= %v", id, p.Probability, p.Explanation, Threshold)
		}
	}
}

func TestDuoAndSoloFreshInsurrectionPrimeStayImpossible(t *testing.T) {
	completed := time.Date(2026, time.July, 22, 12, 0, 0, 0, time.UTC)
	duo, _ := applyHeuristic(withDuration(newInstance(102, pantheonVersionInsurrectionPrimeRevolutionary, 2, 1500, true, completed), 70*60))
	solo, _ := applyHeuristic(withDuration(newInstance(102, pantheonVersionInsurrectionPrimeRevolutionary, 1, 1500, true, completed), 70*60))

	if duo.Probability < 0.99 || !hasBits(duo.Reason, TooFewPlayersFresh) {
		t.Fatalf("duo fresh probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", duo.Probability, duo.Reason)
	}
	if solo.Probability < 0.99 || !hasBits(solo.Reason, TooFewPlayersFresh) {
		t.Fatalf("solo fresh probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", solo.Probability, solo.Reason)
	}

	fourPlayer, _ := applyHeuristic(withDuration(newInstance(102, pantheonVersionInsurrectionPrimeRevolutionary, 4, 1500, true, completed), 70*60))
	if fourPlayer.Probability <= Threshold || !hasBits(fourPlayer.Reason, UnlikelyLowman) {
		t.Fatalf("4-player fresh probability = %v reason = %b, want UnlikelyLowman from the kept 4-player entry", fourPlayer.Probability, fourPlayer.Reason)
	}
}

func TestTrioFreshInsurrectionPrimeUnderFifteenMinutesIsCaughtByDuration(t *testing.T) {
	completed := time.Date(2026, time.July, 22, 12, 0, 0, 0, time.UTC)
	instance := withDuration(newInstance(102, pantheonVersionInsurrectionPrimeRevolutionary, 3, 1500, true, completed), 10*60)

	result, _ := applyHeuristic(instance)

	if result.Probability <= Threshold || !hasBits(result.Reason, TooFast) {
		t.Fatalf("10 minute trio fresh probability = %v reason = %b, want TooFast from the 15 minute duration floor", result.Probability, result.Reason)
	}
	if hasBits(result.Reason, TooFewPlayersFresh) || hasBits(result.Reason, UnlikelyLowman) {
		t.Fatalf("10 minute trio fresh reason = %b, duration check must catch this without a lowman flag", result.Reason)
	}
}

func TestCalusResplendentAndMorgethLowmanRulesAreUnchanged(t *testing.T) {
	calusSolo, _ := applyHeuristic(newInstance(102, pantheonVersionCalusResplendent, 1, 1500, true, cleanDate))
	calusDuo, _ := applyHeuristic(newInstance(102, pantheonVersionCalusResplendent, 2, 1500, true, cleanDate))
	calusTrio, _ := applyHeuristic(newInstance(102, pantheonVersionCalusResplendent, 3, 1500, true, cleanDate))
	morgethSolo, _ := applyHeuristic(newInstance(102, pantheonVersionMorgethSurpassing, 1, 1500, true, cleanDate))

	if calusSolo.Probability < 0.99 || !hasBits(calusSolo.Reason, TooFewPlayersFresh) {
		t.Fatalf("Calus solo fresh probability = %v reason = %b, want >= 0.99 with TooFewPlayersFresh", calusSolo.Probability, calusSolo.Reason)
	}
	if calusDuo.Probability <= Threshold || !hasBits(calusDuo.Reason, UnlikelyLowman) {
		t.Fatalf("Calus duo fresh probability = %v reason = %b, want UnlikelyLowman", calusDuo.Probability, calusDuo.Reason)
	}
	if calusTrio.Probability <= Threshold || !hasBits(calusTrio.Reason, UnlikelyLowman) {
		t.Fatalf("Calus trio fresh probability = %v reason = %b, want UnlikelyLowman", calusTrio.Probability, calusTrio.Reason)
	}
	if hasBits(morgethSolo.Reason, TooFewPlayersFresh) || hasBits(morgethSolo.Reason, UnlikelyLowman) {
		t.Fatalf("Morgeth solo fresh reason = %b, finisher knock-off must not be lowman-flagged", morgethSolo.Reason)
	}
}

func TestSoloPantheon2CheckpointIsNotImpossibleAfterTheReset(t *testing.T) {
	before, _ := applyHeuristic(withDuration(newInstance(102, pantheonVersionCalusResplendent, 1, 80, false, beforePatch970), 200))
	after, _ := applyHeuristic(withDuration(newInstance(102, pantheonVersionCalusResplendent, 1, 80, false, afterPatch970), 200))

	if before.Probability < 0.99 || !hasBits(before.Reason, TooFewPlayersCheckpoint) {
		t.Fatalf("solo Pantheon 2 checkpoint before the reset probability = %v reason = %b, want >= 0.99 with TooFewPlayersCheckpoint", before.Probability, before.Reason)
	}
	if hasBits(after.Reason, TooFewPlayersCheckpoint) || after.Probability > Threshold {
		t.Fatalf("solo Pantheon 2 checkpoint after the reset probability = %v reason = %b (%q), want unflagged", after.Probability, after.Reason, after.Explanation)
	}
}
