package agentsettings

import (
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The folder's value comes before yours, and yours before the default (#10659).
func TestTheFolderComesBeforeYoursAndYoursBeforeTheDefault(t *testing.T) {
	t.Parallel()

	off, allow := wire.ConnectorToolLevelOff, wire.ConnectorToolLevelAllow
	yours := &wire.AgentSettings{
		CommitTrailers: wire.CommitTrailers{"Cost": wire.CommitTrailerValueOn, "Model": wire.CommitTrailerValueOff},
		ConnectorTools: map[string]wire.ConnectorToolRule{"github": {Writes: &off, Tools: map[string]wire.ConnectorToolLevel{"get_issue": off}}},
	}
	folder := &wire.AgentSettings{
		CommitTrailers: wire.CommitTrailers{"Model": wire.CommitTrailerValueOn},
		ConnectorTools: map[string]wire.ConnectorToolRule{"github": {Tools: map[string]wire.ConnectorToolLevel{"create_issue": allow}}},
	}

	if on := TrailersOn(Pair{}); on["Cost"] || !on["Model"] || !on["Managed-by"] {
		t.Fatalf("the defaults: %v", on)
	}
	if on := TrailersOn(Pair{Folder: folder, Yours: yours}); !on["Cost"] || !on["Model"] {
		t.Fatalf("Cost is yours, Model the folder's: %v", on)
	}
	for _, c := range []struct {
		tool   string
		writes bool
		want   wire.ConnectorToolLevel
		from   From
	}{
		{"create_issue", true, allow, FromFolder},  // the folder's own level, over your writes switch
		{"delete_repo", true, off, FromYou},        // your writes switch
		{"get_issue", false, off, FromYou},         // your own level for a read
		{"list_issues", false, allow, FromDefault}, // a read nothing names
	} {
		if got, from := ToolLevel(Pair{Folder: folder, Yours: yours}, "github", c.tool, c.writes); got != c.want || from != c.from {
			t.Errorf("%s: %s from %s, want %s from %s", c.tool, got, from, c.want, c.from)
		}
	}
	if got, from := ToolLevel(Pair{}, "email", "send", true); got != wire.ConnectorToolLevelAsk || from != FromDefault {
		t.Errorf("a write nothing names: %s from %s", got, from)
	}
}

func TestValidateRefusesValuesOutOfRange(t *testing.T) {
	t.Parallel()

	zero, big := int64(0), int64(100000)
	for name, s := range map[string]wire.AgentSettings{
		"burst 0":       {NoticeLimits: &wire.NoticeLimitSettings{Burst: &zero}},
		"wait too long": {NoticeLimits: &wire.NoticeLimitSettings{WaitMinutes: &big}},
	} {
		if Validate(&s) == nil {
			t.Errorf("%s was valid", name)
		}
	}
	// The old session total is read and ignored (#10769), whatever its value.
	if err := Validate(&wire.AgentSettings{Helpers: &wire.HelperSettings{MostNotArchived: &zero}}); err != nil {
		t.Error(err)
	}
}
