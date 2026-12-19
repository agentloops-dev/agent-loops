package spendreport

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// The monthly statement (#5526, spec #5519 question 5): a month of a scope's spend, or of one
// cost centre's, for finance. The figures add up by what was bought and by work; the lines go
// out as a FOCUS 1.3 Cost and Usage dataset, written with encoding/csv (no Go FOCUS library
// was found). It is made when asked and kept nowhere (Principle 7).

// FOCUSVersion is the FOCUS version of the statement's CSV. Its columns are checked with the
// FinOps Foundation's validator (TestStatementFOCUSValidator).
const FOCUSVersion = "1.3"

// SharedMethod is AllocatedMethodId of a cost centre's part of the shared spend: overhead and
// idle of no centre, spread over the centres by their direct spend in the same period.
const SharedMethod = "shared-by-direct-spend"

// StatementInput is what a statement is made of.
type StatementInput struct {
	// Month is the calendar month, 2006-01 (UTC); Rows are its days, of every centre in the scope.
	Month string
	Rows  []wire.ReportRow
	// Resolve gives a share its cost centre.
	Resolve Resolver
	// Keep says which centres' shares the statement is of; nil keeps them all.
	Keep func(centre string) bool
	// ShareTo is the centre that takes its part of the shared spend; empty for none.
	ShareTo string
	// ShowPeople says whether a centre's lines may name their person and machine; nil shows all.
	ShowPeople func(centre string) bool
	// The billing account: the organisation.
	AccountID, AccountName string
}

// Statement is the month's tables, one a currency, and its FOCUS CSV with how many lines it has.
//
//nolint:gocritic // hugeParam: callers outside this package build the input as a value.
func Statement(in StatementInput) ([]wire.ReportStatementTable, string, int) {
	parts := statementParts(&in)
	return statementTables(parts), statementCSV(&in, parts), len(parts)
}

// statementPart is one CSV line: one currency of a row, or of one basis of it, or a centre's
// part of a shared row.
type statementPart struct {
	row    wire.ReportRow
	centre string
	// currency and amount are what it costs.
	currency string
	amount   float64
	basis    string // reported, estimated, seat-spread, idle
	seat     bool
	shared   bool
	// fraction is a shared part's share of its origin line.
	fraction float64
}

// statementParts is the rows of the month split by currency and basis, of the centres kept,
// with ShareTo's part of the shared spend.
func statementParts(in *StatementInput) []statementPart {
	first, next := in.Month+"-01", nextMonth(in.Month)+"-01"
	rows := slices.DeleteFunc(slices.Clone(in.Rows), func(r wire.ReportRow) bool { return r.At < first || r.At >= next })
	ledger := directLedger{direct: map[periodCentre]map[string]float64{}, base: map[string]map[string]float64{}}
	var parts []statementPart
	var shared []wire.ReportRow
	for i := range rows {
		row := &rows[i]
		centre := rowShareCentre(in.Resolve, row)
		if ledger.add(row, centre) {
			shared = append(shared, *row)
		}
		if in.Keep == nil || in.Keep(centre) {
			parts = append(parts, splitRow(row, centre, 1, false)...)
		}
	}
	if in.ShareTo != "" {
		parts = append(parts, ledger.sharedParts(shared, in.ShareTo)...)
	}
	hidePeople(parts, in.ShowPeople)
	slices.SortStableFunc(parts, func(a, b statementPart) int {
		return cmp.Or(cmp.Compare(a.row.At, b.row.At), cmp.Compare(a.currency, b.currency), cmp.Compare(lineKey(&a), lineKey(&b)),
			cmp.Compare(a.row.HostName, b.row.HostName), cmp.Compare(a.row.Folder, b.row.Folder))
	})
	return parts
}

type periodCentre struct{ at, centre string }

