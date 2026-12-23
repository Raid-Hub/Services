package cheat_detection

import (
	"context"
	"fmt"
	"time"

	"raidhub/lib/database/clickhouse"
	"raidhub/lib/database/postgres"

	"github.com/lib/pq"
)

const (
	// The account's bot score maps onto a cheat level at these chances: the same tiers a flagged run uses.
	botLevel1Chance = 0.25
	botLevel2Chance = 0.5
	botLevel3Chance = 0.85
)

// BotScore is how much an account's recent runs look like a bot's.
type BotScore struct {
	Probability     float64
	RecentRuns      int
	ChainedShare    float64
	LowmanShare     float64
	KillsUniformity float64
}

// BotSignal scores accounts for bot behavior from their recent runs. It holds no state; the type groups the readers.
type BotSignal struct{}

// botCheatLevel is the cheat level an account's bot chance earns on its own.
func botCheatLevel(botChance float64) int {
	switch {
	case botChance >= botLevel3Chance:
		return 3
	case botChance >= botLevel2Chance:
		return 2
	case botChance >= botLevel1Chance:
		return 1
	default:
		return 0
	}
}

// minimumCheatLevel is the higher of the level the instance flags earn and the level the bot score earns.
func minimumCheatLevel(flag PlayerInstanceFlagStats, cheaterAccountChance, botChance float64) int {
	return max(GetMinimumCheatLevel(flag, cheaterAccountChance), botCheatLevel(botChance))
}

// Score reads the account in two layers. The first reads instance rows only, for the chained and lowman shares
// over the last botRecentRuns runs. The second reads kills from the much larger instance_character table, and
// only for accounts whose first layer already shows chaining, over their newest botKillsRuns runs.
func (s BotSignal) Score(membershipId int64, until time.Time) (BotScore, error) {
	history, instanceIds, err := s.recentRuns(membershipId, until)
	if err != nil {
		return BotScore{}, err
	}
	score := BotScore{RecentRuns: len(history), ChainedShare: history.ChainedShare(), LowmanShare: history.LowmanShare()}
	if score.RecentRuns < botMinRuns || score.ChainedShare < botChainedShareFloor {
		return score, nil
	}

	newest := min(len(history), botKillsRuns)
	kills, err := s.kills(membershipId, instanceIds[len(instanceIds)-newest:])
	if err != nil {
		return BotScore{}, err
	}
	withKills := make(RunHistory, newest)
	copy(withKills, history[len(history)-newest:])
	for i := range withKills {
		withKills[i].Kills = kills[instanceIds[len(instanceIds)-newest+i]]
	}
	score.KillsUniformity = withKills.KillsUniformity()
	score.Probability = botChainProbability(score.RecentRuns, score.ChainedShare, score.LowmanShare, score.KillsUniformity)
	return score, nil
}

// recentRuns returns the account's runs oldest first up to the given time, with the instance id of each in the same order.
func (s BotSignal) recentRuns(membershipId int64, until time.Time) (RunHistory, []int64, error) {
	rows, err := postgres.DB.Query(`
		SELECT i.instance_id, i.date_started, i.date_completed, i.duration, i.player_count
		FROM instance_player ip
		JOIN instance i ON i.instance_id = ip.instance_id
		WHERE ip.membership_id = $1 AND ip.completed AND i.completed
			AND i.date_completed BETWEEN $2 AND $3
		ORDER BY i.date_completed DESC
		LIMIT $4`,
		membershipId, until.Add(-botRecentWindow), until, botRecentRuns)
	if err != nil {
		return nil, nil, fmt.Errorf("load runs of %d: %w", membershipId, err)
	}
	defer rows.Close()

	var newestFirst RunHistory
	var idsNewestFirst []int64
	for rows.Next() {
		var run ChainRun
		var instanceId int64
		if err := rows.Scan(&instanceId, &run.DateStarted, &run.DateCompleted, &run.DurationSeconds, &run.PlayerCount); err != nil {
			return nil, nil, fmt.Errorf("scan runs of %d: %w", membershipId, err)
		}
		newestFirst = append(newestFirst, run)
		idsNewestFirst = append(idsNewestFirst, instanceId)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("read runs of %d: %w", membershipId, err)
	}

	history := make(RunHistory, len(newestFirst))
	instanceIds := make([]int64, len(newestFirst))
	for i := range newestFirst {
		history[len(newestFirst)-1-i] = newestFirst[i]
		instanceIds[len(newestFirst)-1-i] = idsNewestFirst[i]
	}
	return history, instanceIds, nil
}

// kills returns the account's total kills in each of the given instances; an instance with no character
// rows has no entry and reads as zero kills.
func (s BotSignal) kills(membershipId int64, instanceIds []int64) (map[int64]int, error) {
	rows, err := postgres.DB.Query(`
		SELECT ic.instance_id, SUM(ic.kills)
		FROM instance_character ic
		WHERE ic.membership_id = $1 AND ic.instance_id = ANY($2)
		GROUP BY ic.instance_id`,
		membershipId, pq.Array(instanceIds))
	if err != nil {
		return nil, fmt.Errorf("load kills of %d: %w", membershipId, err)
	}
	defer rows.Close()

	kills := make(map[int64]int, len(instanceIds))
	for rows.Next() {
		var instanceId int64
		var total int
		if err := rows.Scan(&instanceId, &total); err != nil {
			return nil, fmt.Errorf("scan kills of %d: %w", membershipId, err)
		}
		kills[instanceId] = total
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read kills of %d: %w", membershipId, err)
	}
	return kills, nil
}

// Only accounts with enough runs and a chained share past the floor can score above zero, so they are the only ones worth scoring.
const botCandidatesQuery = `
	WITH busy AS (
		SELECT pid AS m
		FROM instance
		ARRAY JOIN players.membership_id AS pid, players.completed AS player_completed
		WHERE completed = 1 AND player_completed = 1 AND date_completed >= ? AND date_completed <= now()
		GROUP BY m
		HAVING count() >= ?
	), runs AS (
		SELECT pid AS m, date_started, date_completed, duration
		FROM instance
		ARRAY JOIN players.membership_id AS pid, players.completed AS player_completed
		WHERE completed = 1 AND player_completed = 1 AND date_completed >= ? AND date_completed <= now()
			AND pid IN (SELECT m FROM busy)
	), marked AS (
		SELECT m,
			if(date_diff('second', lagInFrame(date_completed) OVER w, date_started) BETWEEN -5 AND ?
				AND abs(duration - lagInFrame(duration) OVER w) <= greatest(?, duration * ?), 1, 0) AS ch
		FROM runs
		WINDOW w AS (PARTITION BY m ORDER BY date_completed ROWS BETWEEN 1 PRECEDING AND CURRENT ROW)
	)
	SELECT m FROM marked GROUP BY m HAVING avg(ch) >= ?`

// Candidates returns the accounts whose recent runs chain enough to be worth scoring.
func (s BotSignal) Candidates(ctx context.Context) ([]int64, error) {
	since := time.Now().Add(-botRecentWindow)
	rows, err := clickhouse.DB.Query(ctx, botCandidatesQuery,
		since, uint64(botMinRuns), since,
		int64(botChainMaxGap/time.Second), int64(botChainDurationFloor), float64(botChainDurationTolerance),
		float64(botChainedShareFloor))
	if err != nil {
		return nil, fmt.Errorf("query bot candidates: %w", err)
	}
	defer rows.Close()

	var candidates []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan bot candidates: %w", err)
		}
		candidates = append(candidates, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read bot candidates: %w", err)
	}
	return candidates, nil
}
