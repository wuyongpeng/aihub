package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// ProviderSlug 把供应商名收成对外 ID 的第一段：小写，只保留字母、数字和连字符。
func ProviderSlug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	dash := false
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "provider"
	}
	return out
}

func ValidSlug(slug string) bool {
	return slugPattern.MatchString(slug) && !strings.Contains(slug, "/")
}

// SplitUpstream 按第一个斜杠拆作者和模型名。没有斜杠时作者为空。
func SplitUpstream(upstream string) (vendor, modelName string) {
	upstream = strings.TrimSpace(upstream)
	if i := strings.Index(upstream, "/"); i >= 0 {
		return upstream[:i], upstream[i+1:]
	}
	return "", upstream
}

func PublicID(slug, upstream string) string {
	return slug + "/" + upstream
}

type modelHit struct {
	ID            int64
	Alias         string
	PublicID      string
	Protocols     []string
	ProviderID    *int64
	UpstreamModel string
	Status        string
}

func (s *PG) resolveModel(ctx context.Context, requested string) (*ResolvedModel, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return nil, ErrNotFound
	}
	if slug, upstream, ok := splitProviderID(requested); ok {
		exists, err := s.providerSlugExists(ctx, slug)
		if err != nil {
			return nil, err
		}
		if exists {
			hit, err := s.modelByProviderUpstream(ctx, slug, upstream)
			if err != nil {
				return nil, err
			}
			if hit == nil {
				return nil, ErrNotFound
			}
			return s.resolvedFromHits(ctx, []modelHit{*hit}, true)
		}
		hit, err := s.modelByPublicID(ctx, requested)
		if err != nil {
			return nil, err
		}
		if hit != nil {
			return s.resolvedFromHits(ctx, []modelHit{*hit}, true)
		}
	}
	hits, err := s.modelsByName(ctx, requested)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		hit, err := s.modelByAliasOrPublic(ctx, requested)
		if err != nil {
			return nil, err
		}
		if hit == nil {
			return nil, ErrNotFound
		}
		hits = []modelHit{*hit}
	}
	return s.resolvedFromHits(ctx, hits, len(hits) == 1)
}

func splitProviderID(requested string) (slug, upstream string, ok bool) {
	i := strings.Index(requested, "/")
	if i <= 0 || i == len(requested)-1 {
		return "", "", false
	}
	return requested[:i], requested[i+1:], true
}

func (s *PG) providerSlugExists(ctx context.Context, slug string) (bool, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM providers WHERE slug=$1`, slug).Scan(&n)
	return n > 0, err
}

func (s *PG) modelByProviderUpstream(ctx context.Context, slug, upstream string) (*modelHit, error) {
	return s.scanHit(ctx, `
		SELECT m.id, m.alias, m.public_id, m.client_protocols, m.provider_id, COALESCE(m.upstream_model, ''), m.status
		FROM models m
		JOIN providers p ON p.id = m.provider_id
		WHERE p.slug=$1 AND m.upstream_model=$2 AND m.status='active'
	`, slug, upstream)
}

func (s *PG) modelByPublicID(ctx context.Context, publicID string) (*modelHit, error) {
	return s.scanHit(ctx, `
		SELECT id, alias, public_id, client_protocols, provider_id, COALESCE(upstream_model, ''), status
		FROM models WHERE public_id=$1 AND status='active'
	`, publicID)
}

func (s *PG) modelByAliasOrPublic(ctx context.Context, name string) (*modelHit, error) {
	hit, err := s.scanHit(ctx, `
		SELECT id, alias, public_id, client_protocols, provider_id, COALESCE(upstream_model, ''), status
		FROM models WHERE alias=$1 AND status='active'
	`, name)
	if err != nil || hit != nil {
		return hit, err
	}
	return s.modelByPublicID(ctx, name)
}

func (s *PG) modelsByName(ctx context.Context, name string) ([]modelHit, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, alias, public_id, client_protocols, provider_id, COALESCE(upstream_model, ''), status
		FROM models
		WHERE model_name=$1 AND status='active' AND provider_id IS NOT NULL
		ORDER BY id
	`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []modelHit
	for rows.Next() {
		hit, err := scanModelHit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, hit)
	}
	return out, rows.Err()
}