// directLedger is each period's direct spend by centre and in all, by currency: the key that
// spreads shared spend (spec #5519, question 3).
type directLedger struct {
	direct map[periodCentre]map[string]float64
	base   map[string]map[string]float64
}

// add counts a row's direct spend, and says whether the row is shared: overhead or idle of no
// centre.
func (l directLedger) add(row *wire.ReportRow, centre string) bool {
	method := wire.ChargeMethodDirect
	if row.Charge != nil {
		method = row.Charge.Method
	}
	if centre == "" {
		return method == wire.ChargeMethodOverhead || method == wire.ChargeMethodIdle
	}
	if method != wire.ChargeMethodDirect {
		return false
	}
	k := periodCentre{row.At, centre}
	if l.direct[k] == nil {
		l.direct[k] = map[string]float64{}
	}
	if l.base[row.At] == nil {
		l.base[row.At] = map[string]float64{}
	}
	for currency, amount := range row.Cost {
		l.direct[k][currency] += amount
		l.base[row.At][currency] += amount
	}
	return false
}

// sharedParts is centre's part of each shared row: the row times the centre's share of the
// direct spend of its period, in each currency.
func (l directLedger) sharedParts(rows []wire.ReportRow, centre string) []statementPart {
	var out []statementPart
	for i := range rows {
		row := &rows[i]
		for _, currency := range slices.Sorted(maps.Keys(row.Cost)) {
			total := l.base[row.At][currency]
			if total <= 0 {
				continue
			}
			if fraction := l.direct[periodCentre{row.At, centre}][currency] / total; fraction > 0 {
				one := *row
				one.Cost = map[string]float64{currency: row.Cost[currency]}
				out = append(out, splitRow(&one, centre, fraction, true)...)
			}
		}
	}
	return out
}

// hidePeople takes the person and machine off the parts of a centre that does not show them.
func hidePeople(parts []statementPart, show func(centre string) bool) {
	if show == nil {
		return
	}
	for i := range parts {
		if !show(parts[i].centre) {
			// A machine is one person's (#994), so its name goes too.
			parts[i].row.Person, parts[i].row.PersonName, parts[i].row.Host, parts[i].row.HostName = "", "", "", ""
		}
	}
}

// splitRow is a row's parts, each currency split into the seat fee (#5524), the estimate and
// what was reported, times fraction.
func splitRow(row *wire.ReportRow, centre string, fraction float64, shared bool) []statementPart {
	var out []statementPart
	idle := row.Charge != nil && row.Charge.Method == wire.ChargeMethodIdle
	for _, currency := range slices.Sorted(maps.Keys(row.Cost)) {
		seat := row.SeatCost[currency]
		estimated := row.EstimatedCost[currency]
		reported := row.Cost[currency] - seat - estimated
		add := func(amount float64, basis string, isSeat bool) {
			if amount == 0 {
				return
			}
			if idle && !isSeat {
				basis = "idle"
			}
			out = append(out, statementPart{row: *row, centre: centre, currency: currency, amount: amount * fraction, basis: basis, seat: isSeat, shared: shared, fraction: fraction})
		}
		add(reported, "reported", false)
		add(estimated, "estimated", false)
		add(seat, "seat-spread", true)
	}
	return out
}

func rowShareCentre(resolve Resolver, row *wire.ReportRow) string {
	project := ""
	if row.Project != nil {
		project = *row.Project
	}
	return resolve.ShareCentre(row.At, project, row.Person, row.Charge)
}

// nextMonth is the month after month, 2006-01.
func nextMonth(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return month
	}
	return t.AddDate(0, 1, 0).Format("2006-01")
}

// lineKind is what a part adds up to in a table's lines.
func lineKind(p *statementPart) wire.ReportStatementKind {
	c := p.row.Charge
	switch {
	case c != nil && c.Adjustment != nil && *c.Adjustment:
		return wire.ReportStatementKindCorrection
	case p.seat:
		return wire.ReportStatementKindSeat
	case c != nil && c.Method == wire.ChargeMethodUnassigned:
		return wire.ReportStatementKindUnassigned
	case c != nil && c.Method == wire.ChargeMethodOverhead:
		return wire.ReportStatementKindOverhead
	case isComputeCharge(c):
		return wire.ReportStatementKindCompute
	}
	return wire.ReportStatementKindAi
}

