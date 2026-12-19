package awsconnect

// SetupAsk names the exact instance the carrier must read before it uses SSH.
type SetupAsk struct {
	Instance    string `json:"instance"`
	Generation  int    `json:"generation"`
	Trust       string `json:"trust,omitempty"`
	Destination string `json:"destination,omitempty"`
	KnownHosts  string `json:"knownHosts,omitempty"`
	HostCode    string `json:"hostCode,omitempty"`
}

// SetupResult carries the host-key check and a typed reason if the step cannot proceed.
type SetupResult struct {
	Destination string `json:"destination,omitempty"`
	KnownHosts  string `json:"knownHosts,omitempty"`
	NeedsTrust  string `json:"needsTrust,omitempty"`
	Code        string `json:"code,omitempty"`
	Problem     string `json:"problem,omitempty"`
}

// SetupInstance accepts only the exact tagged EBS instance in the expected generation.
func (s *Status) SetupInstance(id string, generation int) (Instance, SetupResult) {
	if s.Code != "" {
		return Instance{}, SetupResult{Code: s.Code, Problem: s.Problem}
	}
	if s.Generation != generation {
		return Instance{}, SetupResult{Code: Expired, Problem: "The AWS connection changed. Refresh the provider."}
	}
	for _, lost := range s.Untagged {
		if lost == id {
			return Instance{}, SetupResult{Code: TagRemoved, Problem: "The instance no longer has the provider's tag."}
		}
	}
	if len(s.Instances) != 1 || s.Instances[0].ID != id {
		return Instance{}, SetupResult{Code: Missing, Problem: "AWS did not show the instance. Refresh the provider."}
	}
	in := s.Instances[0]
	if in.RootDevice != "ebs" {
		return Instance{}, SetupResult{Code: InstanceStore, Problem: "Set-up requires an EBS root device."}
	}
	return in, SetupResult{}
}
