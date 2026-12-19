package store

import (
	"encoding/json"
	"maps"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/diskjson"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Session labels were removed (#9844, #9848), and the ones on disk are deleted (Alex,
// 2026-12-18). The summaries' version went up with the removal, so Open reads every record
// in full once and finds them all.

// legacyLeadLabel is the label a lead had before the Lead persona (lead) said so.
const legacyLeadLabel = "lead"

// LegacyLabel is one session label as a record from before the removal kept it.
type LegacyLabel struct {
	Value   string                 `json:"value"`
	Owner   wire.SessionLabelOwner `json:"owner"`
	AddedAt wire.Date              `json:"addedAt"`
}

// legacyLabels is a record's labels, and whether it has the key at all. Labels it cannot read
// are none, and the key still goes.
func legacyLabels(record []byte) ([]LegacyLabel, bool) {
	var keys map[string]json.RawMessage
	if json.Unmarshal(record, &keys) != nil {
		return nil, false
	}
	raw, had := keys["labels"]
	if !had {
		return nil, false
	}
	var labels []LegacyLabel
	if diskjson.Unmarshal(raw, &labels) != nil {
		return nil, true
	}
	return labels, true
}

// holdLegacyLabels says whether a record's labels wait for the daemon: only those of a record
// whose refs were never made from its labels (#7935). The rest go when the record is saved.
func (s *Store) holdLegacyLabels(a *wire.Agent, labels []LegacyLabel) bool {
	if a.RefsRevision != nil || a.Purpose != nil || len(labels) == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.legacyLabels == nil {
		s.legacyLabels = map[wire.UUID][]LegacyLabel{}
	}
	s.legacyLabels[a.ID] = labels
	return true
}

// TakeLegacyLabels is each record's labels that wait for their refs to be made from them,
// once: a record not saved after this keeps them on disk for the next start.
func (s *Store) TakeLegacyLabels() map[wire.UUID][]LegacyLabel {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := maps.Clone(s.legacyLabels)
	s.legacyLabels = nil
	return out
}
