package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/chargetransfer"
	"github.com/google/uuid"
	"github.com/opencost/opencost/core/pkg/model/pb"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type costSource struct {
	config  config
	client  *http.Client
	limiter *rate.Limiter
}

func (s *costSource) GetCustomCosts(request *pb.CustomCostRequest) []*pb.CustomCostResponse {
	failure := func(message string) []*pb.CustomCostResponse {
		return []*pb.CustomCostResponse{{Domain: domain, Errors: []string{message}}}
	}
	if request.GetStart().CheckValid() != nil || request.GetEnd().CheckValid() != nil {
		return failure("OpenCost must supply a start and end time.")
	}
	step := request.GetResolution().AsDuration()
	var resolution string
	switch step { //nolint:exhaustive // only hourly and daily windows; default refuses the rest
	case time.Hour:
		resolution = "hour"
	case 24 * time.Hour:
		resolution = "day"
	default:
		return failure("Agent Loops supports hourly and daily windows.")
	}
	start, end := request.GetStart().AsTime(), request.GetEnd().AsTime()
	if !start.Before(end) || !start.Equal(start.Truncate(step)) {
		return failure("The request must start on a UTC report boundary and end after it.")
	}
	// OpenCost can request through the current instant. Reports reads whole buckets,
	// including usage so far in the current bucket.
	end = end.Add(-time.Nanosecond).Truncate(step).Add(step)
	if end.Sub(start) > 400*24*time.Hour {
		return failure("The request can cover at most 400 days.")
	}
	report, err := s.fetch(start, end, resolution)
	if err != nil {
		return failure(err.Error())
	}
	responses := make([]*pb.CustomCostResponse, int(end.Sub(start)/step))
	for i := range responses {
		at := start.Add(time.Duration(i) * step)
		responses[i] = &pb.CustomCostResponse{
			Domain: domain, CostSource: "Agent spend", Version: "v1", Currency: report.Currency,
			Start: timestamppb.New(at), End: timestamppb.New(at.Add(step)),
		}
	}
	for i := range report.Charges {
		line := &report.Charges[i]
		offset := line.PeriodStart.Sub(start)
		if offset < 0 || !line.PeriodStart.Before(end) || offset%step != 0 ||
			!line.PeriodEnd.Equal(line.PeriodStart.Add(step)) {
			return failure("The Read API returned a charge outside the requested report periods.")
		}
		response := responses[int(offset/step)]
		response.Costs = append(response.Costs, customCost(line))
	}
	return responses
}

func (s *costSource) fetch(start, end time.Time, resolution string) (chargetransfer.Report, error) {
	var report chargetransfer.Report
	query := url.Values{
		"report": {"charges"}, "start": {start.Format(time.RFC3339)}, "end": {end.Format(time.RFC3339)},
		"resolution": {resolution}, "currency": {s.config.Currency},
	}
	req, err := http.NewRequest(http.MethodGet, s.config.URL+"?"+query.Encode(), nil)
	if err != nil {
		return report, errors.New("the Read API URL is invalid")
	}
	req.Header.Set("Authorization", "Bearer "+s.config.Token)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := s.limiter.Wait(ctx); err != nil {
		return report, errors.New("timed out waiting for the Agent Loops Read API rate limit")
	}
	resp, err := s.client.Do(req.WithContext(ctx))
	if err != nil {
		return report, errors.New("could not reach the Agent Loops Read API")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return report, fmt.Errorf("the Agent Loops Read API returned HTTP %d", resp.StatusCode)
	}
	const maxReportBytes = 32 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReportBytes+1))
	if err != nil {
		return report, errors.New("could not read the Agent Loops charge report")
	}
	if len(data) > maxReportBytes {
		return report, errors.New("the charge report exceeds 32 MiB; reduce the OpenCost query window")
	}
	if json.Unmarshal(data, &report) != nil || report.Currency != s.config.Currency || report.Charges == nil {
		return report, fmt.Errorf("the Read API did not return a charge report for %s", s.config.Currency)
	}
	return report, nil
}

func customCost(line *chargetransfer.Charge) *pb.CustomCost {
	tags := make(map[string]string, len(line.Tags)+2)
	maps.Copy(tags, line.Tags)
	tags["x_Kind"], tags["x_Basis"] = line.Kind, line.Basis
	resource := line.Service
	if line.Model != "" {
		resource = line.Model
	}
	// OpenCost's custom-cost query exposes ResourceName but drops the FOCUS labels.
	// Include the allocation there so separate charge groups stay visible in that query.
	// Idle seat and compute time stays its own resource, apart from the work of the same allocation.
	if line.Basis == "idle" {
		resource += " idle"
	}
	resource = fmt.Sprintf("%s | project=%q | feature=%q | epic=%q | cost centre=%q",
		resource, tags["x_Project"], tags["x_Feature"], tags["x_Epic"], tags["x_CostCentre"])
	attrs := &pb.CustomCostExtendedAttributes{
		ServiceName: &line.Service, EffectiveCost: new(float32(line.EffectiveCost)),
	}
	switch line.Kind {
	case "ai":
		attrs.ServiceCategory = new("AI and Machine Learning")
	case "compute":
		attrs.ServiceCategory = new("Compute")
	}
	if line.Model != "" {
		attrs.SkuId = &line.Model
	}
	if line.Account != "" {
		attrs.SubAccountId = &line.Account
	}
	return &pb.CustomCost{
		Id: uuid.NewString(), ChargeCategory: line.Category, ResourceType: line.Kind,
		Description: "Agent Loops " + line.Kind + " spend", ResourceName: resource,
		BilledCost: float32(line.BilledCost), ListCost: float32(line.ListCost),
		Labels: tags, ExtendedAttributes: attrs,
	}
}
