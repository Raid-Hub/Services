package missed_pgcr

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Spool is the append-only file the crawler writes missed ids to, one per line.
type Spool struct {
	path string
}

func NewSpool(path string) *Spool {
	return &Spool{path: path}
}

// Claim moves the live spool aside and reads it together with any claimed file a crashed run left behind.
// Ids the crawler appends from now on land in a fresh spool, and the claimed files stay on disk until
// Release, so a crash anywhere before then loses nothing. The result holds each id once.
func (s *Spool) Claim() (*Claim, error) {
	if _, err := os.Stat(s.path); err == nil {
		claimed := fmt.Sprintf("%s.temp.%d", s.path, time.Now().UnixNano())
		if err := os.Rename(s.path, claimed); err != nil {
			return nil, fmt.Errorf("move spool aside: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("stat spool: %w", err)
	}
	files, err := s.claimedFiles()
	if err != nil {
		return nil, err
	}
	ids, invalid, err := s.read(files)
	if err != nil {
		return nil, err
	}
	return &Claim{IDs: ids, Invalid: invalid, files: files}, nil
}

// Pending reads the ids waiting in the live spool and in claimed files without changing anything.
func (s *Spool) Pending() (IDs, error) {
	files, err := s.claimedFiles()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(s.path); err == nil {
		files = append(files, s.path)
	}
	ids, _, err := s.read(files)
	return ids, err
}

// claimedFiles matches both ".temp" files left by earlier versions of the tool and timestamped ones.
func (s *Spool) claimedFiles() ([]string, error) {
	files, err := filepath.Glob(s.path + ".temp*")
	if err != nil {
		return nil, fmt.Errorf("list claimed spool files: %w", err)
	}
	return files, nil
}

func (s *Spool) read(files []string) (IDs, []string, error) {
	var all IDs
	var invalid []string
	seen := make(map[int64]bool)
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			return nil, nil, fmt.Errorf("open spool file: %w", err)
		}
		ids, bad, err := ParseIDs(f)
		f.Close()
		if err != nil {
			return nil, nil, fmt.Errorf("read spool file: %w", err)
		}
		invalid = append(invalid, bad...)
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				all = append(all, id)
			}
		}
	}
	return all, invalid, nil
}

// Claim is a set of spool ids a run has taken responsibility for.
type Claim struct {
	IDs     IDs
	Invalid []string
	files   []string
}

// Release deletes the claimed files. Call it only after every id that must be retried has been written
// back to the live spool.
func (c *Claim) Release() error {
	for _, name := range c.files {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove claimed spool file: %w", err)
		}
	}
	return nil
}