func isComputeCharge(c *wire.ChargeWork) bool {
	return c != nil && c.Kind != nil && *c.Kind == wire.ChargeKindCompute
}

var kindOrder = []wire.ReportStatementKind{wire.ReportStatementKindAi, wire.ReportStatementKindCompute, wire.ReportStatementKindSeat,
	wire.ReportStatementKindCorrection, wire.ReportStatementKindOverhead, wire.ReportStatementKindUnassigned}

// lineKey and lineName are a part's line: AI and seats by runtime, compute by machine.
func lineKey(p *statementPart) string {
	kind := lineKind(p)
	switch kind {
	case wire.ReportStatementKindAi, wire.ReportStatementKindSeat:
		return string(kind) + ":" + p.row.Runtime
	case wire.ReportStatementKindCompute:
		return string(kind) + ":" + p.row.HostName
	case wire.ReportStatementKindCorrection, wire.ReportStatementKindOverhead, wire.ReportStatementKindUnassigned, wire.ReportStatementKindWork:
	}
	return string(kind)
}

func lineName(p *statementPart) string {
	switch lineKind(p) {
	case wire.ReportStatementKindAi:
		return "AI: " + providerName(p.row.Runtime) + " (" + p.row.Runtime + ")"
	case wire.ReportStatementKindSeat:
		return "Seats: " + providerName(p.row.Runtime) + " (" + p.row.Runtime + ")"
	case wire.ReportStatementKindCompute:
		if p.row.HostName != "" {
			return "Compute: " + p.row.HostName
		}
		return "Compute"
	case wire.ReportStatementKindCorrection:
		return "Corrections"
	case wire.ReportStatementKindOverhead:
		return "Overhead"
	case wire.ReportStatementKindUnassigned, wire.ReportStatementKindWork:
	}
	return "Unassigned"
}

// workKey and workName are a part's line of work: its project and epic.
func workKey(p *statementPart) string {
	if p.shared {
		return ":shared"
	}
	if lineKind(p) == wire.ReportStatementKindUnassigned {
		return ":unassigned"
	}
	project, _ := rowProject(&p.row)
	return project + "\x00" + chargeText(p.row.Charge, func(c *wire.ChargeWork) *string { return c.Epic })
}

func workName(p *statementPart) string {
	if p.shared {
		// It was for no one work: overhead and idle of no cost centre, spread.
		return "Shared cost"
	}
	if lineKind(p) == wire.ReportStatementKindUnassigned {
		return "Unassigned"
	}
	_, name := rowProject(&p.row)
	if name == "" {
		name = "No project"
	}
	if epic := chargeText(p.row.Charge, func(c *wire.ChargeWork) *string { return c.Epic }); epic != "" {
		name += " · " + epic
	}
	return name
}

func rowProject(r *wire.ReportRow) (id, name string) {
	if r.Project != nil {
		id = *r.Project
	}
	name = id
	if r.ProjectName != nil {
		name = *r.ProjectName
	}
	return id, name
}

func chargeText(c *wire.ChargeWork, field func(*wire.ChargeWork) *string) string {
	if c == nil {
		return ""
	}
	return deref(field(c))
}

// providerName is who sells a runtime's turns, as FOCUS's ServiceProviderName.
func providerName(runtime string) string {
	switch runtime {
	case "claude":
		return "Anthropic"
	case "codex":
		return "OpenAI"
	case "gemini", "antigravity":
		return "Google"
	case "grok":
		return "xAI"
	case "copilot":
		return "GitHub"
	case "cursor":
		return "Cursor"
	case "":
		return "Unknown"
	}
	return strings.ToUpper(runtime[:1]) + runtime[1:]
}

