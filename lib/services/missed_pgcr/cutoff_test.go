package missed_pgcr

import (
	"errors"
	"testing"
)

func olderThan(limit int64) func(int64) (bool, error) {
	return func(id int64) (bool, error) { return id <= limit, nil }
}

func TestFindCutoffReturnsTheLargestOldID(t *testing.T) {
	for _, limit := range []int64{0, 1, 2, 500, 999, 1000} {
		got, err := FindCutoff(0, 1000, olderThan(limit))
		if err != nil || got != limit {
			t.Errorf("limit %d: got %d, %v", limit, got, err)
		}
	}
}

func TestFindCutoffIsZeroWhenNothingIsOld(t *testing.T) {
	got, err := FindCutoff(0, 1000, func(int64) (bool, error) { return false, nil })

	if err != nil || got != 0 {
		t.Fatalf("got %d, %v", got, err)
	}
}

func TestFindCutoffPropagatesProbeErrors(t *testing.T) {
	_, err := FindCutoff(0, 1000, func(int64) (bool, error) { return false, errors.New("db down") })

	if err == nil {
		t.Fatal("a failed probe must not be read as 'nothing is old'")
	}
}
