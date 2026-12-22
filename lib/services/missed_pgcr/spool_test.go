package missed_pgcr

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestParseIDsDedupesAndReportsBadLines(t *testing.T) {
	ids, invalid, err := ParseIDs(strings.NewReader("30\n10\n30\nnope\n\n20\n10\n"))

	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids, IDs{30, 10, 20}) || !reflect.DeepEqual(invalid, []string{"nope"}) {
		t.Fatalf("got %v, %v", ids, invalid)
	}
}

func TestClaimMovesTheSpoolAsideSoNewAppendsAreNotLost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pgcr-ids.log")
	writeFile(t, path, "1\n2\n")

	claim, err := NewSpool(path).Claim()

	if err != nil {
		t.Fatal(err)
	}
	if exists(path) {
		t.Fatal("the live spool must be moved aside so the crawler's next append starts a new file")
	}
	if !reflect.DeepEqual(claim.IDs, IDs{1, 2}) {
		t.Fatalf("got %v", claim.IDs)
	}
}

func TestClaimReadsAStaleTempFileFromACrashedRunAlongsideTheLiveSpool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pgcr-ids.log")
	writeFile(t, path+".temp", "1\n2\n")
	writeFile(t, path, "2\n3\n")

	claim, err := NewSpool(path).Claim()

	if err != nil {
		t.Fatal(err)
	}
	got := slices.Clone(claim.IDs)
	slices.Sort(got)
	if !reflect.DeepEqual(got, IDs{1, 2, 3}) {
		t.Fatalf("got %v, want 1 2 3 with 2 only once", got)
	}
}

func TestClaimedFilesSurviveUntilReleased(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pgcr-ids.log")
	writeFile(t, path, "1\n")
	spool := NewSpool(path)
	if _, err := spool.Claim(); err != nil {
		t.Fatal(err)
	}

	again, err := spool.Claim()

	if err != nil || !reflect.DeepEqual(again.IDs, IDs{1}) {
		t.Fatalf("a run that crashed before Release must be re-read: got %v, %v", again.IDs, err)
	}
	if err := again.Release(); err != nil {
		t.Fatal(err)
	}
	if left, _ := NewSpool(path).Pending(); len(left) != 0 {
		t.Fatalf("ids left after release: %v", left)
	}
}

func TestClaimWithNoSpoolIsEmpty(t *testing.T) {
	claim, err := NewSpool(filepath.Join(t.TempDir(), "pgcr-ids.log")).Claim()

	if err != nil || len(claim.IDs) != 0 {
		t.Fatalf("got %v, %v", claim.IDs, err)
	}
	if err := claim.Release(); err != nil {
		t.Fatalf("release of nothing must succeed: %v", err)
	}
}