// statementTables adds the parts up by currency: by what was bought, and by work.
func statementTables(parts []statementPart) []wire.ReportStatementTable {
	type sums struct {
		lines, work map[string]*wire.ReportStatementLine
		total       wire.ReportStatementLine
	}
	byCurrency := map[string]*sums{}
	add := func(to map[string]*wire.ReportStatementLine, key string, kind wire.ReportStatementKind, name string, p *statementPart) {
		l := to[key]
		if l == nil {
			l = &wire.ReportStatementLine{Key: key, Kind: kind, Name: name}
			to[key] = l
		}
		addTo(l, p)
	}
	for i := range parts {
		p := &parts[i]
		s := byCurrency[p.currency]
		if s == nil {
			s = &sums{lines: map[string]*wire.ReportStatementLine{}, work: map[string]*wire.ReportStatementLine{},
				total: wire.ReportStatementLine{Key: "total", Kind: wire.ReportStatementKindWork, Name: "Total"}}
			byCurrency[p.currency] = s
		}
		add(s.lines, lineKey(p), lineKind(p), lineName(p), p)
		add(s.work, workKey(p), wire.ReportStatementKindWork, workName(p), p)
		addTo(&s.total, p)
	}
	out := make([]wire.ReportStatementTable, 0, len(byCurrency))
	for _, currency := range slices.Sorted(maps.Keys(byCurrency)) {
		s := byCurrency[currency]
		lines := slices.SortedFunc(maps.Values(s.lines), func(a, b *wire.ReportStatementLine) int {
			return cmp.Or(cmp.Compare(slices.Index(kindOrder, a.Kind), slices.Index(kindOrder, b.Kind)), cmp.Compare(a.Name, b.Name))
		})
		work := slices.SortedFunc(maps.Values(s.work), func(a, b *wire.ReportStatementLine) int {
			// Shared cost, then Unassigned last, the rest by what they cost.
			return cmp.Or(cmp.Compare(workRank(a.Key), workRank(b.Key)), cmp.Compare(b.Total, a.Total), cmp.Compare(a.Name, b.Name))
		})
		t := wire.ReportStatementTable{Currency: currency, Total: s.total}
		for _, l := range lines {
			t.Lines = append(t.Lines, *l)
		}
		for _, l := range work {
			t.Work = append(t.Work, *l)
		}
		out = append(out, t)
	}
	return out
}

func addTo(l *wire.ReportStatementLine, p *statementPart) {
	if p.shared {
		l.Shared += p.amount
	} else {
		l.Direct += p.amount
	}
	l.Total += p.amount
	if p.basis == "estimated" {
		l.Estimated = new(true)
	}
	if p.seat {
		l.SeatSpread = new(true)
	}
}

func workRank(key string) int {
	switch key {
	case ":shared":
		return 1
	case ":unassigned":
		return 2
	}
	return 0
}

