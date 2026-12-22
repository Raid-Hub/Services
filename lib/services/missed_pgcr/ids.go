package missed_pgcr

import (
	"bufio"
	"io"
	"strconv"
)

// IDs is a list of instance ids.
type IDs []int64

// Without returns the ids not in excluded, in their original order.
func (ids IDs) Without(excluded map[int64]bool) IDs {
	kept := make(IDs, 0, len(ids))
	for _, id := range ids {
		if !excluded[id] {
			kept = append(kept, id)
		}
	}
	return kept
}

// ParseIDs reads one id per line, returning the distinct ids in first-seen order and the lines that are
// not integers.
func ParseIDs(r io.Reader) (ids IDs, invalid []string, err error) {
	seen := make(map[int64]struct{})
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		id, parseErr := strconv.ParseInt(line, 10, 64)
		if parseErr != nil {
			invalid = append(invalid, line)
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, invalid, scanner.Err()
}
