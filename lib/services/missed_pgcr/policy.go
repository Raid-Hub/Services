package missed_pgcr

// ReasonPGCRNotFound is recorded for an id Bungie still answers not found a week after it was missed.
const ReasonPGCRNotFound = "pgcr_not_found"

// Outcome is what one attempt to resolve a single id produced.
type Outcome string

const (
	// OutcomeStored: the PGCR was fetched and written to the dataset.
	OutcomeStored Outcome = "stored"
	// OutcomeNonRaid: the PGCR was fetched and is not a raid, so there is nothing to store.
	OutcomeNonRaid Outcome = "non_raid"
	// OutcomeRequeued: Bungie withheld the PGCR and the id was handed to the retry queue.
	OutcomeRequeued Outcome = "requeued"
	// OutcomeNotFound: Bungie answered that the PGCR does not exist.
	OutcomeNotFound Outcome = "not_found"
	// OutcomeFailed: the fetch or the store failed after its retries, which says nothing about whether the PGCR exists.
	OutcomeFailed Outcome = "failed"
)

// Disposition is where an id goes after an attempt.
type Disposition string

const (
	// DispositionRecovered: nothing more to do.
	DispositionRecovered Disposition = "recovered"
	// DispositionPending: back to the spool to be tried again.
	DispositionPending Disposition = "pending"
	// DispositionArchived: recorded in core.missed_pgcr and never retried.
	DispositionArchived Disposition = "archived"
	// DispositionFailed: back to the spool after a real failure.
	DispositionFailed Disposition = "failed"
)

// Policy decides where an id goes. Instance ids rise with time and the spool has no timestamps, so an id
// is more than a week old when it is at or below CutoffID, the newest id completed a week ago.
type Policy struct {
	CutoffID int64
}

func (p Policy) IsOld(id int64) bool {
	return id <= p.CutoffID
}

// Route sends a not-found id to the table only once it is old; a failure never does, because it says
// nothing about whether the PGCR exists.
func (p Policy) Route(id int64, outcome Outcome) Disposition {
	switch outcome {
	case OutcomeStored, OutcomeNonRaid, OutcomeRequeued:
		return DispositionRecovered
	case OutcomeNotFound:
		if p.IsOld(id) {
			return DispositionArchived
		}
		return DispositionPending
	default:
		return DispositionFailed
	}
}

// Summary counts what one run did to each id it was given.
type Summary struct {
	// Recovered counts ids resolved this run or already in the dataset.
	Recovered int
	// StillPending counts young ids returned to the spool, including ids too new for Bungie to serve yet.
	StillPending int
	// MovedToTable counts ids recorded in core.missed_pgcr this run.
	MovedToTable int
	// Failed counts real failures, which also return to the spool.
	Failed int
	// SkippedArchived counts spool ids already in core.missed_pgcr, dropped without a fetch.
	SkippedArchived int
	FailedIDs       IDs
}
