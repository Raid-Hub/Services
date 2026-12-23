package cheat_detection

import (
	"context"
	"fmt"

	"raidhub/lib/database/clickhouse"
	"raidhub/lib/web/bungie"
)

const maxEmblemFactor = 0.03

// EmblemSignal holds per-emblem weights computed by the emblem_signal ClickHouse view.
type EmblemSignal struct {
	weights map[uint32]float64
}

func NewEmblemSignal(weights map[uint32]float64) *EmblemSignal {
	clamped := make(map[uint32]float64, len(weights))
	for hash, weight := range weights {
		if weight > 0 {
			clamped[hash] = min(weight, maxEmblemFactor)
		}
	}
	return &EmblemSignal{weights: clamped}
}

func LoadEmblemSignal(ctx context.Context) (*EmblemSignal, error) {
	rows, err := clickhouse.DB.Query(ctx, `SELECT emblem_hash, weight FROM emblem_signal`)
	if err != nil {
		return nil, fmt.Errorf("query emblem_signal: %w", err)
	}
	defer rows.Close()

	weights := make(map[uint32]float64)
	for rows.Next() {
		var hash uint32
		var weight float64
		if err := rows.Scan(&hash, &weight); err != nil {
			return nil, fmt.Errorf("scan emblem_signal: %w", err)
		}
		weights[hash] = weight
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read emblem_signal: %w", err)
	}
	return NewEmblemSignal(weights), nil
}

// Factor is the summed weight of the worn emblems, capped at maxEmblemFactor.
func (s *EmblemSignal) Factor(worn []uint32) float64 {
	var total float64
	for _, hash := range worn {
		total += s.weights[hash]
	}
	return min(total, maxEmblemFactor)
}

// FactorForCharacters is the factor of the emblems currently equipped on a profile's characters; a profile without a characters component adds nothing.
func (s *EmblemSignal) FactorForCharacters(characters *map[int64]bungie.DestinyCharacterComponent) float64 {
	if characters == nil {
		return 0
	}
	equipped := make([]uint32, 0, len(*characters))
	for _, character := range *characters {
		equipped = append(equipped, character.EmblemHash)
	}
	return s.Factor(equipped)
}
