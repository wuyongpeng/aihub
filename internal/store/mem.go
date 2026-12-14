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

	accounts map[int64]*Account
	keys     map[string]int64
	models   map[string]*ResolvedModel
	prices   map[int64]Price
	users    map[string]int64
	nextU    int64
	usage    []usage.Record
	expires  *time.Time
	scope    string
	allowed  []string
	routing  map[int64]RoutingDecision
}

func NewMem() *Mem {
	return &Mem{
		accounts: map[int64]*Account{},
		keys:     map[string]int64{},
		models:   map[string]*ResolvedModel{},
		prices:   map[int64]Price{},
		users:    map[string]int64{},
	}
}

func (m *Mem) SetRouting(userID int64, d RoutingDecision) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.routing == nil {
		m.routing = map[int64]RoutingDecision{}
	}
	if d.SortStrategy == "" {
		d.SortStrategy = "price"
	}
	d.AppliedSort = "price"
	m.routing[userID] = d
}

func (m *Mem) EffectiveRouting(ctx context.Context, userID int64) (RoutingDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.routing[userID]; ok {
		d.AppliedSort = "price"
		return d, nil
	}
	return RoutingDecision{SortStrategy: "price", AppliedSort: "price"}, nil
}

func (m *Mem) SetTokenPolicy(expires *time.Time, mode string, allowed []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expires = expires
	m.scope = mode
	m.allowed = append([]string(nil), allowed...)
}

func (m *Mem) PutAccount(account Account, keyHash string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := account
	m.accounts[account.ID] = &cp
	if keyHash != "" {
		m.keys[keyHash] = account.ID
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
	account := m.accounts[id]
	if account == nil || account.Status != "active" {
		return nil, ErrNotFound
	}
	p := &Principal{
		UserID: account.ID, Name: account.Username, TokenID: 1,
		ExpiresAt: m.expires, ModelScopeMode: m.scope, AllowedModels: append([]string(nil), m.allowed...),
	}
	return p, nil
}

func (m *Mem) UpsertEndUser(ctx context.Context, userID int64, externalID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := itoa(userID) + ":" + externalID
	if id, ok := m.users[k]; ok {
		return id, nil
	}
	m.nextU++
	m.users[k] = m.nextU
	return m.nextU, nil
}

func (m *Mem) UpsertSession(ctx context.Context, userID int64, endUserID *int64, externalSessionID string) error {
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

func (m *Mem) Limits(ctx context.Context, userID int64) (Limits, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	account, ok := m.accounts[userID]
	if !ok {
		return Limits{}, ErrNotFound
	}
	return Limits{RPM: account.RPMLimit, TPM: account.TPMLimit, TPD: account.TPDLimit, Concurrency: account.Concurrency, DailySpend: account.DailySpend, TotalSpend: account.TotalSpend}, nil
}

func (m *Mem) Spend(ctx context.Context, userID int64) (float64, float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	start := time.Now().Truncate(24 * time.Hour)
	var today, total float64
	for _, row := range m.usage {
		if row.UserID == nil || *row.UserID != userID || row.Cost == nil {
			continue
		}
		total += *row.Cost
		if !row.CreatedAt.Before(start) {
			today += *row.Cost
		}
	}
	return today, total, nil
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
