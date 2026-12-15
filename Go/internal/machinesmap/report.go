// Package machinesmap validates and projects live Machines map reports.
package machinesmap

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

const (
	ReportBytes = 16 << 10
	PageBytes   = 512 << 10
	StaleAfter  = 45 * time.Second
	ExpireAfter = 2 * time.Minute
	safeInteger = 1<<53 - 1
)

var errInvalidReport = errors.New("invalid Machines map report")
var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func Decode(raw json.RawMessage, now time.Time) (wire.MachineMapReport, error) {
	var report wire.MachineMapReport
	if len(raw) > ReportBytes {
		return report, errInvalidReport
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil || !validReport(report, now) {
		return wire.MachineMapReport{}, errInvalidReport
	}
	return report, nil
}

func validReport(r wire.MachineMapReport, now time.Time) bool {
	start, end := r.IntervalStart.Time(), r.IntervalEnd.Time()
	elapsed := time.Duration(r.ElapsedMs) * time.Millisecond
	if r.Seq <= 0 || r.Seq > safeInteger || r.ElapsedMs < 19000 || r.ElapsedMs > 21000 ||
		start.IsZero() || start.After(end) || end.Sub(start) < elapsed-time.Second || end.Sub(start) > elapsed+time.Second ||
		!end.After(now.Add(-ExpireAfter)) || end.After(now.Add(30*time.Second)) {
		return false
	}
	if a := r.Activity; a != nil {
		at := a.ObservedAt.Time()
		if at.Before(start) || at.After(end) || !validCounts(a.Working, a.Waiting, a.ActiveTools, a.BuildLeases) {
			return false
		}
	}
	return r.Traffic == nil || validTraffic(r.Traffic)
}

func validTraffic(t *wire.MachineMapTraffic) bool {
	if t.Destinations == nil || len(t.Destinations) > 32 ||
		!validCoverage(t.Calls) || !validCoverage(t.Bytes) || !validCoverage(t.Sockets) {
		return false
	}
	seen := make(map[string]bool, len(t.Destinations))
	for i := range t.Destinations {
		d := &t.Destinations[i]
		if !NormalizeDestination(d) || !validMetrics(t, d.Calls, d.SentBytes, d.ReceivedBytes, d.SocketObserved) {
			return false
		}
		key := string(d.Kind) + ":" + d.Address
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	if o := t.Other; o != nil {
		return t.Truncated && validMetrics(t, o.Calls, o.SentBytes, o.ReceivedBytes, o.SocketObserved)
	}
	return true
}

func validCoverage(c wire.MachineMapCoverage) bool {
	switch c {
	case wire.MachineMapCoverageComplete, wire.MachineMapCoveragePartial, wire.MachineMapCoverageUnavailable:
		return true
	default:
		return false
	}
}

func validMetrics(t *wire.MachineMapTraffic, calls, sent, received *int64, socket *bool) bool {
	return (calls != nil || sent != nil || received != nil || socket != nil && *socket) &&
		validCounts(calls, sent, received) &&
		(calls == nil || t.Calls != wire.MachineMapCoverageUnavailable) &&
		(sent == nil && received == nil || t.Bytes != wire.MachineMapCoverageUnavailable) &&
		(socket == nil || *socket && t.Sockets != wire.MachineMapCoverageUnavailable)
}

func validCounts(counts ...*int64) bool {
	for _, n := range counts {
		if n != nil && (*n < 0 || *n > safeInteger) {
			return false
		}
	}
	return true
}

// NormalizeDestination validates a destination key and puts it in canonical form.
func NormalizeDestination(d *wire.MachineMapDestination) bool {
	switch d.Kind {
	case "ip":
		ip, err := netip.ParseAddr(d.Address)
		if err != nil || ip.Zone() != "" {
			return false
		}
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsUnspecified() {
			return false
		}
		d.Address = ip.String()
	case "hostname":
		name := strings.ToLower(strings.TrimSuffix(d.Address, "."))
		if len(name) > 253 || name == "localhost" || strings.HasSuffix(name, ".localhost") {
			return false
		}
		if _, err := netip.ParseAddr(name); err == nil {
			return false
		}
		for _, l := range strings.Split(name, ".") {
			if !label.MatchString(l) {
				return false
			}
		}
		d.Address = name
	default:
		return false
	}
	return true
}

// Latest is an immutable report with the time this receiver accepted it.
type Latest struct {
	Report   wire.MachineMapReport
	Received time.Time
}

func (l Latest) Apply(row *wire.MachineMapRow, now time.Time) {
	switch age := now.Sub(l.Received); {
	case age >= ExpireAfter:
		row.ReportState = wire.MachineMapReportStateExpired
		row.ReceivedAt, row.Report = nil, nil
	case age >= StaleAfter:
		row.ReportState = wire.MachineMapReportStateStale
	default:
		row.ReportState = wire.MachineMapReportStateCurrent
	}
	if row.ReportState != wire.MachineMapReportStateExpired {
		row.ReceivedAt = new(wire.DateOf(l.Received))
		row.Report = &l.Report
	}
}
