package cheat_detection

import (
	"context"
	"fmt"
	"time"

	"raidhub/lib/database/clickhouse"
	"raidhub/lib/database/postgres"
	"raidhub/lib/utils/logging"

	"github.com/lib/pq"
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

const BOT_LEVEL_UPDATED = "BOT_LEVEL_UPDATED"

// BotPlayer is a player with at least one bot day inside the detection window.
type BotPlayer struct {
	MembershipId     int64
	BotDays          int
	PeakRuns         int
	PeakChainedShare float64
}

// BotDetector raises the cheat level of players whose clears follow the pattern of a bot: day after day
// of back-to-back runs of the same length. It reads completed runs from ClickHouse and needs no instance
// flags, which bots do not accumulate.
type BotDetector struct {
	Since time.Time
}

// LevelFor is the cheat level that a number of bot days earns.
func (d BotDetector) LevelFor(botDays int) int {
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

func (d BotDetector) FindBotPlayers(ctx context.Context) ([]BotPlayer, error) {
	rows, err := clickhouse.DB.Query(ctx, botDaysQuery,
		d.Since, uint64(botDayMinRuns), d.Since,
		int64(botChainMaxGapSeconds), int64(botChainDurationFloorSecond), float64(botChainDurationTolerance),
		uint64(botDayMinRuns), float64(botDayChainedShare))
	if err != nil {
		return nil, fmt.Errorf("query bot days: %w", err)
	}
	defer rows.Close()

	var players []BotPlayer
	for rows.Next() {
		var p BotPlayer
		var botDays, peakRuns uint64
		if err := rows.Scan(&p.MembershipId, &botDays, &peakRuns, &p.PeakChainedShare); err != nil {
			return nil, fmt.Errorf("scan bot days: %w", err)
		}
		p.BotDays, p.PeakRuns = int(botDays), int(peakRuns)
		players = append(players, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read bot days: %w", err)
	}
	return players, nil
}

// RaiseBotLevels raises every non-whitelisted player to the level their bot days earn and returns how many were raised per level.
func (d BotDetector) RaiseBotLevels(players []BotPlayer) (map[int]int, error) {
	raised := make(map[int]int)

	ids := make([]int64, 0, len(players))
	for _, p := range players {
		ids = append(ids, p.MembershipId)
	}
	whitelisted, err := d.whitelistedAmong(ids)
	if err != nil {
		return raised, err
	}

	var firstErr error
	for _, p := range players {
		level := d.LevelFor(p.BotDays)
		if level == 0 || whitelisted[p.MembershipId] {
			continue
		}
		n, err := d.raise(p, level)
		if err != nil {
			logger.Warn(CHEAT_LEVEL_UPDATE_ERROR, err, map[string]any{logging.MEMBERSHIP_ID: p.MembershipId})
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if n > 0 {
			raised[level]++
			logger.Info(BOT_LEVEL_UPDATED, map[string]any{
				logging.MEMBERSHIP_ID: p.MembershipId,
				"new_level":           level,
				"bot_days":            p.BotDays,
				"peak_runs":           p.PeakRuns,
				"peak_chained_share":  p.PeakChainedShare,
			})
		}
	}
	return raised, firstErr
}

func (d BotDetector) raise(p BotPlayer, level int) (int64, error) {
	tx, err := postgres.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	n, err := RaiseCheatLevel(tx, []int64{p.MembershipId}, CheatLevelChange{
		NewLevel: level,
		Source:   SourceAutomaticDetection,
		Reason: fmt.Sprintf("%d days since %s with %d or more runs, %.0f%% or more of them back-to-back repeats (peak %d runs), meet bot level %d",
			p.BotDays, d.Since.UTC().Format("2006-01-02"), botDayMinRuns, botDayChainedShare*100, p.PeakRuns, level),
		Evidence: map[string]any{
			"signal":             "chained_runs",
			"bot_days":           p.BotDays,
			"peak_runs":          p.PeakRuns,
			"peak_chained_share": p.PeakChainedShare,
			"since":              d.Since.UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

func (d BotDetector) whitelistedAmong(ids []int64) (map[int64]bool, error) {
	out := make(map[int64]bool)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := postgres.DB.Query(`SELECT membership_id FROM player WHERE membership_id = ANY($1) AND is_whitelisted`, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("query whitelist: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan whitelist: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}
