package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const origin = "https://openrouter.ai"

type percentile struct {
	P50 *float64 `json:"p50"`
}
type Endpoint struct {
	meta      endpointMeta
	Name      string `json:"provider_name"`
	Tag       string `json:"tag"`
	Precision string `json:"quantization"`
	Context   int    `json:"context_length"`
	MaxOutput int    `json:"max_completion_tokens"`
	Pricing   struct {
		Input    string  `json:"prompt"`
		Output   string  `json:"completion"`
		Read     string  `json:"input_cache_read"`
		Write    string  `json:"input_cache_write"`
		Request  string  `json:"request"`
		Discount float64 `json:"discount"`
	} `json:"pricing"`
	Status     *int        `json:"status"`
	Five       *float64    `json:"uptime_last_5m"`
	Thirty     *float64    `json:"uptime_last_30m"`
	Day        *float64    `json:"uptime_last_1d"`
	Latency    *percentile `json:"latency_last_30m"`
	Throughput *percentile `json:"throughput_last_30m"`
	Params     []string    `json:"supported_parameters"`
	Summary    *summary    `json:"summary,omitempty"`
	Days       []day       `json:"days,omitempty"`

	// Page-only facts (see stats.go): the endpoint's privacy policy status, the
	// region it declares and the provider behind it. Absent when the page missed.
	Region      string        `json:"region,omitempty"`
	Privacy     *DataPolicy   `json:"privacy,omitempty"`
	Provider    *ProviderInfo `json:"provider,omitempty"`
	Provisional bool          `json:"provisional,omitempty"`
}

func (s Source) get(ctx context.Context, path string, private bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+path, nil)
	if err != nil {
		return nil, err
	}
	if private && s.Key != nil {
		req.Header.Set("Authorization", "Bearer "+s.Key())
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if s.Client != nil {
		client.Transport = s.Client.Transport
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("PC 无法连接 OpenRouter，请检查网络或代理")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("OpenRouter 返回 HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 10<<20))
}

var presetUnavailable = errors.New("暂时无法读取预设模型，请在 Auto 下完成一次对话后刷新")

var presetID = regexp.MustCompile(`^@preset/([A-Za-z0-9_-]+)$`)

func (s Source) resolve(ctx context.Context) (string, error) {
	model := WireModel(s.Model)
	if slug := presetID.FindStringSubmatch(model); slug != nil {
		var preset struct {
			Data struct {
				Version struct {
					Config struct {
						Model  string
						Models []string
					}
				} `json:"designated_version"`
			}
		}
		b, err := s.get(ctx, "/api/v1/presets/"+slug[1], true)
		if err != nil {
			return "", presetUnavailable
		}
		if json.Unmarshal(b, &preset) == nil {
			c := preset.Data.Version.Config
			model = c.Model
			if model == "" && len(c.Models) > 0 {
				model = c.Models[0]
			}
		}
		if !validModel(model) {
			return "", presetUnavailable
		}
	}
	if _, suffix, ok := strings.Cut(model, "@preset/"); ok && suffix != "" {
		model = strings.Split(model, "@preset/")[0]
	}
	if !modelID.MatchString(model) {
		return "", errors.New("无法识别 OpenRouter 模型 ID")
	}
	return model, nil
}

var tagID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]*$`)

func (s Source) load(ctx context.Context, model string) ([]Endpoint, error) {
	// Page data supplements documented fields and cannot change price or routing.
	ch := make(chan stats, 1)
	go func() {
		short, cancel := context.WithTimeout(ctx, 7*time.Second)
		defer cancel()
		b, _ := s.get(short, "/"+model, false)
		ch <- modelStats(b, model)
	}()
	catalog, err := s.endpoints(ctx, model)
	if err != nil {
		return nil, err
	}
	var rows []Endpoint
	seen := map[string]bool{}
	extra := <-ch
	for _, row := range catalog {
		if !tagID.MatchString(row.Tag) || seen[row.Tag] {
			continue
		}
		seen[row.Tag] = true
		if id := extra.ids[row.Tag]; id != "" {
			row.meta = extra.meta[id]
			row.Region = row.meta.Region
			row.Privacy = row.meta.Policy
			row.Provider = row.meta.ProviderInfo
			row.Provisional = row.meta.Provisional
			if perf := row.meta.Stats; perf != nil {
				if (row.Latency == nil || row.Latency.P50 == nil) && perf.Latency != nil {
					seconds := *perf.Latency / 1000
					row.Latency = &percentile{&seconds}
				}
				if (row.Throughput == nil || row.Throughput.P50 == nil) && perf.Throughput != nil {
					row.Throughput = &percentile{perf.Throughput}
				}
			}
			row.Summary = extra.summaries[id]
			row.Days = extra.days[id]
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, errors.New("该模型暂无可选供应商")
	}
	return rows, nil
}

func (s Source) endpoints(ctx context.Context, model string) ([]Endpoint, error) {
	body, err := s.get(ctx, "/api/v1/models/"+model+"/endpoints", false)
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Data struct{ Endpoints []Endpoint }
	}
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, errors.New("OpenRouter 价格数据格式异常")
	}
	return catalog.Data.Endpoints, nil
}
