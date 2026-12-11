// Temporary CI timing check for a change to the wire package (#9443).
package wire

import "errors"

// ValidateAutoSelection checks the bounded settings shared by the control plane and host.
func ValidateAutoSelection(mode *AutoSelectionMode, weights map[string]int64) error {
	if mode != nil && *mode != AutoSelectionModeOrdered && *mode != AutoSelectionModeWeighted {
		return errors.New("auto selection must be ordered or weighted")
	}
	if len(weights) > 64 {
		return errors.New("auto can store at most 64 runtime weights")
	}
	for id, weight := range weights {
		if id == "" || id == "auto" || len(id) > 64 {
			return errors.New("invalid runtime ID for an Auto weight")
		}
		if weight < 0 || weight > 100 {
			return errors.New("auto weights must be from 0 to 100")
		}
	}
	return nil
}

// ValidAllowanceContinuation reports if a saved continuation choice is supported.
func ValidAllowanceContinuation(choice AllowanceContinuation) bool {
	switch choice {
	case AllowanceContinuationOff, AllowanceContinuationWhenBack, AllowanceContinuationNewSession:
		return true
	default:
		return false
	}
}
