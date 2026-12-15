package wire

import "encoding/json"

// MarshalJSON keeps an empty runtimes list. The generated field omits a nil or empty
// slice, and the installer reads an absent list as Claude and Codex (#8247). The receiver is
// a value because the wire's encoder marshals the value: a pointer receiver would be
// skipped, and the list would be lost.
//
//nolint:gocritic // hugeParam: the encoder finds a method on the value, not on its address.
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
