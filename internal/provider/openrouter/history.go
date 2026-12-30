package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

type volume struct {
	Date   string  `json:"date"`
	Tokens float64 `json:"tokens"`
}
type History struct {
	Hours   []day    `json:"hours"`
	Volumes []volume `json:"volumes"`
}

// Resolve only an endpoint in the current PC catalog. Neither the phone nor
// the renderer can specify a URL, public model identifier or credential.
func (s *Session) metadata(version, tag string) (endpointMeta, error) {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	entry := shared.models[s.known()]
	if entry != nil && version != "" && s.viewLocked(entry.catalog).Version == version {
		for _, row := range entry.catalog.Rows {
			if row.Tag == tag {
				if row.meta.ID == "" {
					return endpointMeta{}, errors.New("暂无端点统计，请刷新列表后重试")
				}
				return row.meta, nil
			}
		}
	}
	return endpointMeta{}, stale
}

const statsPath = "/api/frontend/v1/public/stats/"

func (s *Session) History(ctx context.Context, version, tag string) (History, error) {
	ep, err := s.metadata(version, tag)
	if err != nil {
		return History{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	hourly := make(chan []day, 1)
	go func() {
		var result struct{ Data struct{ History []day } }
		raw, err := s.source.get(ctx, statsPath+"uptime-hourly?id="+url.QueryEscape(ep.ID), false)
		if err != nil || json.Unmarshal(raw, &result) != nil {
			hourly <- nil
			return
		}
		hours := result.Data.History
		slices.SortFunc(hours, func(a, b day) int { return strings.Compare(a.Date, b.Date) })
		if len(hours) > 72 {
			hours = hours[len(hours)-72:]
		}
		hourly <- hours
	}()
	out := History{}
	slug := ep.Model.Permaslug
	if modelID.MatchString(slug) && ep.Provider != "" {
		variant := ep.Variant
		if variant == "" {
			variant = "standard"
		}
		q := url.Values{"permaslug": {slug}, "provider": {ep.Provider}, "variant": {variant}}
		var result struct {
			Data struct {
				ChartData []struct {
					X  string
					Ys map[string]*float64
				}
			}
		}
		raw, err := s.source.get(ctx, statsPath+"provider-token-chart?"+q.Encode(), false)
		if err == nil && json.Unmarshal(raw, &result) == nil {
			for _, point := range result.Data.ChartData {
				value := point.Ys[slug]
				if value != nil && *value >= 0 && len(point.X) >= 10 {
					out.Volumes = append(out.Volumes, volume{point.X[:10], *value})
				}
			}
			slices.SortFunc(out.Volumes, func(a, b volume) int { return strings.Compare(a.Date, b.Date) })
			if n := len(out.Volumes); n > 14 {
				out.Volumes = out.Volumes[n-14:]
			}
		}
	}
	out.Hours = <-hourly
	if _, err := s.metadata(version, tag); err != nil {
		return History{}, err
	}
	if len(out.Hours)+len(out.Volumes) == 0 {
		return History{}, errors.New("暂时无法获取官网统计，请重试")
	}
	return out, nil
}
