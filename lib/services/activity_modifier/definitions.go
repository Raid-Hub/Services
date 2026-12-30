package activity_modifier

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Definition names a modifier hash, which Bungie drops from the manifest once it is retired.
type Definition struct {
	Hash        int64   `json:"hash"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	IconPath    *string `json:"icon_path"`
}

type DefinitionsResult struct {
	Inserted  int
	Updated   int
	Unchanged int
}

type definitionsFile struct {
	Steps []struct {
		Step   int `json:"step"`
		Tables struct {
			ActivityModifierDefinition []Definition `json:"activity_modifier_definition"`
		} `json:"tables"`
	} `json:"steps"`
}

// ParseDefinitions reads definitions from a seed file, one per hash.
func ParseDefinitions(r io.Reader) ([]Definition, error) {
	var file definitionsFile
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("read seed file: %w", err)
	}

	var definitions []Definition
	seen := map[int64]bool{}
	for _, step := range file.Steps {
		for i, d := range step.Tables.ActivityModifierDefinition {
			if d.Hash <= 0 || d.Name == "" || seen[d.Hash] {
				return nil, fmt.Errorf("record %d: hash %d needs a name and must appear once", i+1, d.Hash)
			}
			seen[d.Hash] = true
			definitions = append(definitions, d)
		}
	}
	if len(definitions) == 0 {
		return nil, errors.New("the seed file holds no definitions")
	}
	return definitions, nil
}

// BackfillDefinitions adds missing definitions and overwrites ones that differ, in one transaction that is
// rolled back unless apply is set. Definitions that are not listed are left alone.
func (s *Store) BackfillDefinitions(ctx context.Context, definitions []Definition, apply bool) (DefinitionsResult, error) {
	var result DefinitionsResult
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()

	for _, d := range definitions {
		var inserted bool
		err := tx.QueryRowContext(ctx, `
			INSERT INTO definitions.activity_modifier_definition AS stored (hash, name, description, icon_path)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (hash) DO UPDATE SET name = $2, description = $3, icon_path = $4
			WHERE (stored.name, stored.description, stored.icon_path) IS DISTINCT FROM ($2, $3, $4)
			RETURNING xmax = 0`,
			d.Hash, d.Name, d.Description, d.IconPath).Scan(&inserted)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			result.Unchanged++
		case err != nil:
			return result, fmt.Errorf("definition %d: %w", d.Hash, err)
		case inserted:
			result.Inserted++
		default:
			result.Updated++
		}
	}

	if !apply {
		return result, nil
	}
	if err := tx.Commit(); err != nil {
		return DefinitionsResult{}, fmt.Errorf("commit: %w", err)
	}
	return result, nil
}