// focusColumns is the CSV's header: every FOCUS 1.3 Cost and Usage column, empty where a
// statement has nothing for it (commitments, reservations, contracts, regions, unit prices),
// then ours (x_).
var focusColumns = []string{
	"BillingAccountId", "BillingAccountName", "BillingAccountType", "BillingCurrency", "BillingPeriodStart", "BillingPeriodEnd",
	"ChargePeriodStart", "ChargePeriodEnd", "ChargeCategory", "ChargeClass", "ChargeDescription", "ChargeFrequency",
	"ServiceCategory", "ServiceSubcategory", "ServiceName", "ServiceProviderName", "HostProviderName", "ProviderName",
	"PublisherName", "InvoiceIssuerName", "InvoiceId",
	"ListCost", "BilledCost", "EffectiveCost", "ContractedCost", "ListUnitPrice", "ContractedUnitPrice",
	"PricingCategory", "PricingCurrency", "PricingCurrencyContractedUnitPrice", "PricingCurrencyEffectiveCost", "PricingCurrencyListUnitPrice",
	"ConsumedQuantity", "ConsumedUnit", "PricingQuantity", "PricingUnit",
	"SubAccountId", "SubAccountName", "SubAccountType", "ResourceId", "ResourceName", "ResourceType",
	"SkuId", "SkuMeter", "SkuPriceDetails", "SkuPriceId", "RegionId", "RegionName", "AvailabilityZone", "Tags",
	"CommitmentDiscountCategory", "CommitmentDiscountId", "CommitmentDiscountName", "CommitmentDiscountQuantity",
	"CommitmentDiscountStatus", "CommitmentDiscountType", "CommitmentDiscountUnit",
	"CapacityReservationId", "CapacityReservationStatus", "ContractApplied",
	"AllocatedMethodId", "AllocatedMethodDetails", "AllocatedResourceId", "AllocatedResourceName", "AllocatedTags",
	"x_Method", "x_WorkNode", "x_Project", "x_ProjectName", "x_Feature", "x_Epic", "x_CostCentre", "x_CostClass", "x_Basis", "x_Kind",
	"x_PersonId", "x_Folder", "x_Runtime", "x_Workflow", "x_Tokens",
}

// statementCSV is the parts as FOCUS lines, with the header even when there are none.
func statementCSV(in *StatementInput, parts []statementPart) string {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	// A csv.Writer to a bytes.Buffer does not fail.
	_ = w.Write(focusColumns)
	for i := range parts {
		v := focusLine(in, &parts[i])
		line := make([]string, len(focusColumns))
		for i, col := range focusColumns {
			line[i] = v[col]
		}
		_ = w.Write(line)
	}
	w.Flush()
	return b.String()
}

