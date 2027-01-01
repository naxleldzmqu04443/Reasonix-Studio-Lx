package openrouter

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// Optional public model-page data. Decode JSON strings only, never execute
// scripts. A change to the website leaves the endpoints API fully usable.
type summary struct {
	ID     string   `json:"endpointId"`
	Tokens *float64 `json:"totalTokens"`
	Hit    *float64 `json:"cacheHitRate"`
	Input  *float64 `json:"effectiveInputPrice"`
	Output *float64 `json:"effectiveOutputPrice"`
}
type day struct {
	Date    string   `json:"date"`
	Uptime  *float64 `json:"uptime"`
	Minutes int      `json:"judgedMinutes"`
}

// DataPolicy is the privacy policy an endpoint declares on the model page:
// whether prompts train, whether they are retained, and the policy links.
type DataPolicy struct {
	Training          *bool  `json:"training"`
	RetainsPrompts    *bool  `json:"retainsPrompts"`
	CanPublish        *bool  `json:"canPublish"`
	SafetyRetention   *bool  `json:"safetyRetention"`
	VerifiedZdr       *bool  `json:"verifiedZdr"`
	TermsOfServiceURL string `json:"termsOfServiceURL,omitempty"`
	PrivacyPolicyURL  string `json:"privacyPolicyURL,omitempty"`
}

// ProviderInfo is the provider an endpoint belongs to: where it is registered
// (headquarters) and the countries its datacenters are in.
type ProviderInfo struct {
	Slug         string   `json:"slug"`
	Name         string   `json:"name"`
	DisplayName  string   `json:"displayName"`
	Headquarters string   `json:"headquarters"`
	Datacenters  []string `json:"datacenters"`
}

type endpointMeta struct {
	ID       string
	Tag      string `json:"provider_slug"`
	Provider string `json:"provider_permaslug"`
	Variant  string
	Model    struct{ Slug, Permaslug string }
	Stats    *struct {
		Latency    *float64 `json:"p50_latency"`
		Throughput *float64 `json:"p50_throughput"`
	} `json:"stats"`
	Region       string        `json:"provider_region"`
	Policy       *DataPolicy   `json:"data_policy"`
	ProviderInfo *ProviderInfo `json:"provider_info"`
	Provisional  bool          `json:"is_provisional"`
}
type stats struct {
	meta      map[string]endpointMeta
	ids       map[string]string
	summaries map[string]*summary
	days      map[string][]day
}

func readStats(html []byte) stats { return modelStats(html, "") }

func modelStats(html []byte, model string) stats {
	out := stats{meta: map[string]endpointMeta{}, ids: map[string]string{}, summaries: map[string]*summary{}}
	var text bytes.Buffer
	for _, part := range bytes.Split(html, []byte("self.__next_f.push([1,"))[1:] {
		var segment string
		if json.NewDecoder(bytes.NewReader(part)).Decode(&segment) == nil {
			text.WriteString(segment)
		}
	}
	data := text.Bytes()
	decode := func(b []byte, key string, dst any) bool {
		n := bytes.Index(b, []byte(key))
		return n >= 0 && json.NewDecoder(bytes.NewReader(b[n+len(key):])).Decode(dst) == nil
	}
	// A batch or TEE group can precede the regular endpoints and reuse their slugs.
	base, suffix, _ := strings.Cut(model, ":")
	var groups []struct {
		Variant   string
		Endpoints []endpointMeta
	}
	decode(data, `"variantGroups":`, &groups)
	variant := "standard"
	for _, g := range groups {
		if suffix != "" && g.Variant == suffix {
			variant = suffix
		}
	}
	add := func(ep endpointMeta) {
		if ep.Tag == "" || ep.ID == "" || (ep.Variant != "" && ep.Variant != variant) {
			return
		}
		if base != "" && ep.Model.Slug != "" && ep.Model.Slug != base && ep.Model.Permaslug != base {
			return
		}
		out.ids[ep.Tag] = ep.ID
		out.meta[ep.ID] = ep
	}
	for _, g := range groups {
		if g.Variant == variant {
			for _, ep := range g.Endpoints {
				add(ep)
			}
		}
	}
	if len(groups) == 0 {
		var endpoints []endpointMeta
		if decode(data, `"endpoints":`, &endpoints) {
			for _, ep := range endpoints {
				add(ep)
			}
		}
	}
	// Some versions include the complete endpoint only in the query cache.
	for _, name := range []string{"endpointStats", "providerTableEndpointStats"} {
		i := bytes.Index(data, []byte(`"queryKey":["model-page","`+name+`"`))
		if i < 0 {
			continue
		}
		const key = `"state":{"data":`
		if j := bytes.LastIndex(data[:i], []byte(key)); j >= 0 {
			var rows []endpointMeta
			if decode(data[j:i], key, &rows) {
				for _, row := range rows {
					if ep, ok := out.meta[row.ID]; ok {
						if row.Stats != nil {
							ep.Stats = row.Stats
							out.meta[row.ID] = ep
						}
					} else if out.ids[row.Tag] == "" {
						add(row)
					}
				}
			}
		}
	}
	var sums []*summary
	if decode(data, `"providerSummaries":`, &sums) {
		for _, s := range sums {
			if s != nil {
				out.summaries[s.ID] = s
			}
		}
	}
	if i := bytes.Index(data, []byte(`"judgedMinutes":`)); i >= 0 {
		key := `"state":{"data":`
		if j := bytes.LastIndex(data[:i], []byte(key)); j >= 0 {
			var m map[string][]day
			if decode(data[j:], key, &m) {
				for id, v := range m {
					slices.SortFunc(v, func(a, b day) int { return strings.Compare(a.Date, b.Date) })
					if len(v) > 7 {
						m[id] = v[len(v)-7:]
					}
				}
				out.days = m
			}
		}
	}
	return out
}
