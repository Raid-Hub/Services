package cheat_detection

import (
	"context"
	"fmt"
	"time"

	"raidhub/lib/database/clickhouse"
)

const (
	// A run is chained when it starts within this long of the player's previous completion and runs
	// for about as long as the previous run did. Bots repeat the same clear back to back, people do not.
	botChainMaxGapSeconds       = 60
	botChainDurationFloorSecond = 5
	botChainDurationTolerance   = 0.1

	// A bot day is a day with this many runs of which this share are chained. The run floor keeps a
	// player sitting idle inside one activity from reading as a bot day.
	botDayMinRuns      = 100
	botDayChainedShare = 0.8

	botLevel2Days = 3
	botLevel3Days = 10
)

// BotPlayer is a player with at least one bot day inside the detection window.
type BotPlayer struct {
	MembershipId     int64
	BotDays          int
	PeakRuns         int
	PeakChainedShare float64
}

// BotSignal finds players whose clears follow the pattern of a bot: day after day of back-to-back runs
// of the same length. Bots accumulate almost no instance flags, so this is the only signal that reaches them.
type BotSignal struct {
	Since time.Time
}

// botCheatLevel is the cheat level that a number of bot days earns on its own.
func botCheatLevel(botDays int) int {
	switch {
	case botDays >= botLevel3Days:
		return 3
	case botDays >= botLevel2Days:
		return 2
	default:
		return 0
	}
}

// Only player-days with enough runs are sequenced, so the window function runs over a small fraction of the table.
const botDaysQuery = `
	WITH busy AS (
		SELECT pid AS membership_id, toDate(date_completed) AS day
		FROM instance
		ARRAY JOIN players.membership_id AS pid, players.completed AS player_completed
		WHERE completed = 1 AND player_completed = 1 AND date_completed >= ? AND date_completed <= now()
		GROUP BY membership_id, day
		HAVING count() >= ?
	), runs AS (
		SELECT pid AS membership_id, date_started, date_completed, duration
		FROM instance
		ARRAY JOIN players.membership_id AS pid, players.completed AS player_completed
		WHERE completed = 1 AND player_completed = 1 AND date_completed >= ? AND date_completed <= now()
			AND pid IN (SELECT membership_id FROM busy)
	), sequenced AS (
		SELECT membership_id, toDate(date_completed) AS day, duration,
			date_diff('second', lagInFrame(date_completed) OVER w, date_started) AS gap_seconds,
			lagInFrame(duration) OVER w AS previous_duration
		FROM runs
		WINDOW w AS (PARTITION BY membership_id ORDER BY date_completed ROWS BETWEEN 1 PRECEDING AND CURRENT ROW)
	), bot_days AS (
		SELECT membership_id, day, count() AS runs,
			countIf(gap_seconds BETWEEN -5 AND ? AND abs(duration - previous_duration) <= greatest(?, duration * ?)) AS chained
		FROM sequenced
		GROUP BY membership_id, day
		HAVING runs >= ? AND chained >= runs * ?
	)
	SELECT membership_id, count() AS bot_days, max(runs) AS peak_runs, max(chained / runs) AS peak_share
	FROM bot_days
	GROUP BY membership_id`

// FindBotPlayers returns every player with a bot day since the window start, keyed by membership id.
func (s BotSignal) FindBotPlayers(ctx context.Context) (map[int64]BotPlayer, error) {
	rows, err := clickhouse.DB.Query(ctx, botDaysQuery,
		s.Since, uint64(botDayMinRuns), s.Since,
		int64(botChainMaxGapSeconds), int64(botChainDurationFloorSecond), float64(botChainDurationTolerance),
		uint64(botDayMinRuns), float64(botDayChainedShare))
	if err != nil {
		return nil, fmt.Errorf("query bot days: %w", err)
	}
	defer rows.Close()

	players := make(map[int64]BotPlayer)
	for rows.Next() {
		var p BotPlayer
		var botDays, peakRuns uint64
		if err := rows.Scan(&p.MembershipId, &botDays, &peakRuns, &p.PeakChainedShare); err != nil {
			return nil, fmt.Errorf("scan bot days: %w", err)
		}
		p.BotDays, p.PeakRuns = int(botDays), int(peakRuns)
		players[p.MembershipId] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read bot days: %w", err)
	}
	return players, nil
}
