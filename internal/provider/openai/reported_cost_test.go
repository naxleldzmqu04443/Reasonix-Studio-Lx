package openai

import (
	"encoding/json"
	"testing"
)

func TestReportedCostInUsage(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"0", "0"}, {"0.000012345", "0.000012345"}, {"1.2e-6", "0.0000012"},
		{"null", ""}, {"-2", ""}, {"true", ""}, {"{}", ""}, {`"invalid"`, ""}, {"1e999", ""},
	} {
		var wire wireUsage
		if err := json.Unmarshal([]byte(`{"prompt_tokens":10,"cost_details":{"upstream_inference_cost":0.8},"cost":`+tc.raw+"}"), &wire); err != nil {
			t.Fatal(err)
		}
		u := normaliseUsage(&wire)
		got := ""
		if u.ReportedCostUSD != nil {
			got = u.ReportedCostUSD.String()
		}
		if got != tc.want || u.PromptTokens != 10 {
			t.Errorf("%s => %v", tc.raw, got)
		}
	}
	a := normaliseUsage(&wireUsage{Cost: json.RawMessage("0.001")})
	b := normaliseUsage(&wireUsage{Cost: json.RawMessage("0.002")})
	same := mergeUsage(mergeUsage(nil, a, false), a, false)
	if same.ReportedCostUSD.String() != "0.001" {
		t.Fatal("repeated charge")
	}
	total := mergeUsage(same, b, true)
	if total.ReportedCostUSD.String() != "0.003" || a.ReportedCostUSD.String() != "0.001" {
		t.Fatal("invalid attempt aggregation")
	}
}
