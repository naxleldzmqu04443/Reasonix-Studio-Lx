package eventwire

import (
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

func TestReportedCostOverridesRateCard(t *testing.T) {
	u := &provider.Usage{PromptTokens: 1000, ReportedCostUSD: provider.ReportedCost([]byte("0.000013"))}
	e := event.Event{Kind: event.Usage, Usage: u}
	got := toWireUsage(e)
	if got.CostQuote == nil || got.CostQuote.Estimated || !got.CostComplete || got.CurrencyCode != "USD" || got.Cost != 0.000013 {
		t.Fatalf("%+v", got)
	}
	e.Pricing = &provider.Pricing{Input: 1, Currency: "CNY"}
	u.ReportedCostUSD = provider.ReportedCost([]byte("0"))
	q := event.EnsureCostQuote(e, &event.QuoteContext{DisplayCurrency: "CNY"})
	if q.Estimated || !q.CostComplete || q.Selected == nil || q.Selected.Currency != "USD" || q.Selected.Float64() != 0 {
		t.Fatalf("%+v", q)
	}
	u.ReportedCostUSD = nil
	q = event.EnsureCostQuote(e, nil)
	if !q.Estimated || q.Selected == nil || q.Selected.Currency != "CNY" || q.Selected.Float64() != 0.001 {
		t.Fatalf("%+v", q)
	}
}
