package responses

import (
	"encoding/json"
	"testing"
)

func TestReportedCostResponses(t *testing.T) {
	var response sseResponse
	if err := json.Unmarshal([]byte(`{"usage":{"input_tokens":12,"cost":0.000013}}`), &response); err != nil {
		t.Fatal(err)
	}
	u := usageFromResponse(&response)
	if u.ReportedCostUSD == nil || u.ReportedCostUSD.String() != "0.000013" || u.PromptTokens != 12 {
		t.Fatalf("%+v", u)
	}
}
