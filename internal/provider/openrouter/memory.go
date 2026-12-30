package openrouter

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"reasonix/internal/fileutil"
)

// This cache is disposable. Only the existing routes file sets policy.
type routeMemory struct {
	Presets map[string]string `json:"presets"`
	Recent  map[string]string `json:"recent"`
	Names   map[string]string `json:"names,omitempty"` // model + NUL + exact endpoint tag
}

func readMemory(path string) routeMemory {
	var m routeMemory
	if path != "" {
		b, err := os.ReadFile(path + ".cache")
		if err == nil && json.Unmarshal(b, &m) != nil {
			return routeMemory{}
		}
	}
	return m
}

func (r *registry) saveMemoryLocked() {
	if r.path == "" {
		return
	}
	b, err := json.MarshalIndent(r.memory, "", "  ")
	if err == nil {
		err = fileutil.AtomicWriteFile(r.path+".cache", b, 0600)
	}
	if err != nil {
		slog.Warn("OpenRouter route cache unavailable", "error", err)
	}
}

func validModel(id string) bool {
	return modelID.MatchString(id) && !strings.HasPrefix(id, "preset/")
}

func (s *Session) rememberLocked(id string) {
	key := s.alias()
	shared.aliases[key] = id
	if !presetID.MatchString(WireModel(s.source.Model)) || shared.memory.Presets[key] == id {
		return
	}
	if shared.memory.Presets == nil {
		shared.memory.Presets = map[string]string{}
	}
	shared.memory.Presets[key] = id
	shared.saveMemoryLocked()
}

func (s *Session) RecordUpstream(name string) {
	if name == "" || len(name) > 256 {
		return
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	id := s.known()
	if id == "" || shared.memory.Recent[id] == name {
		return
	}
	if shared.memory.Recent == nil {
		shared.memory.Recent = map[string]string{}
	}
	shared.memory.Recent[id] = name
	shared.saveMemoryLocked()
}

func endpointName(rows []Endpoint, tag string) string {
	for _, row := range rows {
		if row.Tag == tag && len(row.Name) <= 256 {
			return strings.TrimSpace(row.Name)
		}
	}
	return ""
}

// Only persist names for global selections. A local override uses its own catalog.
func (r *registry) rememberEndpointLocked(id string, rows []Endpoint) {
	order := r.orders[id]
	if len(order) == 0 {
		return
	}
	key := id + "\x00" + order[0]
	name := endpointName(rows, order[0])
	if name == "" || r.memory.Names[key] == name {
		return
	}
	if r.memory.Names == nil {
		r.memory.Names = map[string]string{}
	}
	r.memory.Names[key] = name
	r.saveMemoryLocked()
}

func (r *registry) displayNameLocked(id, tag string) string {
	var name string
	if entry := r.models[id]; entry != nil {
		name = endpointName(entry.catalog.Rows, tag)
	}
	if name == "" {
		name = r.memory.Names[id+"\x00"+tag]
	}
	// A previous response may belong to a different selection in another pane.
	base, _, _ := strings.Cut(tag, "/")
	if last := r.memory.Recent[id]; last != "" && len(last) <= 256 && (strings.EqualFold(last, base) || strings.EqualFold(last, name)) {
		return last
	}
	return name
}

// A hint must never become a stream observation or trigger a change alert.
type RouteHint struct {
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
}

func (s *Session) Hint() *RouteHint {
	if s == nil {
		return nil
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	id := s.known()
	if id == "" {
		return nil
	}
	order := shared.orders[id]
	if p := s.localLocked(id); p != nil {
		order = p.order
	}
	if len(order) > 0 {
		name := shared.displayNameLocked(id, order[0])
		if name == "" {
			return nil
		}
		return &RouteHint{Name: name, Selected: true}
	}
	if name := shared.memory.Recent[id]; name != "" && len(name) <= 256 {
		return &RouteHint{Name: name}
	}
	return nil
}

var lookups singleflight.Group

func (s *Session) PendingPreset() string {
	if s == nil {
		return ""
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	id := s.known()
	if order := shared.orders[id]; len(order) > 0 && shared.displayNameLocked(id, order[0]) == "" {
		return WireModel(s.source.Model)
	}
	if presetID.MatchString(WireModel(s.source.Model)) && shared.aliases[s.alias()] == "" && (len(shared.orders) > 0 || shared.memory.Recent[id] != "") {
		return WireModel(s.source.Model)
	}
	return ""
}

func (s *Session) Warm(ctx context.Context) error {
	if s.PendingPreset() == "" {
		return nil
	}
	id, err := s.resolveModel(ctx, false)
	if err != nil {
		return err
	}
	// Upgrade old tag-only preferences without sending a chat request.
	shared.mu.Lock()
	order := shared.orders[id]
	if len(order) == 0 || shared.displayNameLocked(id, order[0]) != "" {
		shared.mu.Unlock()
		return nil
	}
	entry := shared.models[id]
	if entry == nil {
		entry = &modelCache{}
		shared.models[id] = entry
	}
	shared.mu.Unlock()
	_, err = s.routeTags(ctx, id, entry)
	return err
}

// Check a restored preset once per process or when the user requests a refresh.
// A response observed while lookup was in flight takes precedence.
func (s *Session) resolveModel(ctx context.Context, refresh bool) (string, error) {
	shared.mu.Lock()
	id, key := s.known(), s.alias()
	before := shared.aliases[key]
	shared.mu.Unlock()
	if id != "" && (!presetID.MatchString(WireModel(s.source.Model)) || (!refresh && before != "")) {
		return id, nil
	}
	lookup := lookups.DoChan(key, func() (any, error) {
		short, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		return s.source.resolve(short)
	})
	var result singleflight.Result
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result = <-lookup:
	}
	resolved, _ := result.Val.(string)
	err := result.Err
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if err == nil && shared.aliases[key] == before {
		s.rememberLocked(resolved)
	} else if err != nil && before == "" && id != "" && shared.aliases[key] == "" {
		shared.aliases[key] = id
	}
	if model := s.known(); model != "" {
		return model, nil
	}
	return "", err
}
