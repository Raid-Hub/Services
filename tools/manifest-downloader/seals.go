package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"raidhub/lib/database/postgres"
	"raidhub/lib/utils/logging"
	"raidhub/lib/web/bungie"

	"github.com/lib/pq"
)

// The languages the website has its own text in.
var sealLanguages = []string{"en", "es"}

const legacyNodeName = "Legacy Titles"

// The checklist the website draws already says an objective is completed.
var completedSuffix = regexp.MustCompile(`(?i) (encounter )?completed$`)

type displayProperties struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
}

type presentationNode struct {
	DisplayProperties    displayProperties `json:"displayProperties"`
	ParentNodeHashes     []uint32          `json:"parentNodeHashes"`
	CompletionRecordHash uint32            `json:"completionRecordHash"`
	Children             struct {
		Records []struct {
			RecordHash uint32 `json:"recordHash"`
		} `json:"records"`
	} `json:"children"`
}

type triumphRecord struct {
	DisplayProperties displayProperties `json:"displayProperties"`
	ObjectiveHashes   []uint32          `json:"objectiveHashes"`
	IntervalInfo      struct {
		IntervalObjectives []struct {
			IntervalObjectiveHash uint32 `json:"intervalObjectiveHash"`
		} `json:"intervalObjectives"`
	} `json:"intervalInfo"`
	TitleInfo struct {
		TitlesByGender map[string]string `json:"titlesByGender"`
	} `json:"titleInfo"`
}

type objectiveDefinition struct {
	ProgressDescription string `json:"progressDescription"`
}

type sealManifest struct {
	Nodes      map[uint32]presentationNode
	Records    map[uint32]triumphRecord
	Objectives map[uint32]objectiveDefinition
}

type sealDefinition struct {
	Key          string
	NodeHash     uint32
	RaidNodeHash uint32 // zero when Bungie has no triumph node for the raid
}

type triumph struct {
	Hash        uint32            `json:"hash"`
	Section     string            `json:"section"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Icon        string            `json:"icon"`
	Objectives  map[uint32]string `json:"objectives"`
}

type sealEntry struct {
	RecordHash uint32
	Title      string
	Icon       string
	Legacy     bool
	Triumphs   []triumph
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

func (m sealManifest) triumph(hash uint32, section string, language string) triumph {
	record := m.Records[hash]
	objectives := map[uint32]string{}
	hashes := record.ObjectiveHashes
	for _, interval := range record.IntervalInfo.IntervalObjectives {
		hashes = append(hashes, interval.IntervalObjectiveHash)
	}
	for _, objective := range hashes {
		label := m.Objectives[objective].ProgressDescription
		if language == "en" {
			label = completedSuffix.ReplaceAllString(label, "")
		}
		objectives[objective] = label
	}
	return triumph{
		Hash:        hash,
		Section:     section,
		Name:        record.DisplayProperties.Name,
		Description: record.DisplayProperties.Description,
		Icon:        record.DisplayProperties.Icon,
		Objectives:  objectives,
	}
}

// entry is one seal in one language. Seal triumphs come first, then the raid's other triumphs.
func (m sealManifest) entry(seal sealDefinition, language string, legacy bool) (sealEntry, error) {
	node, ok := m.Nodes[seal.NodeHash]
	if !ok {
		return sealEntry{}, fmt.Errorf("presentation node %d is not in the manifest", seal.NodeHash)
	}
	title := m.Records[node.CompletionRecordHash].TitleInfo.TitlesByGender["Male"]
	if title == "" {
		return sealEntry{}, fmt.Errorf("presentation node %d has no title", seal.NodeHash)
	}

	result := sealEntry{
		RecordHash: node.CompletionRecordHash,
		Title:      title,
		Icon:       node.DisplayProperties.Icon,
		Legacy:     legacy,
		Triumphs:   []triumph{},
	}
	inSeal := map[uint32]bool{}
	for _, child := range node.Children.Records {
		inSeal[child.RecordHash] = true
		result.Triumphs = append(result.Triumphs, m.triumph(child.RecordHash, "seal", language))
	}
	for _, child := range m.Nodes[seal.RaidNodeHash].Children.Records {
		if !inSeal[child.RecordHash] {
			result.Triumphs = append(result.Triumphs, m.triumph(child.RecordHash, "other", language))
		}
	}
	return result, nil
}

func fetchDefinitions[T any](ctx context.Context, path string) (map[uint32]T, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.bungie.net"+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := (&http.Client{Timeout: 5 * time.Minute}).Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d for %s", response.StatusCode, path)
	}
	var definitions map[uint32]T
	return definitions, json.NewDecoder(response.Body).Decode(&definitions)
}

func fetchSealManifest(ctx context.Context, paths map[string]string) (result sealManifest, err error) {
	if result.Nodes, err = fetchDefinitions[presentationNode](ctx, paths["DestinyPresentationNodeDefinition"]); err != nil {
		return
	}
	if result.Records, err = fetchDefinitions[triumphRecord](ctx, paths["DestinyRecordDefinition"]); err != nil {
		return
	}
	result.Objectives, err = fetchDefinitions[objectiveDefinition](ctx, paths["DestinyObjectiveDefinition"])
	return
}

// sealCatalogIncomplete is true after a seal is seeded and before any run has described it.
func sealCatalogIncomplete(ctx context.Context) (bool, error) {
	var incomplete bool
	err := postgres.DB.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM definitions.seal_definition d
		WHERE (SELECT COUNT(*) FROM definitions.seal_catalog c WHERE c.seal_key = d.key AND c.language = ANY($1)) < $2
	)`, pq.Array(sealLanguages), len(sealLanguages)).Scan(&incomplete)
	return incomplete, err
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

