package store

import (
	"context"
	"sync"
	"time"

	"aihub/internal/usage"
)

// Mem 是给测试用的内存仓储，不替代 PostgreSQL。
type Mem struct {
	mu      sync.Mutex
	PingErr error

	apps   map[int64]*Application
	keys   map[string]int64
	models map[string]*ResolvedModel
	prices map[int64]Price
	users  map[string]int64
	nextU  int64
	usage  []usage.Record
}

func NewMem() *Mem {
	return &Mem{
		apps:   map[int64]*Application{},
		keys:   map[string]int64{},
		models: map[string]*ResolvedModel{},
		prices: map[int64]Price{},
		users:  map[string]int64{},
	}
}

func (m *Mem) PutApp(app Application, keyHash string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := app
	m.apps[app.ID] = &cp
	if keyHash != "" {
		m.keys[keyHash] = app.ID
	}
}

func (m *Mem) PutModel(model ResolvedModel, price *Price) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := model
	cp.Routes = append([]Route(nil), model.Routes...)
	m.models[model.Alias] = &cp
	if price != nil {
		m.prices[model.ID] = *price
	}
}

func (m *Mem) Usage() []usage.Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]usage.Record, len(m.usage))
	copy(out, m.usage)
	return out
}

func (m *Mem) Ping(ctx context.Context) error { return m.PingErr }

func (m *Mem) Authenticate(ctx context.Context, keyHash string) (*Principal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.keys[keyHash]
	if !ok {
		return nil, ErrNotFound
	}
	app := m.apps[id]
	if app == nil || app.Status != "active" {
		return nil, ErrNotFound
	}
	p := &Principal{ApplicationID: app.ID, Name: app.Name, KeyID: 1}
	if app.TenantID != nil {
		p.TenantID = *app.TenantID
	}
	return p, nil
}

func (m *Mem) UpsertEndUser(ctx context.Context, appID int64, externalID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := itoa(appID) + ":" + externalID
	if id, ok := m.users[k]; ok {
		return id, nil
	}
	m.nextU++
	m.users[k] = m.nextU
	return m.nextU, nil
}

func (m *Mem) UpsertSession(ctx context.Context, appID int64, endUserID *int64, externalSessionID string) error {
	return nil
}

func (m *Mem) ResolveModel(ctx context.Context, alias string) (*ResolvedModel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	model, ok := m.models[alias]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *model
	cp.Routes = append([]Route(nil), model.Routes...)
	cp.Protocols = append([]string(nil), model.Protocols...)
	return &cp, nil
}

func (m *Mem) ListModels(ctx context.Context) ([]PublicModel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PublicModel
	for alias := range m.models {
		out = append(out, PublicModel{ID: alias, OwnedBy: "aihub"})
	}
	return out, nil
}

func (m *Mem) CurrentPrice(ctx context.Context, modelID int64, at time.Time) (Price, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.prices[modelID]
	return p, ok, nil
}

func (m *Mem) Limits(ctx context.Context, appID int64) (Limits, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	app, ok := m.apps[appID]
	if !ok {
		return Limits{}, ErrNotFound
	}
	return Limits{RPM: app.RPMLimit, TPM: app.TPMLimit, Concurrency: app.Concurrency}, nil
}

func (m *Mem) InsertUsage(ctx context.Context, rows []usage.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage = append(m.usage, rows...)
	return nil
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
