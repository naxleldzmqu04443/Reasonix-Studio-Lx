package openrouter

import (
	"strconv"
	"testing"
)

// The model page carries the endpoint's privacy policy and provider location
// next to the stats we already read; they must survive modelStats so the router
// panel can show the OpenRouter badges. None of it comes from the endpoints API.
func TestModelStatsReadsPrivacyAndProvider(t *testing.T) {
	ep := `{"id":"ep-1","provider_slug":"primalabs/mxfp4","variant":"standard","provider_region":"us",` +
		`"data_policy":{"training":false,"retainsPrompts":false,"safetyRetention":false,"verifiedZdr":false,"privacyPolicyURL":"https://example.test/privacy"},` +
		`"provider_info":{"slug":"primalabs","displayName":"PrimaLabs","headquarters":"US","datacenters":["US","TH"]}}`
	html := `<script>self.__next_f.push([1,` + strconv.Quote(`{"endpoints":[`+ep+`]}`) + `])</script>`
	st := modelStats([]byte(html), "")
	meta, ok := st.meta["ep-1"]
	if !ok {
		t.Fatalf("endpoint not indexed: %+v", st.meta)
	}
	if st.ids["primalabs/mxfp4"] != "ep-1" {
		t.Fatalf("tag id = %q, want ep-1", st.ids["primalabs/mxfp4"])
	}
	if meta.Region != "us" {
		t.Fatalf("region = %q, want us", meta.Region)
	}
	if meta.Policy == nil || meta.Policy.PrivacyPolicyURL != "https://example.test/privacy" {
		t.Fatalf("policy = %+v", meta.Policy)
	}
	if meta.Policy.RetainsPrompts == nil || *meta.Policy.RetainsPrompts {
		t.Fatalf("retainsPrompts = %v, want false", meta.Policy.RetainsPrompts)
	}
	if meta.ProviderInfo == nil || meta.ProviderInfo.Headquarters != "US" || len(meta.ProviderInfo.Datacenters) != 2 {
		t.Fatalf("provider = %+v", meta.ProviderInfo)
	}
}