func saveSealCatalog(ctx context.Context) {
	seals, err := listSealDefinitions(ctx)
	if err != nil {
		logger.Warn("ERROR_LISTING_SEAL_DEFINITIONS", err, map[string]any{})
		return
	}
	if len(seals) == 0 {
		return
	}
	result, err := bungie.Client.GetDestinyManifest(ctx)
	if err != nil || result.Data == nil {
		logger.Warn("ERROR_GETTING_MANIFEST", err, map[string]any{})
		return
	}

	count := 0
	legacy := map[string]bool{}
	// English is first, which is what decides legacy for every language.
	for _, language := range sealLanguages {
		manifest, err := fetchSealManifest(ctx, result.Data.JsonWorldComponentContentPaths[language])
		if err != nil {
			logger.Warn("ERROR_FETCHING_SEAL_MANIFEST", err, map[string]any{"language": language})
			return
		}
		for _, seal := range seals {
			if language == "en" {
				legacy[seal.Key] = manifest.isLegacy(seal.NodeHash)
			}
			entry, err := manifest.entry(seal, language, legacy[seal.Key])
			if err != nil {
				logger.Warn("ERROR_BUILDING_SEAL", err, map[string]any{logging.NAME: seal.Key, "language": language})
				continue
			}
			triumphs, err := json.Marshal(entry.Triumphs)
			if err != nil {
				logger.Warn("ERROR_ENCODING_SEAL", err, map[string]any{logging.NAME: seal.Key})
				continue
			}
			_, err = postgres.DB.ExecContext(ctx, `INSERT INTO definitions.seal_catalog
				(seal_key, language, record_hash, title, icon_path, is_legacy, triumphs)
				VALUES ($1, $2, $3::bigint, $4, $5, $6, $7::jsonb)
				ON CONFLICT (seal_key, language) DO UPDATE SET
				record_hash = EXCLUDED.record_hash,
				title = EXCLUDED.title,
				icon_path = EXCLUDED.icon_path,
				is_legacy = EXCLUDED.is_legacy,
				triumphs = EXCLUDED.triumphs`,
				seal.Key, language, entry.RecordHash, entry.Title, entry.Icon, entry.Legacy, string(triumphs))
			if err != nil {
				logger.Warn("ERROR_SAVING_SEAL", err, map[string]any{logging.NAME: seal.Key})
				continue
			}
			count++
		}
	}

	logger.Info("DEFINITIONS_SAVED", map[string]any{
		logging.TABLE:  "seal_catalog",
		logging.STATUS: "complete",
		logging.COUNT:  count,
	})
}
