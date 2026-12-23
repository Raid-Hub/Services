package cheat_detection

import "time"

func ptr[T any](v T) *T { return &v }

func hasBits(reason, bits uint64) bool { return reason&bits == bits }

// newInstance builds a completed instance that no heuristic should flag: long duration, plenty of
// kills spread evenly, every player present for the whole run.
func newInstance(activity, version, playerCount, killsPerPlayer int, fresh bool, completed time.Time) *Instance {
	const duration = 3600
	instance := &Instance{
		InstanceId:       1,
		Activity:         activity,
		Version:          version,
		Completed:        true,
		Fresh:            ptr(fresh),
		PlayerCount:      playerCount,
		DateCompleted:    completed,
		DateStarted:      completed.Add(-duration * time.Second),
		DaysAfterRelease: 600,
		DurationSeconds:  duration,
	}
	for i := 0; i < playerCount; i++ {
		instance.Players = append(instance.Players, Player{
			MembershipId:      int64(1000 + i),
			Finished:          true,
			TimePlayedSeconds: duration,
			Characters: []Character{{
				CharacterId:       int64(i + 1),
				Completed:         true,
				Kills:             killsPerPlayer,
				TimePlayedSeconds: duration,
			}},
		})
	}
	return instance
}

func applyHeuristic(instance *Instance) (ResultTuple, map[int64]ResultTuple) {
	return getActivityHeuristic(instance).apply(instance)
}

var (
	cleanDate = time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC)
)

func withDuration(instance *Instance, seconds int) *Instance {
	instance.DurationSeconds = seconds
	instance.DateStarted = instance.DateCompleted.Add(-time.Duration(seconds) * time.Second)
	for i := range instance.Players {
		instance.Players[i].TimePlayedSeconds = seconds
		for c := range instance.Players[i].Characters {
			instance.Players[i].Characters[c].TimePlayedSeconds = seconds
		}
	}
	return instance
}
