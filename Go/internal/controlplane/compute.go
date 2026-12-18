package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Compute spend (#5525, spec #5519 question 6): a machine's hour at its provider's list
// price, beside the AI spend that machines send. The control plane banks it, because it
// already lists the providers on the machines that carry them (no credential here,
// Principles 5 and 6). Each hour that ended, a priced machine gets a meter, then the hour
// is split over the work that ran on the machine by working time, from the machine's own
// usage of that hour; the part with no work is idle. The lines go beside the machine's
// usage, under the same hours and days and the same bounds and sweep:
// v1/usage/hours/<hour>/<host>~compute.json and v1/usage/days/<day>/<host>~compute.json.
// Only the control plane writes them; a machine's send never replaces them.
const (
	computeSuffix = "~compute"
	// computeEvery is how often the meters and splits are looked at, as providers are listed.
	computeEvery = 5 * time.Minute
	// hoursPerMonth turns a price a month into one an hour: 730, a year's hours over twelve.
	hoursPerMonth = 730
)

// computeMeter is what a machine's hour costs, as its provider's list said when the hour
// ended. The hour's rows are split from it again until its usage has come in.
type computeMeter struct {
	Provider  string            `json:"provider"`
	Workspace string            `json:"workspace"`
	Price     wire.MachinePrice `json:"price"`
}

type storedCompute struct {
	Rows  []wire.UsageRollupRow `json:"rows"`
	At    records.Stamp         `json:"at"`
	Meter *computeMeter         `json:"meter,omitempty"`
}

func computeKey(prefix, at, host string) string {
	return prefix + at + "/" + strings.ToLower(host) + computeSuffix + ".json"
}

// startCompute banks compute spend while the control plane serves.
func (s *Service) startCompute() {
	go func() {
		t := time.NewTicker(computeEvery)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				if s.phase.now() == phaseServing {
					if err := s.bankCompute(context.Background(), time.Now()); err != nil {
						s.log("compute spend: " + err.Error())
					}
				}
			}
		}
	}()
}

// bankCompute meters the hour that ended for each priced machine, then splits it and the
// hour before again (a machine sends an hour's usage after it ends), and adds up their days.
// Every write is the same from any copy, so two copies at once do no harm.
func (s *Service) bankCompute(ctx context.Context, now time.Time) error {
	if s.providers == nil {
		return nil
	}
	ended := now.UTC().Truncate(time.Hour).Add(-time.Hour)
	if err := s.meterCompute(ctx, ended.Format(usageHourLayout), s.providers.Priced(), now); err != nil {
		return err
	}
	days := map[string]bool{}
	for _, hour := range []time.Time{ended.Add(-time.Hour), ended} {
		changed, err := s.splitComputeHour(ctx, hour.Format(usageHourLayout), now)
		if err != nil {
			return err
		}
		if changed {
			days[hour.Format(usageDayLayout)] = true
		}
	}
	for _, day := range slices.Sorted(maps.Keys(days)) {
		if err := s.rollComputeDay(ctx, day, now); err != nil {
			return err
		}
	}
	return nil
}

// meterCompute writes a meter for each machine of priced that has none for hour: one that
// is billed while it runs only when it runs now. A machine with two priced workspaces
// takes the first.
func (s *Service) meterCompute(ctx context.Context, hour string, priced []providers.PricedMachine, now time.Time) error {
	keys, err := s.cfg.Store.List(ctx, usageHoursPrefix+hour+"/")
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, k := range keys {
		have[k.Key] = true
	}
	for _, m := range priced {
		key := computeKey(usageHoursPrefix, hour, m.Host)
		if have[key] || (m.Price.While == "running" && !m.Running) {
			continue
		}
		have[key] = true
		data, err := records.Encode(storedCompute{Rows: []wire.UsageRollupRow{}, At: records.At(now),
			Meter: &computeMeter{Provider: m.Provider, Workspace: m.Workspace, Price: m.Price}})
		if err != nil {
			return err
		}
		if _, err := s.cfg.Store.Put(ctx, key, data, store.Absent); err != nil && !isConflict(err) {
			return err
		}
	}
	return nil
}

