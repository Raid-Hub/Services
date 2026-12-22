package cheat_detection

import "testing"

func TestPantheonOutlierFloorAddsOnlyTimingFeats(t *testing.T) {
	tests := []struct {
		name    string
		version int
		skulls  []int64
		want    int
	}{
		{"calus floor without feats", pantheonVersionCalusResplendent, nil, 7 * 60},
		{"empty feat slot adds nothing", pantheonVersionCalusResplendent, []int64{pantheonEmptyFeatSkullHash}, 7 * 60},
		{"battalions adds one minute", pantheonVersionCalusResplendent, []int64{pantheonBattalionsSkullHash}, 8 * 60},
		{"battalions and cutthroat add three minutes", pantheonVersionCalusResplendent, []int64{pantheonBattalionsSkullHash, pantheonCutthroatSkullHash}, 10 * 60},
		{"an unrelated feat adds nothing", pantheonVersionCalusResplendent, []int64{12345}, 7 * 60},
		{"insurrection prime floor", pantheonVersionInsurrectionPrimeRevolutionary, nil, 15 * 60},
		{"morgeth has no floor", pantheonVersionMorgethSurpassing, []int64{pantheonCutthroatSkullHash}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pantheonOutlierFloorSeconds(tt.version, tt.skulls); got != tt.want {
				t.Fatalf("floor = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestPantheonDurationCheckHonoursFeatAdjustedFloor(t *testing.T) {
	// 7:30 is legitimate without timing feats (floor 7:00) and implausible with Battalions
	// and Cutthroat (floor 10:00); a regression would flag every feat run or none.
	build := func(skulls []int64) *Instance {
		instance := newInstance(102, pantheonVersionCalusResplendent, 3, 100, true, cleanDate)
		instance.DurationSeconds = 7*60 + 30
		instance.SkullHashes = skulls
		return instance
	}

	plain, _ := pantheonDurationCheck(build(nil))
	featured, explanation := pantheonDurationCheck(build([]int64{pantheonBattalionsSkullHash, pantheonCutthroatSkullHash}))

	if plain != 0 {
		t.Fatalf("7:30 without feats probability = %v, want 0", plain)
	}
	if featured <= Threshold || explanation == "" {
		t.Fatalf("7:30 with timing feats probability = %v explanation = %q, want flagged", featured, explanation)
	}
}

func TestPantheonDurationCheckIgnoresCheckpointAndIncompleteRuns(t *testing.T) {
	checkpoint := newInstance(102, pantheonVersionCalusResplendent, 3, 100, false, cleanDate)
	checkpoint.DurationSeconds = 60
	incomplete := newInstance(102, pantheonVersionCalusResplendent, 3, 100, true, cleanDate)
	incomplete.DurationSeconds = 60
	incomplete.Completed = false

	for name, instance := range map[string]*Instance{"checkpoint": checkpoint, "incomplete": incomplete} {
		if prb, _ := pantheonDurationCheck(instance); prb != 0 {
			t.Fatalf("%s probability = %v, want 0", name, prb)
		}
	}
}

func TestPantheonTooFastSurfacesAsTooFastReason(t *testing.T) {
	instance := newInstance(102, pantheonVersionCalusResplendent, 4, 100, true, cleanDate)
	instance.DurationSeconds = 5 * 60
	for i := range instance.Players {
		instance.Players[i].TimePlayedSeconds = 5 * 60
		instance.Players[i].Characters[0].TimePlayedSeconds = 5 * 60
	}

	result, _ := applyHeuristic(instance)

	if result.Probability <= Threshold || !hasBits(result.Reason, TooFast) {
		t.Fatalf("probability = %v reason = %b, want TooFast for a 5:00 Calus clear", result.Probability, result.Reason)
	}
}

func TestMergePantheonDurationCheckLeavesOtherActivitiesAlone(t *testing.T) {
	instance := newInstance(1, Standard, 3, 100, true, cleanDate)
	instance.DurationSeconds = 60

	prb, explanation := mergePantheonDurationCheck(LeviathanHeuristic, instance, 0.3, "existing")

	if prb != 0.3 || explanation != "existing" {
		t.Fatalf("got (%v, %q), want the inputs unchanged for a non-Pantheon-2 heuristic", prb, explanation)
	}
}
