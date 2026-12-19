package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/chargetransfer"
	"github.com/opencost/opencost/core/pkg/model/pb"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestCustomCostsUseTheRequestedWindows(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 25, 13, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v1/read/reports" || q.Get("report") != "charges" || q.Get("resolution") != "hour" ||
			q.Get("start") != start.Format(time.RFC3339) || q.Get("end") != end.Format(time.RFC3339) ||
			q.Get("currency") != "USD" || r.Header.Get("Authorization") != "Bearer agread_test" {
			t.Error("unexpected request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(chargetransfer.Report{Currency: "USD", Charges: []chargetransfer.Charge{{
			PeriodStart: start.Add(time.Hour), PeriodEnd: end,
			Kind: "ai", Category: "Usage", Basis: "estimated", Service: "claude",
			EffectiveCost: 1.25, ListCost: 1.25, Tags: map[string]string{
				"x_Project": "shop", "x_Feature": "cost", "x_Epic": "example#12", "x_CostCentre": "finance",
			},
		}}})
	}))
	defer server.Close()
	source := costSource{
		config: config{URL: server.URL + "/v1/read/reports", Token: "agread_test", Currency: "USD"},
		client: server.Client(), limiter: rate.NewLimiter(rate.Inf, 1),
	}
	got := source.GetCustomCosts(&pb.CustomCostRequest{
		Start: timestamppb.New(start), End: timestamppb.New(end.Add(-time.Minute)), Resolution: durationpb.New(time.Hour),
	})
	if len(got) != 2 || len(got[0].Costs) != 0 || len(got[1].Costs) != 1 || !got[1].End.AsTime().Equal(end) {
		t.Fatalf("unexpected windows: %v", got)
	}
	cost := got[1].Costs[0]
	if cost.GetBilledCost() != 0 || cost.GetListCost() != 1.25 || cost.GetExtendedAttributes().GetEffectiveCost() != 1.25 ||
		cost.Labels["x_Project"] != "shop" || cost.Labels["x_Feature"] != "cost" ||
		cost.Labels["x_Epic"] != "example#12" || cost.Labels["x_CostCentre"] != "finance" ||
		cost.Labels["x_Kind"] != "ai" || cost.Labels["x_Basis"] != "estimated" {
		t.Fatalf("unexpected custom cost: %v", cost)
	}
}

// Compute work and idle compute of the same allocation are two resources in the Compute
// category (#8671).
func TestComputeLinesAreComputeAndIdleStaysApart(t *testing.T) {
	t.Parallel()
	tags := map[string]string{"x_Project": "shop", "x_Feature": "", "x_Epic": "", "x_CostCentre": ""}
	work := customCost(&chargetransfer.Charge{Kind: "compute", Category: "Usage", Basis: "list-price", Service: "compute",
		ListCost: 0.018, EffectiveCost: 0.018, Tags: tags})
	idle := customCost(&chargetransfer.Charge{Kind: "compute", Category: "Usage", Basis: "idle", Service: "compute",
		ListCost: 0.018, EffectiveCost: 0.018, Tags: tags})
	if work.GetResourceType() != "compute" || work.GetExtendedAttributes().GetServiceCategory() != "Compute" ||
		work.GetListCost() != 0.018 || work.GetBilledCost() != 0 || work.Labels["x_Basis"] != "list-price" {
		t.Fatalf("unexpected compute cost: %v", work)
	}
	if idle.GetResourceName() == work.GetResourceName() || idle.Labels["x_Basis"] != "idle" {
		t.Fatalf("idle compute shares the work's resource: %q", idle.GetResourceName())
	}
}