func (s *PG) scanHit(ctx context.Context, q string, args ...any) (*modelHit, error) {
	hit, err := scanModelHit(s.pool.QueryRow(ctx, q, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &hit, nil
}

func scanModelHit(row pgx.Row) (modelHit, error) {
	var hit modelHit
	err := row.Scan(&hit.ID, &hit.Alias, &hit.PublicID, &hit.Protocols, &hit.ProviderID, &hit.UpstreamModel, &hit.Status)
	return hit, err
}

func (s *PG) resolvedFromHits(ctx context.Context, hits []modelHit, exact bool) (*ResolvedModel, error) {
	if len(hits) == 0 {
		return nil, ErrNotFound
	}
	var protocols []string
	seen := map[string]bool{}
	out := &ResolvedModel{Alias: hits[0].Alias, PublicID: hits[0].PublicID}
	if len(hits) == 1 {
		out.ID = hits[0].ID
	}
	for _, hit := range hits {
		for _, p := range hit.Protocols {
			if !seen[p] {
				seen[p] = true
				protocols = append(protocols, p)
			}
		}
		routes, err := s.routesForHit(ctx, hit, exact)
		if err != nil {
			return nil, err
		}
		out.Routes = append(out.Routes, routes...)
	}
	out.Protocols = protocols
	if len(out.Routes) == 0 {
		return out, nil
	}
	return out, nil
}

func (s *PG) routesForHit(ctx context.Context, hit modelHit, exact bool) ([]Route, error) {
	if hit.ProviderID != nil && hit.UpstreamModel != "" {
		route, err := s.boundRoute(ctx, hit)
		if err != nil || route == nil {
			return nil, err
		}
		return []Route{*route}, nil
	}
	// 未拆分的多路由模型继续使用原来的上游顺序，保证迁移后仍可用。
	return s.legacyRoutes(ctx, hit)
}

func (s *PG) boundRoute(ctx context.Context, hit modelHit) (*Route, error) {
	var (
		route           Route
		enc             []byte
		fb, idle, total int
		endpoints       []string
		supports        bool
		cost            *float64
	)
	err := s.pool.QueryRow(ctx, `
		SELECT p.id, p.name, p.protocol_family, p.supports_responses, p.supported_endpoints, p.base_url, p.path_prefix, p.upstream_key_enc,
		       p.timeout_first_byte_ms, p.timeout_idle_ms, p.timeout_total_ms,
		       -- 价格目录只是参考值，币种也不统一，不参与按成本排序。
		       CASE WHEN c.source = 'catalog' THEN NULL ELSE c.input_cost END
		FROM providers p
		LEFT JOIN model_upstream_costs c ON c.model_id=$2
		WHERE p.id=$1 AND p.status='active'
	`, *hit.ProviderID, hit.ID).Scan(
		&route.ProviderID, &route.ProviderName, &route.ProtocolFamily, &supports, &endpoints, &route.BaseURL, &route.PathPrefix, &enc,
		&fb, &idle, &total, &cost,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(endpoints) > 0 {
		supports = false
		for _, ep := range endpoints {
			if ep == "responses" {
				supports = true
			}
		}
	}
	key := ""
	if s.box != nil && len(enc) > 0 {
		plain, err := s.box.Open(enc)
		if err != nil {
			return nil, fmt.Errorf("decrypt provider key: %w", err)
		}
		key = plain
	}
	route.SupportsResponses = supports
	route.SupportedEndpoints = endpoints
	route.UpstreamKey = key
	route.UpstreamModel = hit.UpstreamModel
	route.Priority = 10
	route.ID = hit.ID
	route.UpstreamCost = cost
	route.FirstByte = time.Duration(fb) * time.Millisecond
	route.Idle = time.Duration(idle) * time.Millisecond
	route.Total = time.Duration(total) * time.Millisecond
	route.ModelID = hit.ID
	route.PublicID = hit.PublicID
	return &route, nil
}

func (s *PG) legacyRoutes(ctx context.Context, hit modelHit) ([]Route, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.provider_id, p.name, p.protocol_family, p.supports_responses, p.supported_endpoints, p.base_url, p.path_prefix, p.upstream_key_enc,
		       r.upstream_model, r.priority, c.input_cost,
		       p.timeout_first_byte_ms, p.timeout_idle_ms, p.timeout_total_ms
		FROM model_routes r
		JOIN providers p ON p.id = r.provider_id AND p.status='active'
		LEFT JOIN route_upstream_costs c ON c.model_route_id = r.id
		WHERE r.model_id=$1 AND r.status='active'
		ORDER BY r.priority, r.id
	`, hit.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Route
	for rows.Next() {
		var (
			route           Route
			enc             []byte
			supports        bool
			endpoints       []string
			fb, idle, total int
			cost            *float64
		)
		if err := rows.Scan(&route.ID, &route.ProviderID, &route.ProviderName, &route.ProtocolFamily, &supports, &endpoints, &route.BaseURL, &route.PathPrefix, &enc, &route.UpstreamModel, &route.Priority, &cost, &fb, &idle, &total); err != nil {
			return nil, err
		}
		if len(endpoints) > 0 {
			supports = false
			for _, ep := range endpoints {
				if ep == "responses" {
					supports = true
				}
			}
		}
		if s.box != nil && len(enc) > 0 {
			plain, err := s.box.Open(enc)
			if err != nil {
				return nil, fmt.Errorf("decrypt provider key: %w", err)
			}
			route.UpstreamKey = plain
		}
		route.SupportsResponses = supports
		route.SupportedEndpoints = endpoints
		route.UpstreamCost = cost
		route.FirstByte = time.Duration(fb) * time.Millisecond
		route.Idle = time.Duration(idle) * time.Millisecond
		route.Total = time.Duration(total) * time.Millisecond
		route.ModelID = hit.ID
		route.PublicID = hit.PublicID
		out = append(out, route)
	}
	return out, rows.Err()
}

type MigrationDiff struct {
	ModelID int64           `json:"model_id"`
	Alias   string          `json:"alias"`
	Reason  string          `json:"reason"`
	Routes  json.RawMessage `json:"routes"`
}

func (s *PG) ListModelMigrationDiffs(ctx context.Context) ([]MigrationDiff, error) {
	rows, err := s.pool.Query(ctx, `SELECT model_id, alias, reason, routes FROM model_migration_diffs ORDER BY model_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MigrationDiff
	for rows.Next() {
		var d MigrationDiff
		if err := rows.Scan(&d.ModelID, &d.Alias, &d.Reason, &d.Routes); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
