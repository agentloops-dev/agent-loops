// Package chargetransfer defines the JSON charge report in the Read API.
package chargetransfer

import "time"

// Report holds charges in one billing currency. It contains no person or machine IDs.
type Report struct {
	Currency string   `json:"currency"`
	Charges  []Charge `json:"charges"`
}

// Charge is one allocation of a cost in a UTC report period.
type Charge struct {
	PeriodStart   time.Time         `json:"periodStart"`
	PeriodEnd     time.Time         `json:"periodEnd"`
	Kind          string            `json:"kind"`
	Category      string            `json:"category"`
	Basis         string            `json:"basis"`
	Service       string            `json:"service"`
	Account       string            `json:"account,omitempty"`
	Model         string            `json:"model,omitempty"`
	ListCost      float64           `json:"listCost,omitempty"`
	BilledCost    float64           `json:"billedCost,omitempty"`
	EffectiveCost float64           `json:"effectiveCost"`
	Tags          map[string]string `json:"tags"`
}

func ValidCurrency(s string) bool {
	return len(s) == 3 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z' && s[2] >= 'A' && s[2] <= 'Z'
}
