package cheat_detection

import (
	"raidhub/lib/database/postgres"
	"raidhub/lib/utils/logging"
)

// Logger is declared in database_layer.go

const (
	CheatCheckVersion = "beta-2.4.0"
	Threshold         = 0.05
	PlayerThreshold   = 0.02
)

// This function should be idempotent such that it can be run multiple times without causing issues.
// Returns
// `instanceResult` which is the result of the instance check
// `flaggedPlayers` which is a list of players that were flagged
func CheckForCheats(instanceId int64) (*Instance, ResultTuple, []ResultTuple, bool, error) {
	instance, instanceResult, playerResults, err := EvaluateInstance(instanceId)
	if err != nil {
		logger.Warn(CHEAT_CHECK_ERROR, err, map[string]any{
			logging.INSTANCE_ID: instanceId,
			logging.OPERATION:   "get_instance",
		})
		return nil, ResultTuple{}, nil, false, err
	}

	isSolo := len(playerResults) == 1

	if instanceResult.Probability <= Threshold && len(playerResults) == 0 {
		return instance, instanceResult, nil, isSolo, nil
	}

	tx, err := postgres.DB.Begin()
	if err != nil {
		return instance, instanceResult, nil, isSolo, err
	}

	defer tx.Rollback()

	if instanceResult.Probability > Threshold {
		err = flagInstance(FlagInstance{
			InstanceId:        instance.InstanceId,
			CheatCheckVersion: CheatCheckVersion,
			CheatCheckBitmask: instanceResult.Reason,
			CheatProbability:  instanceResult.Probability,
			Explanation:       instanceResult.Explanation,
		}, tx)

		if err != nil {
			return instance, instanceResult, nil, isSolo, err
		}
	}

	flaggedPlayers := make([]ResultTuple, 0)
	for membershipId, result := range playerResults {
		if result.Probability > Threshold {
			err = flagPlayerInstance(FlagInstancePlayer{
				InstanceId:        instance.InstanceId,
				MembershipId:      membershipId,
				CheatCheckVersion: CheatCheckVersion,
				CheatCheckBitmask: result.Reason,
				CheatProbability:  result.Probability,
				Explanation:       result.Explanation,
			}, tx)
			if err != nil {
				return instance, instanceResult, flaggedPlayers, isSolo, err
			}
			flaggedPlayers = append(flaggedPlayers, result)
		}
	}

	err = tx.Commit()
	if err != nil {
		return instance, instanceResult, flaggedPlayers, isSolo, err
	}

	return instance, instanceResult, flaggedPlayers, isSolo, nil
}

// EvaluateInstance runs the activity heuristic over an instance and returns the result without writing anything.
func EvaluateInstance(instanceId int64) (*Instance, ResultTuple, map[int64]ResultTuple, error) {
	instance, err := getInstance(instanceId)
	if err != nil {
		return nil, ResultTuple{}, nil, err
	}

	instanceResult, playerResults := getActivityHeuristic(instance).apply(instance)
	return instance, instanceResult, playerResults, nil
}

// FlagsAnything reports whether CheckForCheats would write a flag for these results.
func FlagsAnything(instanceResult ResultTuple, playerResults map[int64]ResultTuple) bool {
	if instanceResult.Probability > Threshold {
		return true
	}
	for _, result := range playerResults {
		if result.Probability > Threshold {
			return true
		}
	}
	return false
}

func getActivityHeuristic(instance *Instance) *ActivityHeuristic {
	switch instance.Activity {
	case 1:
		return &LeviathanHeuristic
	case 2:
		return &EaterOfWorldsHeuristic
	case 3:
		return &SpireOfStarsHeuristic
	case 4:
		return &LastWishHeuristic
	case 5:
		return &ScourgeOfThePastHeuristic
	case 6:
		return &CrownOfSorrowHeuristic
	case 7:
		return &GardenOfSalvationHeuristic
	case 8:
		return &DeepStoneCryptHeuristic
	case 9:
		return &VaultOfGlassHeuristic
	case 10:
		return &VowOfTheDiscipleHeuristic
	case 11:
		return &KingsFallHeuristic
	case 12:
		return &RootOfNightmaresHeuristic
	case 13:
		return &CrotasEndHeuristic
	case 101:
		return &PantheonHeuristic
	case 14:
		return &SalvationsEdgeHeuristic
	case 15:
		return &DesertPerpetualHeuristic
	case 16:
		return &EpicDesertPerpetualHeuristic
	case 102:
		return &Pantheon2Heuristic
	default:
		return &ActivityHeuristic{
			RaidName:       "Unknown Raid",
			CheckpointName: "Unknown Checkpoint",
		}
	}
}
