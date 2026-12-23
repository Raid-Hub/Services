package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/cheat_detection"
)

const sampleLimit = 10

const (
	outcomeCleanStaysClean     = "clean_stays_clean"
	outcomeNewlyFlagged        = "newly_flagged"
	outcomeFlaggedStaysFlagged = "flagged_stays_flagged"
	outcomeFlaggedWouldClear   = "flagged_would_clear"
	outcomeEvaluationError     = "evaluation_error"
)

type evaluationSummary struct {
	mu                        sync.Mutex
	counts                    map[string]int
	samples                   map[string][]int64
	ids                       map[string][]int64
	autoBlacklistedWouldClear int
}

func newEvaluationSummary() *evaluationSummary {
	return &evaluationSummary{counts: map[string]int{}, samples: map[string][]int64{}, ids: map[string][]int64{}}
}

func (s *evaluationSummary) record(outcome string, instanceId int64, autoBlacklisted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts[outcome]++
	s.ids[outcome] = append(s.ids[outcome], instanceId)
	if len(s.samples[outcome]) < sampleLimit {
		s.samples[outcome] = append(s.samples[outcome], instanceId)
	}
	if outcome == outcomeFlaggedWouldClear && autoBlacklisted {
		s.autoBlacklistedWouldClear++
	}
}

func (s *evaluationSummary) fields() map[string]any {
	fields := map[string]any{"auto_blacklisted_would_clear": s.autoBlacklistedWouldClear}
	for _, outcome := range []string{outcomeCleanStaysClean, outcomeNewlyFlagged, outcomeFlaggedStaysFlagged, outcomeFlaggedWouldClear, outcomeEvaluationError} {
		fields[outcome] = s.counts[outcome]
		fields["sample_"+outcome] = s.samples[outcome]
	}
	return fields
}

func scanInstanceIds(rows *sql.Rows) ([]int64, error) {
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// currentStanding reports whether the instance has a flag at any version and an automatic blacklist today.
func currentStanding(instanceId int64) (flagged bool, autoBlacklisted bool, err error) {
	err = postgres.DB.QueryRow(`
		SELECT
			EXISTS (SELECT 1 FROM flag_instance WHERE instance_id = $1)
				OR EXISTS (SELECT 1 FROM flag_instance_player WHERE instance_id = $1),
			EXISTS (SELECT 1 FROM blacklist_instance WHERE instance_id = $1 AND report_source = 'CheatCheck')
	`, instanceId).Scan(&flagged, &autoBlacklisted)
	return flagged, autoBlacklisted, err
}

// evaluateInstances judges every instance with the current rules through the same path the cheat check uses and
// compares the verdict with what the database holds today. Nothing is written.
func evaluateInstances(instanceIds []int64, workers int) *evaluationSummary {
	summary := newEvaluationSummary()
	work := make(chan int64)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for instanceId := range work {
				_, instanceResult, playerResults, err := cheat_detection.EvaluateInstance(instanceId)
				if err != nil {
					summary.record(outcomeEvaluationError, instanceId, false)
					continue
				}
				flagged, autoBlacklisted, err := currentStanding(instanceId)
				if err != nil {
					summary.record(outcomeEvaluationError, instanceId, false)
					continue
				}

				wouldFlag := cheat_detection.FlagsAnything(instanceResult, playerResults)
				switch {
				case flagged && wouldFlag:
					summary.record(outcomeFlaggedStaysFlagged, instanceId, autoBlacklisted)
				case flagged:
					summary.record(outcomeFlaggedWouldClear, instanceId, autoBlacklisted)
				case wouldFlag:
					summary.record(outcomeNewlyFlagged, instanceId, autoBlacklisted)
				default:
					summary.record(outcomeCleanStaysClean, instanceId, autoBlacklisted)
				}
			}
		}()
	}

	for _, instanceId := range instanceIds {
		work <- instanceId
	}
	close(work)
	wg.Wait()
	return summary
}

// writeOutcomeIds writes every instance ID of each outcome to <dir>/<outcome>.ids, one per line.
func (s *evaluationSummary) writeOutcomeIds(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for outcome, ids := range s.ids {
		lines := make([]string, len(ids))
		for i, id := range ids {
			lines[i] = strconv.FormatInt(id, 10)
		}
		path := filepath.Join(dir, outcome+".ids")
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}
