package agentsd

import "testing"

func TestScratchUpdateRefusesStandardLaunchAgent(t *testing.T) {
	if _, err := ownLaunchAgentPrefix(t.TempDir(), standardLaunchAgent, 123, func() ([]byte, error) {
		t.Fatal("scratch host tried to look up the installed host's launch agent")
		return nil, nil
	}); err == nil {
		t.Fatal("scratch host accepted the installed host's launch agent")
	}
}

func TestUpdateChecksLaunchAgentPID(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name, output, want string
	}{
		{name: "inherited label", output: "job = {\n\tpid = 42\n}\n"},
		{name: "nested field", output: "job = {\n\tchild = {\n\t\tpid = 123\n\t}\n}\n"},
		{name: "own label", output: "job = {\n\tpid = 123\n}\n", want: "scratch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ownLaunchAgentPrefix(root, "scratch.daemon", 123, func() ([]byte, error) {
				return []byte(tc.output), nil
			})
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got prefix %q and error %v, want prefix %q", got, err, tc.want)
			}
		})
	}
}
