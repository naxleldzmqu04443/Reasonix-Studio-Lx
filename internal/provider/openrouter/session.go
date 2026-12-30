// Package openrouter holds the routing policy for each resolved model.
// Only the PC makes network requests. The wire omits transport and credentials.
package openrouter

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"reasonix/internal/fileutil"
)

type Source struct {
	Name   string
	Model  string
	Client *http.Client
	Key    func() string
}

type Gateway interface{ OpenRouterSource() *Source }

func Official(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "openrouter.ai", "api.openrouter.ai":
		return true
	}
	return false
}

// An empty list leaves the account, preset and extra_body defaults untouched.
// Never mutate the provider's shared extra_body or drop its privacy controls.
func Policy(existing any, order, ignore []string) map[string]any {
	m := map[string]any{}
	if prev, ok := existing.(map[string]any); ok {
		for k, v := range prev {
			switch k {
			case "ignore", "sort", "order", "only", "allow_fallbacks":
				continue
			}
			m[k] = v
		}
	}
	if len(ignore) > 0 {
		m["ignore"] = ignore
	}
	m["only"] = order
	m["order"] = order
	m["allow_fallbacks"] = false
	m["require_parameters"] = true
	return m
}

type Catalog struct {
	Scope        string     `json:"scope"`
	ModelVersion string     `json:"modelVersion"`
	Model        string     `json:"model"`
	Version      string     `json:"version"`
	At           int64      `json:"at"`
	Rows         []Endpoint `json:"rows"`
	Order        []string   `json:"order"`
}

type Session struct {
	source Source
	local  *localOrder // guarded by shared.mu
}
type localOrder struct {
	model, revision, token string
	order                  []string
}
type modelCache struct {
	fetch    sync.Mutex
	routes   *routeIndex
	catalog  Catalog // guarded by registry.mu
	revision string
}
type registry struct {
	memory  routeMemory
	mu      sync.Mutex
	path    string
	orders  map[string][]string
	aliases map[string]string
	models  map[string]*modelCache
}

var shared = registry{orders: map[string][]string{}, aliases: map[string]string{}, models: map[string]*modelCache{}}

// Persist only endpoint order, never a preset definition, key or price.
func LoadPreferences(path string) error {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	shared.orders = map[string][]string{}
	shared.aliases = map[string]string{}
	shared.models = map[string]*modelCache{}
	shared.memory = readMemory(path)
	var orders map[string][]string
	if err == nil {
		if err = json.Unmarshal(b, &orders); err != nil {
			return err
		}
		for model, tags := range orders {
			if !modelID.MatchString(model) {
				continue
			}
			for _, tag := range tags {
				if tagID.MatchString(tag) {
					shared.orders[model] = append(shared.orders[model], tag)
				}
			}
		}
	}
	shared.path = path
	return nil
}

func New(src Source) *Session { return &Session{source: src} }
func version() string {
	var buf [12]byte
	rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}

