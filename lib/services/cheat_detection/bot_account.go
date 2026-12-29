package cheat_detection

import (
	"context"
	"fmt"
	"time"

	"raidhub/lib/database/clickhouse"
	"raidhub/lib/database/postgres"

	"github.com/lib/pq"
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

const (
	// MinFlaggedRuns is how many flagged runs in the stream window an account needs to be evaluated.
	MinFlaggedRuns = 3
	// botWaiverProbability is the bot score at which an account is evaluated with fewer flagged runs.
	botWaiverProbability = 0.4
)

// Evaluates reports whether the nightly stream should evaluate this account: it has enough flagged runs,
// or its bot score is high enough to waive that minimum. The bot score is the only exception.
func (s BotSignal) Evaluates(flag PlayerInstanceFlagStats, now time.Time) bool {
	if flag.FlaggedCount >= MinFlaggedRuns {
		return true
	}
	score, err := s.Score(flag.MembershipId, now)
	return err == nil && score.Probability >= botWaiverProbability
}

// Only accounts with enough runs and a chained share past the floor can score above zero, so they are the only ones worth scoring.
const botCandidatesQuery = `
	WITH busy AS (
		SELECT pid AS m
		FROM instance_live
		ARRAY JOIN players.membership_id AS pid, players.completed AS player_completed
		WHERE completed = 1 AND player_completed = 1 AND date_completed >= ? AND date_completed <= now()
		GROUP BY m
		HAVING count() >= ?
	), runs AS (
		SELECT pid AS m, date_started, date_completed, duration
		FROM instance_live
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

const (
	// botChanceFloor is the account chance, with the Bot factor set, at which an account earns a level without any flagged run.
	botChanceFloor = 0.4
	// botChanceLevel hides the account from leaderboards without blacklisting it: that needs flagged runs.
	botChanceLevel = 2
)

// MinimumLevel is the level a bot-like account earns from its account chance alone. Every other level comes from
// GetMinimumCheatLevel, so an account without the Bot factor never earns a level this way.
func (s BotSignal) MinimumLevel(cheaterAccountChance float64, accountFlags uint64) int {
	if accountFlags&AccountFlagBot != 0 && cheaterAccountChance >= botChanceFloor {
		return botChanceLevel
	}
	return 0
}
