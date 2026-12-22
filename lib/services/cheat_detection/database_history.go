package cheat_detection

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/lib/pq"
)

type CheatLevelChangeSource string

const (
	SourceAutomaticDetection CheatLevelChangeSource = "automatic_detection"
	SourceClearFlags         CheatLevelChangeSource = "clear_flags"
	SourceClearPlayer        CheatLevelChangeSource = "clear_player"
)

// CheatLevelChange describes why player cheat levels are being moved to NewLevel. Evidence is stored verbatim as JSON.
type CheatLevelChange struct {
	NewLevel int
	Source   CheatLevelChangeSource
	Reason   string
	Evidence map[string]any
}

// A level change and its history row are one statement, so the row records the level that was actually replaced
// and no change can commit without one.
const cheatLevelChangeQuery = `
	WITH old AS (
		SELECT membership_id, cheat_level
		FROM player
		WHERE membership_id = ANY($1) AND cheat_level %s $2
		FOR UPDATE
	), upd AS (
		UPDATE player p SET cheat_level = $2
		FROM old
		WHERE p.membership_id = old.membership_id
		RETURNING p.membership_id
	)
	INSERT INTO "audit"."cheat_level_history" ("membership_id", "previous_level", "new_level", "source", "reason", "evidence")
	SELECT old.membership_id, old.cheat_level, $2, $3, $4, $5::jsonb
	FROM old JOIN upd USING (membership_id)`

// RaiseCheatLevel lifts players below change.NewLevel up to it and records one history row per player actually raised.
func RaiseCheatLevel(tx *sql.Tx, membershipIds []int64, change CheatLevelChange) (int64, error) {
	return applyCheatLevelChange(tx, membershipIds, change, "<")
}

// LowerCheatLevel drops players above change.NewLevel down to it and records one history row per player actually lowered.
func LowerCheatLevel(tx *sql.Tx, membershipIds []int64, change CheatLevelChange) (int64, error) {
	return applyCheatLevelChange(tx, membershipIds, change, ">")
}

func applyCheatLevelChange(tx *sql.Tx, membershipIds []int64, change CheatLevelChange, comparison string) (int64, error) {
	evidence, err := json.Marshal(change.Evidence)
	if err != nil {
		return 0, fmt.Errorf("error encoding cheat level evidence: %w", err)
	}
	if change.Evidence == nil {
		evidence = []byte("{}")
	}
	result, err := tx.Exec(fmt.Sprintf(cheatLevelChangeQuery, comparison), pq.Array(membershipIds), change.NewLevel, string(change.Source), change.Reason, string(evidence))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