// splitComputeHour splits each metered machine's hour over its usage of that hour, and
// says whether any rows changed.
func (s *Service) splitComputeHour(ctx context.Context, hour string, now time.Time) (bool, error) {
	prefix := usageHoursPrefix + hour + "/"
	keys, err := s.cfg.Store.List(ctx, prefix)
	if err != nil {
		return false, err
	}
	projects := s.reportProjects(ctx)
	changed := false
	for _, k := range keys {
		host, ok := strings.CutSuffix(strings.TrimPrefix(k.Key, prefix), computeSuffix+".json")
		if !ok {
			continue
		}
		obj, err := s.cfg.Store.Get(ctx, k.Key)
		if err != nil || obj == nil {
			continue
		}
		var stored storedCompute
		if json.Unmarshal(obj.Data, &stored) != nil || stored.Meter == nil {
			continue
		}
		var usage storedUsage
		if used, err := s.cfg.Store.Get(ctx, usageKey(usageHoursPrefix, hour, host)); err == nil && used != nil {
			_ = json.Unmarshal(used.Data, &usage)
		}
		folders := projects[host]
		rows := computeRows(stored.Meter.Price, usage.Rows, func(folder string) string {
			if p := folders[folder]; p != nil {
				return p.ID
			}
			return ""
		})
		if sameRows(rows, stored.Rows) {
			continue
		}
		stored.Rows, stored.At = rows, records.At(now)
		data, err := records.Encode(stored)
		if err != nil {
			return changed, err
		}
		if _, err := s.cfg.Store.Put(ctx, k.Key, data, store.Matching(obj.ETag)); err != nil && !isConflict(err) {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// rollComputeDay writes each machine's compute day as the sum of its compute hours.
func (s *Service) rollComputeDay(ctx context.Context, day string, now time.Time) error {
	keys, err := s.cfg.Store.List(ctx, usageHoursPrefix+day)
	if err != nil {
		return err
	}
	byHost := map[string][]wire.UsageRollupRow{}
	for _, k := range keys {
		at, file, _ := strings.Cut(strings.TrimPrefix(k.Key, usageHoursPrefix), "/")
		host, ok := strings.CutSuffix(file, computeSuffix+".json")
		if !ok || !strings.HasPrefix(at, day+"T") {
			continue
		}
		obj, err := s.cfg.Store.Get(ctx, k.Key)
		if err != nil || obj == nil {
			continue
		}
		var stored storedCompute
		if json.Unmarshal(obj.Data, &stored) == nil {
			byHost[host] = append(byHost[host], stored.Rows...)
		}
	}
	for _, host := range slices.Sorted(maps.Keys(byHost)) {
		key := computeKey(usageDaysPrefix, day, host)
		rows := mergeComputeRows(byHost[host])
		when := store.Absent
		if obj, err := s.cfg.Store.Get(ctx, key); err == nil && obj != nil {
			var stored storedCompute
			if json.Unmarshal(obj.Data, &stored) == nil && sameRows(rows, stored.Rows) {
				continue
			}
			when = store.Matching(obj.ETag)
		}
		data, err := records.Encode(storedCompute{Rows: rows, At: records.At(now)})
		if err != nil {
			return err
		}
		if _, err := s.cfg.Store.Put(ctx, key, data, when); err != nil && !isConflict(err) {
			return err
		}
	}
	return nil
}

// computeRows is a metered hour split over the machine's usage rows of that hour: each
// row's working time over the hour (or over all the working time, when parallel agents
// worked more than an hour) takes that part of the price, with the row's work; the rest is
// idle. Idle takes the project when all the work was in one, and otherwise none, so the
// allocation key spreads it (spec #5519 question 3). A row with no charge, from a machine
// before #5531, is direct work of its folder's project.
func computeRows(price wire.MachinePrice, usage []wire.UsageRollupRow, projectOf func(folder string) string) []wire.UsageRollupRow {
	hourly := price.Amount
	if price.Per == "month" {
		hourly /= hoursPerMonth
	}
	working := 0.0
	for i := range usage {
		r := &usage[i]
		if r.WorkingSeconds > 0 && !isCompute(r.Charge) {
			working += r.WorkingSeconds
		}
	}
	whole := max(working, time.Hour.Seconds())
	var rows []wire.UsageRollupRow
	spent := 0.0
	projects := map[string]bool{}
	for i := range usage {
		r := &usage[i]
		if r.WorkingSeconds <= 0 || isCompute(r.Charge) {
			continue
		}
		charge := wire.ChargeWork{Project: projectOf(r.Folder), Method: wire.ChargeMethodDirect}
		if r.Charge != nil {
			charge = *r.Charge
			charge.Account, charge.Model = nil, nil
		}
		charge.Kind = new(wire.ChargeKindCompute)
		part := hourly * r.WorkingSeconds / whole
		spent += part
		projects[charge.Project] = true
		rows = append(rows, computeRow(r.Folder, charge, price.Currency, part))
	}
	if idle := hourly - spent; idle > hourly*1e-9 {
		charge := wire.ChargeWork{Method: wire.ChargeMethodIdle, Kind: new(wire.ChargeKindCompute)}
		if len(projects) == 1 {
			for p := range projects {
				charge.Project = p
			}
		}
		rows = append(rows, computeRow("", charge, price.Currency, idle))
	}
	return mergeComputeRows(rows)
}

func computeRow(folder string, charge wire.ChargeWork, currency string, amount float64) wire.UsageRollupRow { //nolint:gocritic // hugeParam: its result points into its copy
	return wire.UsageRollupRow{Folder: folder, Charge: &charge, Cost: map[string]float64{currency: amount}}
}

func isCompute(c *wire.ChargeWork) bool {
	return c != nil && c.Kind != nil && *c.Kind == wire.ChargeKindCompute
}

// mergeComputeRows adds up rows of the same folder and work, in a stable order.
func mergeComputeRows(rows []wire.UsageRollupRow) []wire.UsageRollupRow {
	byKey := map[string]*wire.UsageRollupRow{}
	for _, r := range rows { //nolint:gocritic // rangeValCopy: the loop changes its own copy, not the list
		charge, _ := json.Marshal(r.Charge)
		key := r.Folder + "\x00" + string(charge)
		if m := byKey[key]; m != nil {
			for currency, amount := range r.Cost {
				m.Cost[currency] += amount
			}
			continue
		}
		r.Cost = maps.Clone(r.Cost)
		byKey[key] = &r
	}
	out := make([]wire.UsageRollupRow, 0, len(byKey))
	for _, key := range slices.Sorted(maps.Keys(byKey)) {
		out = append(out, *byKey[key])
	}
	return out
}

func sameRows(a, b []wire.UsageRollupRow) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
