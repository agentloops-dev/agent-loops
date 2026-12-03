package wire

import "encoding/json"

// MarshalJSON keeps an empty runtimes list. The generated field omits a nil or empty
// slice, and the installer reads an absent list as Claude and Codex (#8247).
func (w MachineSetupWork) MarshalJSON() ([]byte, error) {
	type plain MachineSetupWork
	raw, err := json.Marshal(plain(w))
	if err != nil || w.Runtimes == nil || len(w.Runtimes) > 0 {
		return raw, err
	}
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' {
		return raw, err
	}
	if len(raw) == 2 {
		return []byte(`{"runtimes":[]}`), nil
	}
	out := make([]byte, 0, len(raw)+14)
	out = append(out, raw[:len(raw)-1]...)
	out = append(out, `,"runtimes":[]}`...)
	return out, nil
}
