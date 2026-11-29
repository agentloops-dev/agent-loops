package wire

import "fmt"

// ValidateAutoSelection checks the bounded settings shared by the control plane and host.
func ValidateAutoSelection(mode *AutoSelectionMode, weights map[string]int64) error {
	if mode != nil && *mode != AutoSelectionModeOrdered && *mode != AutoSelectionModeWeighted {
		return fmt.Errorf("Auto selection must be ordered or weighted")
	}
	if len(weights) > 64 {
		return fmt.Errorf("Auto can store at most 64 runtime weights")
	}
	for id, weight := range weights {
		if id == "" || id == "auto" || len(id) > 64 {
			return fmt.Errorf("Invalid runtime ID for an Auto weight")
		}
		if weight < 0 || weight > 100 {
			return fmt.Errorf("Auto weights must be from 0 to 100")
		}
	}
	return nil
}