func money(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// focusLine is one part's columns.
func focusLine(in *StatementInput, p *statementPart) map[string]string {
	r := &p.row
	v := map[string]string{
		"BillingAccountId": in.AccountID, "BillingAccountName": in.AccountName, "BillingAccountType": "Organisation", "BillingCurrency": p.currency,
		"PricingCurrency": p.currency, "PricingCurrencyEffectiveCost": money(p.amount),
		"BillingPeriodStart": in.Month + "-01T00:00:00Z", "BillingPeriodEnd": nextMonth(in.Month) + "-01T00:00:00Z",
		"ListCost": money(p.amount), "BilledCost": money(p.amount), "EffectiveCost": money(p.amount), "ContractedCost": money(p.amount),
		"ResourceId": string(r.Host), "ResourceName": r.HostName, "ResourceType": machineType(r.Host),
		"x_Basis": p.basis, "x_PersonId": r.Person, "x_Folder": r.Folder, "x_Runtime": r.Runtime, "x_CostCentre": p.centre,
		"x_Method": string(wire.ChargeMethodDirect),
	}
	v["ChargePeriodStart"], v["ChargePeriodEnd"] = chargePeriod(r.At)
	focusCharge(v, p)
	focusWork(v, r)
	// A centre's part of a shared line is FOCUS's split cost allocation: the origin line's
	// spend, times the centre's share of direct spend that day.
	if p.shared {
		v["AllocatedMethodId"] = SharedMethod
		v["AllocatedResourceId"], v["AllocatedResourceName"] = p.centre, p.centre
		details, _ := json.Marshal(map[string]any{"Elements": []map[string]any{{"AllocatedRatio": p.fraction, "UsageUnit": "Direct spend"}}})
		v["AllocatedMethodDetails"] = string(details)
		v["AllocatedTags"] = jsonText(map[string]string{"x_CostCentre": p.centre})
	}
	v["Tags"] = jsonText(map[string]string{"x_Project": v["x_Project"], "x_Feature": v["x_Feature"], "x_Epic": v["x_Epic"], "x_CostCentre": p.centre})
	return v
}

// focusCharge fills what was charged: the category, the service and its provider.
func focusCharge(v map[string]string, p *statementPart) {
	r := &p.row
	v["ChargeCategory"], v["ChargeFrequency"] = "Usage", "Usage-Based"
	provider := providerName(r.Runtime)
	switch {
	case isComputeCharge(r.Charge):
		provider = "Machine provider"
		v["ServiceCategory"], v["ServiceSubcategory"], v["ServiceName"], v["x_Kind"] = "Compute", "Virtual Machines", "Machines", "compute"
		v["ChargeDescription"] = "Machine hours at the provider's list price"
	case p.seat:
		v["ServiceCategory"], v["ServiceSubcategory"], v["ServiceName"], v["x_Kind"] = "AI and Machine Learning", "Generative AI", r.Runtime, "seat"
		v["ChargeFrequency"], v["ChargeDescription"] = "Recurring", "Seat fee spread over use"
	default:
		v["ServiceCategory"], v["ServiceSubcategory"], v["ServiceName"], v["x_Kind"] = "AI and Machine Learning", "Generative AI", r.Runtime, "ai"
		v["ChargeDescription"] = "Agent turns"
		// FOCUS keeps ConsumedQuantity for a line with a SKU price, which a turn has not.
		if tokens := r.InputTokens + r.OutputTokens + r.ThoughtTokens + r.CachedReadTokens + r.CachedWriteTokens; tokens > 0 && !p.shared {
			v["x_Tokens"] = strconv.FormatInt(tokens, 10)
		}
	}
	if p.basis == "idle" {
		v["ChargeDescription"] = "Idle: paid for and not used by any work"
	}
	if lineKind(p) == wire.ReportStatementKindCorrection {
		v["ChargeCategory"], v["ChargeClass"], v["ChargeFrequency"] = "Adjustment", "Correction", "One-Time"
		v["ChargeDescription"] = "Charged again from Unassigned to other work"
	}
	for _, col := range []string{"ServiceProviderName", "HostProviderName", "ProviderName", "PublisherName", "InvoiceIssuerName"} {
		v[col] = provider
	}
}

// focusWork fills the work the spend was for, and the runtime account.
func focusWork(v map[string]string, r *wire.ReportRow) {
	if c := r.Charge; c != nil {
		v["SubAccountId"], v["SubAccountName"] = deref(c.Account), deref(c.Account)
		if c.Model != nil {
			v["SkuId"], v["SkuMeter"] = *c.Model, "Tokens"
		}
		v["x_Method"] = string(c.Method)
		v["x_Feature"], v["x_Epic"] = deref(c.Feature), deref(c.Epic)
		if c.Node != nil {
			v["x_WorkNode"] = c.Node.Ref
		}
	}
	v["x_Project"], v["x_ProjectName"] = rowProject(r)
	if r.Workflow != nil {
		v["x_Workflow"] = *r.Workflow
	}
}

// machineType is ResourceType of a line's machine: none when no machine is named.
func machineType(host wire.MachineRef) string {
	if host == "" {
		return ""
	}
	return "Machine"
}

// chargePeriod is a row's UTC day or hour as FOCUS's start and end.
func chargePeriod(at string) (string, string) {
	if t, err := time.Parse("2006-01-02T15", at); err == nil {
		return t.Format(time.RFC3339), t.Add(time.Hour).Format(time.RFC3339)
	}
	if t, err := time.Parse(time.DateOnly, at); err == nil {
		return t.Format(time.RFC3339), t.AddDate(0, 0, 1).Format(time.RFC3339)
	}
	return "", ""
}

// jsonText is a FOCUS key-value column: a JSON object, with no empty values.
func jsonText(m map[string]string) string {
	maps.DeleteFunc(m, func(_, v string) bool { return v == "" })
	data, _ := json.Marshal(m)
	return string(data)
}
