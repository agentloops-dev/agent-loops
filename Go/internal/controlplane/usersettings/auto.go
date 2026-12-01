package usersettings

import (
	"encoding/json"
	"fmt"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// editAutoPart keeps fields a legacy client cannot read, and checks the revision
// before applying a selection patch. It runs inside the store's conditional write.
func editAutoPart(had, value json.RawMessage, expected *int64) (json.RawMessage, *wire.AutoSettings, error) {
	fields := map[string]json.RawMessage{}
	if len(had) > 0 {
		if err := json.Unmarshal(had, &fields); err != nil {
			return nil, nil, err
		}
	}
	var revision int64
	if raw := fields["selectionRevision"]; raw != nil {
		if err := json.Unmarshal(raw, &revision); err != nil {
			return nil, nil, err
		}
	}
	var edit map[string]json.RawMessage
	if err := json.Unmarshal(value, &edit); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid Auto settings", ErrInvalid)
	}

	if expected == nil {
		retainAutoSelection(fields, edit)
		fields = edit
	} else {
		if revision != *expected {
			return nil, nil, fmt.Errorf("%w: Auto settings changed", ErrInvalid)
		}
		if err := applySelectionPatch(fields, edit); err != nil {
			return nil, nil, err
		}
		ensureAutoLists(fields)
	}

	next, err := json.Marshal(fields)
	if err != nil {
		return nil, nil, err
	}
	if (expected != nil || revision != 0) && string(canonical(had)) != string(canonical(next)) {
		fields["selectionRevision"] = fmt.Appendf(nil, "%d", revision+1)
		next, err = json.Marshal(fields)
		if err != nil {
			return nil, nil, err
		}
	}
	if expected == nil {
		return canonical(next), nil, nil
	}
	var saved wire.AutoSettings
	if err := json.Unmarshal(next, &saved); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid Auto settings", ErrInvalid)
	}
	return canonical(next), &saved, nil
}

// The legacy write replaces the settings it knows. Keep the selection fields on record.
func retainAutoSelection(had, edit map[string]json.RawMessage) {
	for _, name := range []string{"selectionMode", "weights", "selectionRevision", "allowanceContinuation"} {
		delete(edit, name)
		if raw := had[name]; raw != nil {
			edit[name] = raw
		}
	}
}

func ensureAutoLists(fields map[string]json.RawMessage) {
	for _, name := range []string{"order", "excluded", "overrides"} {
		if fields[name] == nil {
			fields[name] = json.RawMessage("[]")
		}
	}
}

func applySelectionPatch(fields, edit map[string]json.RawMessage) error {
	if raw, changed := edit["allowanceContinuation"]; changed {
		var choice wire.AllowanceContinuation
		if err := json.Unmarshal(raw, &choice); err != nil || !wire.ValidAllowanceContinuation(choice) {
			return fmt.Errorf("%w: invalid allowance continuation", ErrInvalid)
		}
		fields["allowanceContinuation"] = raw
	}
	weights := map[string]int64{}
	if raw := fields["weights"]; raw != nil {
		if err := json.Unmarshal(raw, &weights); err != nil {
			return err
		}
		if weights == nil {
			weights = map[string]int64{}
		}
	}
	var mode *wire.AutoSelectionMode
	if raw, changed := edit["selectionMode"]; changed {
		if err := json.Unmarshal(raw, &mode); err != nil || mode == nil {
			return fmt.Errorf("%w: Auto selection must be ordered or weighted", ErrInvalid)
		}
		fields["selectionMode"] = raw
	}
	if raw, changed := edit["weights"]; changed {
		var patch map[string]*int64
		if err := json.Unmarshal(raw, &patch); err != nil || patch == nil {
			return fmt.Errorf("%w: Auto weights must be whole numbers", ErrInvalid)
		}
		for id, weight := range patch {
			// Check resets too, even if there is no weight to remove.
			value := int64(1)
			if weight != nil {
				value = *weight
			}
			if err := wire.ValidateAutoSelection(nil, map[string]int64{id: value}); err != nil {
				return fmt.Errorf("%w: %s", ErrInvalid, err)
			}
			if weight == nil {
				delete(weights, id)
			} else {
				weights[id] = value
			}
		}
		fields["weights"], _ = json.Marshal(weights)
	}
	if err := wire.ValidateAutoSelection(mode, weights); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	return nil
}
