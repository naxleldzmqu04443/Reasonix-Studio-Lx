package openrouter

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

type routeIndex struct {
	at   time.Time
	tags []string
}

func tagsOf(rows []Endpoint) []string {
	tags := make([]string, 0, len(rows))
	for _, r := range rows {
		if tagID.MatchString(r.Tag) {
			tags = append(tags, r.Tag)
		}
	}
	return tags
}

// OpenRouter treats fast and priority as aliases at the end of a slug.
// Keep the API spelling on the wire, including region and variant segments.
func matchKey(tag string) string {
	if base, ok := strings.CutSuffix(tag, "/fast"); ok {
		return base + "/priority"
	}
	return tag
}

func exclusions(order, tags []string) ([]string, error) {
	if len(order) == 0 {
		return nil, nil
	}
	chosen := make(map[string]bool, len(order))
	for _, tag := range order {
		if !slices.Contains(tags, tag) {
			return nil, fmt.Errorf("端点 %s 已不在供应商列表中，请刷新后重新选择", tag)
		}
		chosen[matchKey(tag)] = true
	}
	var ignore []string
	for _, tag := range tags {
		key := matchKey(tag)
		if chosen[key] {
			continue
		}
		// Both only and ignore match whole slash-delimited prefixes.
		for parent := range chosen {
			if !strings.HasPrefix(key, parent+"/") {
				continue
			}
			for child := range chosen {
				if strings.HasPrefix(child, key+"/") {
					return nil, fmt.Errorf("无法同时精确指定 %s 和 %s，排除 %s 也会排除后者。请单选一项或同时选中中间端点", parent, child, tag)
				}
			}
			ignore = append(ignore, tag)
			break
		}
	}
	slices.Sort(ignore)
	return slices.Compact(ignore), nil
}

// A nil override inherits the model route. Session Auto is an empty slice.
// Auto never needs an endpoint lookup.
func (s *Session) Route(ctx context.Context, override []string) ([]string, []string, error) {
	order := override
	if order == nil {
		order = s.Order(ctx)
	}
	if len(order) == 0 {
		return order, nil, nil
	}
	shared.mu.Lock()
	id := s.known()
	if id == "" {
		shared.mu.Unlock()
		return nil, nil, stale
	}
	entry := shared.models[id]
	if entry == nil {
		entry = &modelCache{}
		shared.models[id] = entry
	}
	shared.mu.Unlock()
	tags, err := s.routeTags(ctx, id, entry)
	if err != nil {
		return nil, nil, err
	}
	ignore, err := exclusions(order, tags)
	if err != nil {
		return nil, nil, err
	}
	return order, ignore, nil
}

// A cold start needs just the public endpoint API, never the statistics page.
func (s *Session) routeTags(ctx context.Context, id string, entry *modelCache) ([]string, error) {
	cached := func() []string {
		shared.mu.Lock()
		defer shared.mu.Unlock()
		if r := entry.routes; r != nil && len(r.tags) > 0 && time.Since(r.at) < 2*time.Minute {
			return r.tags
		}
		return nil
	}
	if tags := cached(); len(tags) > 0 {
		return tags, nil
	}
	entry.fetch.Lock()
	defer entry.fetch.Unlock()
	if tags := cached(); len(tags) > 0 {
		return tags, nil
	}
	short, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := s.source.endpoints(short, id)
	if err != nil {
		return nil, fmt.Errorf("无法核实 OpenRouter 指定端点，已停止本次请求：%w", err)
	}
	tags := tagsOf(rows)
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if s.known() != id {
		return nil, stale
	}
	shared.rememberEndpointLocked(id, rows)
	entry.routes = &routeIndex{at: time.Now(), tags: tags}
	return tags, nil
}
