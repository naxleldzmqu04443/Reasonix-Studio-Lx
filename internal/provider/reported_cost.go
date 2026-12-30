package provider

import (
	"encoding/json"
	"math"

	"reasonix/internal/billing"
)

// ReportedCost reads OpenRouter's usage.cost (USD credits). A malformed
// optional cost must not discard an otherwise valid stream event.
func ReportedCost(raw json.RawMessage) *billing.Amount {
	var n json.Number
	if len(raw) == 0 || json.Unmarshal(raw, &n) != nil || n == "" {
		return nil
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || f < 0 || f >= float64(math.MaxInt64)/1e9 {
		return nil
	}
	amount := billing.NewAmountFromFloat(f)
	return &amount
}

// AddReportedCost combines distinct billable attempts without mutating a
// snapshot that may already be referenced by a previous event.
func (u *Usage) AddReportedCost(next *Usage) {
	if next == nil || next.ReportedCostUSD == nil {
		return
	}
	sum := *next.ReportedCostUSD
	if u.ReportedCostUSD != nil {
		sum = sum.Add(*u.ReportedCostUSD)
	}
	u.ReportedCostUSD = &sum
}
