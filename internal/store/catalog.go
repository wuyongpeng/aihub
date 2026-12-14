package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// PlazaModel 是模型广场的只读行。结构里不放供应商、上游模型、成本和优先级。
type PlazaModel struct {
	ID               int64      `json:"id"`
	PublicID         string     `json:"public_id"`
	DisplayName      string     `json:"display_name"`
	Author           string     `json:"author"`
	Status           string     `json:"status"`
	Endpoints        []string   `json:"endpoints"`
	InputPrice       *float64   `json:"input_price"`
	OutputPrice      *float64   `json:"output_price"`
	CachedInputPrice *float64   `json:"cached_input_price,omitempty"`
	ReasoningPrice   *float64   `json:"reasoning_price,omitempty"`
	Currency         string     `json:"currency,omitempty"`
	Alias            string     `json:"-"`
	Description      string     `json:"description"`
	Category         string     `json:"category"`
	ReleasedAt       *time.Time `json:"released_at"`
	CreatedAt        time.Time  `json:"created_at"`
	VendorURL        string     `json:"vendor_url"`
	LogoURL          string     `json:"logo_url"`
	ContextWindow    *int       `json:"context_window"`
	Capabilities     []string   `json:"capabilities"`
}

func (s *PG) ListPlazaModels(ctx context.Context) ([]PlazaModel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, COALESCE(NULLIF(m.public_id, ''), m.alias), m.alias,
		       COALESCE(NULLIF(m.display_name, ''), m.alias), COALESCE(m.vendor, ''),
		       m.status, m.client_protocols, COALESCE(m.description, ''), COALESCE(m.category, ''),
		       m.released_at, m.created_at, COALESCE(m.vendor_url, ''), COALESCE(m.logo_url, ''),
		       m.context_window, COALESCE(m.capabilities, '{}')
		FROM models m
		ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlazaModel
	for rows.Next() {
		var m PlazaModel
		if err := rows.Scan(&m.ID, &m.PublicID, &m.Alias, &m.DisplayName, &m.Author, &m.Status, &m.Endpoints, &m.Description, &m.Category, &m.ReleasedAt, &m.CreatedAt, &m.VendorURL, &m.LogoURL, &m.ContextWindow, &m.Capabilities); err != nil {
			return nil, err
		}
		if m.Capabilities == nil {
			m.Capabilities = []string{}
		}
		if m.Status == "active" {
			m.Status = "available"
		} else {
			m.Status = "disabled"
		}
		if m.Endpoints == nil {
			m.Endpoints = []string{}
		}
		out = append(out, m)
	}
	if out == nil {
		out = []PlazaModel{}
	}
	return out, rows.Err()
}

func (s *PG) CatalogEndpoints(ctx context.Context, modelID int64, client []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.supported_endpoints
		FROM model_routes r
		JOIN providers p ON p.id = r.provider_id
		WHERE r.model_id = $1 AND r.status = 'active' AND p.status = 'active'`, modelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var endpoints []string
		if err := rows.Scan(&endpoints); err != nil {
			return nil, err
		}
		for _, ep := range endpoints {
			seen[ep] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, ep := range client {
		allowed[ep] = true
	}
	var out []string
	for _, ep := range []string{"chat", "responses", "messages"} {
		if !seen[ep] {
			continue
		}
		if len(allowed) > 0 && !allowed[ep] {
			continue
		}
		out = append(out, ep)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

type CatalogPrice struct {
	Input     float64
	Output    float64
	Cached    *float64
	Reasoning *float64
	Currency  string
	OK        bool
}

func (s *PG) CatalogPrice(ctx context.Context, modelID int64, at time.Time) (CatalogPrice, error) {
	var p CatalogPrice
	err := s.pool.QueryRow(ctx, `
		SELECT input_price, output_price, cached_input_price, reasoning_price, COALESCE(currency, '')
		FROM model_prices
		WHERE model_id=$1 AND effective_at <= $2
		  AND (effective_until IS NULL OR effective_until > $2)
		ORDER BY effective_at DESC
		LIMIT 1`, modelID, at).Scan(&p.Input, &p.Output, &p.Cached, &p.Reasoning, &p.Currency)
	if err == pgx.ErrNoRows {
		return CatalogPrice{}, nil
	}
	if err != nil {
		return CatalogPrice{}, err
	}
	p.OK = true
	if p.Currency == "USD" {
		p.Input, _ = ScaleUSD(p.Input, "USD")
		p.Output, _ = ScaleUSD(p.Output, "USD")
		p.Cached = ScaleUSDPtr(p.Cached, "USD")
		p.Reasoning = ScaleUSDPtr(p.Reasoning, "USD")
		p.Currency = "CNY"
	}
	return p, nil
}