var modelID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*/[a-zA-Z0-9][a-zA-Z0-9_.:-]*$`)

func WireModel(id string) string {
	if strings.HasPrefix(id, "preset/") {
		return "@" + id
	}
	return id
}
func (s *Session) alias() string { return s.source.Name + "\x00" + WireModel(s.source.Model) }
func (s *Session) Observe(id string) {
	if !validModel(id) {
		return
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	s.rememberLocked(id)
}
func (s *Session) known() string {
	if id := shared.aliases[s.alias()]; id != "" {
		return id
	}
	id := WireModel(s.source.Model)
	if presetID.MatchString(id) {
		if cached := shared.memory.Presets[s.alias()]; validModel(cached) {
			return cached
		}
	}
	if modelID.MatchString(id) {
		return id
	}
	return ""
}
func (s *Session) Order(ctx context.Context) []string {
	shared.mu.Lock()
	resolve := len(shared.orders) > 0
	shared.mu.Unlock()
	if resolve {
		_, _ = s.resolveModel(ctx, false)
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if local := s.localLocked(s.known()); local != nil {
		return slices.Clone(local.order)
	}
	return slices.Clone(shared.orders[s.known()])
}

var stale = errors.New("路由信息已变化，请刷新后重试")

func (s *Session) localLocked(id string) *localOrder {
	if p := s.local; p != nil && p.model == id && shared.models[id] != nil && shared.models[id].revision == p.revision {
		return p
	}
	return nil
}

// nil inherits the model policy. An explicit empty slice keeps Auto local.
func (s *Session) Override() []string {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if p := s.localLocked(s.known()); p != nil {
		return slices.Clone(p.order)
	}
	return nil
}

func (s *Session) viewLocked(c Catalog) Catalog {
	c.Scope = "model"
	c.ModelVersion = c.Version
	if p := s.localLocked(c.Model); p != nil {
		c.Order = p.order
		c.Version += "." + p.token
		c.Scope = "session"
	}
	return c
}

func (s *Session) Select(v string, order []string) (Catalog, error) {
	return s.SelectScope(v, order, "model")
}

func (s *Session) SelectScope(v string, order []string, scope string) (Catalog, error) {
	shared.mu.Lock()
	defer shared.mu.Unlock()
	id := s.known()
	entry := shared.models[id]
	if entry == nil || v == "" || v != s.viewLocked(entry.catalog).Version {
		return Catalog{}, stale
	}
	seen := map[string]bool{}
	for _, tag := range order {
		if tag == "" || seen[tag] {
			return Catalog{}, errors.New("供应商无效或重复")
		}
		seen[tag] = true
	}
	if _, err := exclusions(order, tagsOf(entry.catalog.Rows)); err != nil {
		return Catalog{}, err
	}
	switch scope {
	case "session":
		s.local = &localOrder{model: id, revision: entry.revision, token: version(), order: append([]string{}, order...)}
		return s.viewLocked(entry.catalog), nil
	case "", "model":
	default:
		return Catalog{}, errors.New("无效的应用范围")
	}
	orders := maps.Clone(shared.orders)
	if len(order) == 0 {
		delete(orders, id)
	} else {
		orders[id] = slices.Clone(order)
	}
	if shared.path != "" {
		b, err := json.MarshalIndent(orders, "", "  ")
		if err != nil || fileutil.AtomicWriteFile(shared.path, b, 0600) != nil {
			return Catalog{}, errors.New("无法保存路由设置")
		}
	}
	shared.orders = orders
	shared.rememberEndpointLocked(id, entry.catalog.Rows)
	entry.catalog.Order = orders[id]
	entry.catalog.Version = version()
	entry.revision = entry.catalog.Version
	return s.viewLocked(entry.catalog), nil
}

func (s *Session) List(ctx context.Context, refresh bool) (Catalog, error) {
	id, err := s.resolveModel(ctx, refresh)
	if err != nil {
		return Catalog{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	shared.mu.Lock()
	entry := shared.models[id]
	if entry == nil {
		entry = &modelCache{}
		shared.models[id] = entry
	}
	shared.mu.Unlock()
	entry.fetch.Lock()
	defer entry.fetch.Unlock()
	shared.mu.Lock()
	if s.known() != id {
		shared.mu.Unlock()
		return Catalog{}, stale
	}
	prev := s.viewLocked(entry.catalog)
	shared.mu.Unlock()
	if !refresh && prev.At > 0 && len(prev.Rows) > 0 && time.Since(time.UnixMilli(prev.At)) < 2*time.Minute {
		return prev, nil
	}
	rows, err := s.source.load(ctx, id)
	shared.mu.Lock()
	defer shared.mu.Unlock()
	if s.known() != id {
		return Catalog{}, stale
	}
	if err != nil {
		if !refresh && prev.At > 0 {
			return s.viewLocked(entry.catalog), nil
		}
		if refresh || len(shared.orders[id]) == 0 {
			return Catalog{}, err
		}
		// An offline user must still be able to clear a manual restriction.
	}
	shared.rememberEndpointLocked(id, rows)
	entry.routes = &routeIndex{at: time.Now(), tags: tagsOf(rows)}
	entry.catalog = Catalog{Model: id, At: time.Now().UnixMilli(), Version: version(), Rows: rows, Order: shared.orders[id]}
	return s.viewLocked(entry.catalog), nil
}
