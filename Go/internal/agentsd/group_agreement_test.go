package agentsd

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The daemon's Group gives the heading AgentGroup gives on every row of the agreement table
// (#8228, #8323): the folder's badge, the attention list and archive requests count by Group,
// and the sidebar draws by AgentGroup, so a row where they differ is a session counted under one
// heading and drawn under another. StatusAgreementTests writes the table from Swift.
func TestGroupAgreesWithAgentGroup(t *testing.T) {
	t.Parallel()

	b, err := os.ReadFile("../../../Packages/AgentsKit/Tests/AgentsKitTests/Fixtures/web/status/agreement.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Columns []string `json:"columns"`
		Parts   struct {
			Base             map[string]json.RawMessage `json:"base"`
			Report           map[string]json.RawMessage `json:"report"`
			EventWait        map[string]json.RawMessage `json:"eventWait"`
			ContinueWhenBack json.RawMessage            `json:"continueWhenBack"`
		} `json:"parts"`
		Rows [][]json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(b, &table); err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, c := range table.Columns {
		col[c] = i
	}
	for _, c := range []string{"state", "report", "outcomeAsked", "eventWait", "endedReason", "allowance", "group"} {
		if _, ok := col[c]; !ok {
			t.Fatalf("agreement.json has no %q column", c)
		}
	}
	str := func(raw json.RawMessage) string {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	if len(table.Rows) == 0 {
		t.Fatal("agreement.json has no rows")
	}
	wrong := 0
	for _, row := range table.Rows {
		fields := map[string]json.RawMessage{}
		for k, v := range table.Parts.Base {
			fields[k] = v
		}
		fields["state"] = row[col["state"]]
		fields["outcomeAsked"] = row[col["outcomeAsked"]]
		set := func(key string, v json.RawMessage) {
			if v != nil && string(v) != "null" {
				fields[key] = v
			}
		}
		set("report", table.Parts.Report[str(row[col["report"]])])
		set("eventWait", table.Parts.EventWait[str(row[col["eventWait"]])])
		set("endedReason", row[col["endedReason"]])
		if string(row[col["allowance"]]) == "true" {
			set("continueWhenBack", table.Parts.ContinueWhenBack)
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		var a wire.Agent
		if err := json.Unmarshal(raw, &a); err != nil {
			t.Fatalf("row %s: %v", rowString(row), err)
		}
		if got, want := Group(&a), str(row[col["group"]]); got != want {
			wrong++
			if wrong <= 20 {
				t.Errorf("row %s: Group() = %s, AgentGroup = %s", rowString(row), got, want)
			}
		}
	}
	if wrong > 20 {
		t.Errorf("and %d more rows", wrong-20)
	}
}

func rowString(row []json.RawMessage) string {
	b, err := json.Marshal(row)
	if err != nil {
		return fmt.Sprint(row)
	}
	return string(b)
}
