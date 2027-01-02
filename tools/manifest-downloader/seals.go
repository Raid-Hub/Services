package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"

	"raidhub/lib/database/postgres"
	"raidhub/lib/utils/logging"

	"github.com/lib/pq"
)

const legacyNodeName = "Legacy Titles"

type displayProperties struct {
	Name string `json:"name"`
	Icon string `json:"icon"`
}

type presentationNode struct {
	Hash                 uint32            `json:"hash"`
	DisplayProperties    displayProperties `json:"displayProperties"`
	ParentNodeHashes     []uint32          `json:"parentNodeHashes"`
	CompletionRecordHash uint32            `json:"completionRecordHash"`
	Children             struct {
		Records []struct {
			RecordHash uint32 `json:"recordHash"`
		} `json:"records"`
	} `json:"children"`
}

type titleRecord struct {
	Hash      uint32 `json:"hash"`
	TitleInfo struct {
		TitlesByGender map[string]string `json:"titlesByGender"`
	} `json:"titleInfo"`
}

type sealManifest struct {
	Nodes   map[uint32]presentationNode
	Records map[uint32]titleRecord
}

type sealDefinition struct {
	Key          string
	NodeHash     uint32
	RaidNodeHash uint32 // zero when Bungie has no triumph node for the raid
}

type sealEntry struct {
	RecordHash    uint32
	Title         string
	Icon          string
	Legacy        bool
	Triumphs      []int64
	OtherTriumphs []int64
}

// isLegacy reads node names, so it needs the English manifest.
func (m sealManifest) isLegacy(nodeHash uint32) bool {
	for _, parent := range m.Nodes[nodeHash].ParentNodeHashes {
		if m.Nodes[parent].DisplayProperties.Name == legacyNodeName || m.isLegacy(parent) {
			return true
		}
	}
	return false
}

// entry splits a raid's triumphs into the ones in the seal and the others.
func (m sealManifest) entry(seal sealDefinition) (sealEntry, error) {
	node, ok := m.Nodes[seal.NodeHash]
	if !ok {
		return sealEntry{}, fmt.Errorf("presentation node %d is not in the manifest", seal.NodeHash)
	}
	title := m.Records[node.CompletionRecordHash].TitleInfo.TitlesByGender["Male"]
	if title == "" {
		return sealEntry{}, fmt.Errorf("presentation node %d has no title", seal.NodeHash)
	}

	result := sealEntry{
		RecordHash:    node.CompletionRecordHash,
		Title:         title,
		Icon:          node.DisplayProperties.Icon,
		Legacy:        m.isLegacy(seal.NodeHash),
		Triumphs:      []int64{},
		OtherTriumphs: []int64{},
	}
	inSeal := map[uint32]bool{}
	for _, child := range node.Children.Records {
		inSeal[child.RecordHash] = true
		result.Triumphs = append(result.Triumphs, int64(child.RecordHash))
	}
	for _, child := range m.Nodes[seal.RaidNodeHash].Children.Records {
		if !inSeal[child.RecordHash] {
			result.OtherTriumphs = append(result.OtherTriumphs, int64(child.RecordHash))
		}
	}
	return result, nil
}

func readDefinitions[T any](ctx context.Context, definitions *sql.DB, table string, hash func(T) uint32) (map[uint32]T, error) {
	rows, err := definitions.QueryContext(ctx, "SELECT json FROM "+table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[uint32]T{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var definition T
		if err := json.Unmarshal(raw, &definition); err != nil {
			return nil, err
		}
		result[hash(definition)] = definition
	}
	return result, rows.Err()
}

// sealsUnfilled is true after a seal is added and before any run has described it.
func sealsUnfilled(ctx context.Context) (bool, error) {
	var unfilled bool
	err := postgres.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM definitions.seal_definition WHERE record_hash IS NULL)`).Scan(&unfilled)
	return unfilled, err
}

func listSealDefinitions(ctx context.Context) ([]sealDefinition, error) {
	rows, err := postgres.DB.QueryContext(ctx, `SELECT key, node_hash, COALESCE(raid_node_hash, 0) FROM definitions.seal_definition`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var seals []sealDefinition
	for rows.Next() {
		var seal sealDefinition
		if err := rows.Scan(&seal.Key, &seal.NodeHash, &seal.RaidNodeHash); err != nil {
			return nil, err
		}
		seals = append(seals, seal)
	}
	return seals, rows.Err()
}

func saveSealDefinitions(ctx context.Context, wg *sync.WaitGroup, definitions *sql.DB) {
	defer wg.Done()

	seals, err := listSealDefinitions(ctx)
	if err != nil {
		logger.Warn("ERROR_LISTING_SEAL_DEFINITIONS", err, map[string]any{})
		return
	}

	var manifest sealManifest
	manifest.Nodes, err = readDefinitions(ctx, definitions, "DestinyPresentationNodeDefinition", func(n presentationNode) uint32 { return n.Hash })
	if err != nil {
		logger.Warn("ERROR_QUERYING_PRESENTATION_NODES", err, map[string]any{})
		return
	}
	manifest.Records, err = readDefinitions(ctx, definitions, "DestinyRecordDefinition", func(r titleRecord) uint32 { return r.Hash })
	if err != nil {
		logger.Warn("ERROR_QUERYING_RECORD_DEFINITIONS", err, map[string]any{})
		return
	}

	count := 0
	for _, seal := range seals {
		entry, err := manifest.entry(seal)
		if err != nil {
			logger.Warn("ERROR_BUILDING_SEAL", err, map[string]any{logging.NAME: seal.Key})
			continue
		}
		_, err = postgres.DB.ExecContext(ctx, `UPDATE definitions.seal_definition SET
			record_hash = $2::bigint, title = $3, icon_path = $4, is_legacy = $5,
			triumph_hashes = $6, other_triumph_hashes = $7
			WHERE key = $1`,
			seal.Key, entry.RecordHash, entry.Title, entry.Icon, entry.Legacy,
			pq.Array(entry.Triumphs), pq.Array(entry.OtherTriumphs))
		if err != nil {
			logger.Warn("ERROR_SAVING_SEAL", err, map[string]any{logging.NAME: seal.Key})
			continue
		}
		count++
	}

	logger.Info("DEFINITIONS_SAVED", map[string]any{
		logging.TABLE:  "seal_definition",
		logging.STATUS: "complete",
		logging.COUNT:  count,
	})
}
