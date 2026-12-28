package cheat_detection

import "fmt"

// NewlyFlaggedAtTeamSize reports whether a check would flag the run at this team size but does not at
// its stored one, and why. It writes nothing.
func NewlyFlaggedAtTeamSize(instanceId int64, size int) (bool, string, error) {
	instance, err := getInstance(instanceId)
	if err != nil {
		return false, "", fmt.Errorf("loading instance %d: %w", instanceId, err)
	}
	flagged, why := newlyFlagged(getActivityHeuristic(instance), *instance, size)
	return flagged, why, nil
}

func newlyFlagged(h *ActivityHeuristic, instance Instance, size int) (bool, string) {
	if FlagsAnything(h.apply(&instance)) {
		return false, ""
	}

	instance.PlayerCount = size
	instanceResult, playerResults := h.apply(&instance)
	if instanceResult.Probability > Threshold {
		return true, instanceResult.Explanation
	}
	for _, result := range playerResults {
		if result.Probability > Threshold {
			return true, result.Explanation
		}
	}
	return false, ""
}
