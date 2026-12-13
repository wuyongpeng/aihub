package store

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// RoutingDecision 是某个项目此刻生效的路由策略。
// AppliedSort 是数据面真正用来排序的策略。吞吐量优先和延迟最低尚未实现，实际按价格优先。
type RoutingDecision struct {
	SortStrategy string
	AppliedSort  string
	ModelID      *int64
	ModelAlias   string
	ModelStatus  string
}

// PolicyRecord 是库里的一行策略。Has 为假表示这一层没有记录。
type PolicyRecord struct {
	Sort        *string
	ModelID     *int64
	UpdatedAt   time.Time
	UpdatedBy   string
	UpdatedRole string
	Has         bool
}

// ConsoleRole 只用于没有角色记录的旧数据。新账号的角色以 admin_users.role 为准。
func ConsoleRole(username string) string {
	if username == "user" {
		return "user"
	}
	return "admin"
}

func (row PolicyRecord) WrittenByUser() bool {
	if row.UpdatedRole == "user" {
		return true
	}
	if row.UpdatedRole == "admin" {
		return false
	}
	return ConsoleRole(row.UpdatedBy) == "user"
}

// OrderRoutes 按上游成本升序排列端点，成本相同再按 priority、端点 id。
// 没有成本记录的端点彼此相同，不会排到有成本的端点前面。
// 返回值是实际使用的策略。规划中的策略也返回 price。
func OrderRoutes(routes []Route, strategy string) string {
	sort.Slice(routes, func(i, j int) bool {
		if c := compareCost(routes[i].UpstreamCost, routes[j].UpstreamCost); c != 0 {
			return c < 0
		}
		if routes[i].Priority != routes[j].Priority {
			return routes[i].Priority < routes[j].Priority
		}
		return routes[i].ID < routes[j].ID
	})
	return "price"
}

func compareCost(a, b *float64) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return 1
	}
	if b == nil {
		return -1
	}
	if *a < *b {
		return -1
	}
	if *a > *b {
		return 1
	}
	return 0
}

func (s *PG) EffectiveRouting(ctx context.Context, projectID int64) (RoutingDecision, error) {
	global, err := s.policyByScope(ctx, `
		SELECT p.sort_strategy, p.default_model_id, p.updated_at, p.updated_by, COALESCE(u.role, '')
		FROM routing_policies p
		LEFT JOIN admin_users u ON u.username = p.updated_by
		WHERE p.scope='global'`)
	if err != nil {
		return RoutingDecision{}, err
	}
	project, err := s.policyByScope(ctx, `
		SELECT p.sort_strategy, p.default_model_id, p.updated_at, p.updated_by, COALESCE(u.role, '')
		FROM routing_policies p
		LEFT JOIN admin_users u ON u.username = p.updated_by
		WHERE p.scope='project' AND p.project_id=$1`, projectID)
	if err != nil {
		return RoutingDecision{}, err
	}
	sortName, _, modelID, _ := MergePolicy(project, global)
	out := RoutingDecision{SortStrategy: sortName, AppliedSort: "price", ModelID: modelID}
	if modelID != nil {
		var alias, status string
		err := s.pool.QueryRow(ctx, `SELECT alias, status FROM models WHERE id=$1`, *modelID).Scan(&alias, &status)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return RoutingDecision{}, err
		}
		if err == nil {
			out.ModelAlias = alias
			out.ModelStatus = status
		}
	}
	return out, nil
}

func (s *PG) policyByScope(ctx context.Context, q string, args ...any) (PolicyRecord, error) {
	var row PolicyRecord
	err := s.pool.QueryRow(ctx, q, args...).Scan(&row.Sort, &row.ModelID, &row.UpdatedAt, &row.UpdatedBy, &row.UpdatedRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return PolicyRecord{}, nil
	}
	if err != nil {
		return PolicyRecord{}, err
	}
	row.Has = true
	return row, nil
}

// MergePolicy 的取值顺序：用户写的整行覆盖 → 管理员的单项覆盖 → 全局 → 内置。
// 用户写入的空默认模型表示明确不设默认，不再继承全局。
func MergePolicy(project, global PolicyRecord) (sortName, sortSource string, modelID *int64, modelSource string) {
	sortName = "price"
	sortSource = "builtin"
	modelSource = "builtin"
	if global.Has {
		if global.Sort != nil && *global.Sort != "" {
			sortName = *global.Sort
			sortSource = "global"
		}
		if global.ModelID != nil {
			modelID = global.ModelID
			modelSource = "global"
		}
	}
	if !project.Has {
		return sortName, sortSource, modelID, modelSource
	}
	if project.WrittenByUser() {
		sortName = "price"
		if project.Sort != nil && *project.Sort != "" {
			sortName = *project.Sort
		}
		return sortName, "project", project.ModelID, "project"
	}
	if project.Sort != nil && *project.Sort != "" {
		sortName = *project.Sort
		sortSource = "project"
	}
	if project.ModelID != nil {
		modelID = project.ModelID
		modelSource = "project"
	}
	return sortName, sortSource, modelID, modelSource
}

func (s *PG) ConsoleProject(ctx context.Context, username string) (int64, error) {
	var id *int64
	err := s.pool.QueryRow(ctx, `SELECT project_id FROM admin_users WHERE username=$1`, username).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) || id == nil {
		return 0, ErrNotFound
	}
	return *id, err
}

func (s *PG) SetConsoleProject(ctx context.Context, username string, projectID int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE admin_users SET project_id=$2 WHERE username=$1`, username, projectID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type CatalogModel struct {
	ID     int64  `json:"id"`
	Alias  string `json:"alias"`
	Status string `json:"status"`
}

func (s *PG) ListCatalogModels(ctx context.Context) ([]CatalogModel, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, alias, status FROM models ORDER BY alias, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CatalogModel
	for rows.Next() {
		var m CatalogModel
		if err := rows.Scan(&m.ID, &m.Alias, &m.Status); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if out == nil {
		out = []CatalogModel{}
	}
	return out, rows.Err()
}

func (s *PG) ListProjectBriefs(ctx context.Context) ([]Project, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM projects ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []Project{}
	}
	return out, rows.Err()
}

func (s *PG) AllPolicies(ctx context.Context) (PolicyRecord, map[int64]PolicyRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.scope, p.project_id, p.sort_strategy, p.default_model_id, p.updated_at, p.updated_by, COALESCE(u.role, '')
		FROM routing_policies p
		LEFT JOIN admin_users u ON u.username = p.updated_by
	`)
	if err != nil {
		return PolicyRecord{}, nil, err
	}
	defer rows.Close()
	var global PolicyRecord
	byProject := map[int64]PolicyRecord{}
	for rows.Next() {
		var scope string
		var projectID *int64
		var row PolicyRecord
		if err := rows.Scan(&scope, &projectID, &row.Sort, &row.ModelID, &row.UpdatedAt, &row.UpdatedBy, &row.UpdatedRole); err != nil {
			return PolicyRecord{}, nil, err
		}
		row.Has = true
		if scope == "global" {
			global = row
			continue
		}
		if projectID != nil {
			byProject[*projectID] = row
		}
	}
	return global, byProject, rows.Err()
}

func (s *PG) UpsertGlobalPolicy(ctx context.Context, sort string, modelID *int64, by string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO routing_policies (scope, project_id, sort_strategy, default_model_id, updated_at, updated_by)
		VALUES ('global', NULL, $1, $2, now(), $3)
		ON CONFLICT (scope) WHERE scope = 'global'
		DO UPDATE SET sort_strategy = EXCLUDED.sort_strategy,
		              default_model_id = EXCLUDED.default_model_id,
		              updated_at = now(),
		              updated_by = EXCLUDED.updated_by
	`, sort, modelID, by)
	return err
}

func (s *PG) UpsertProjectPolicy(ctx context.Context, projectID int64, sort *string, modelID *int64, by string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO routing_policies (scope, project_id, sort_strategy, default_model_id, updated_at, updated_by)
		VALUES ('project', $1, $2, $3, now(), $4)
		ON CONFLICT (project_id) WHERE scope = 'project'
		DO UPDATE SET sort_strategy = EXCLUDED.sort_strategy,
		              default_model_id = EXCLUDED.default_model_id,
		              updated_at = now(),
		              updated_by = EXCLUDED.updated_by
	`, projectID, sort, modelID, by)
	return err
}

func (s *PG) DeleteProjectPolicy(ctx context.Context, projectID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM routing_policies WHERE scope='project' AND project_id=$1`, projectID)
	return err
}

func (s *PG) ProjectPolicy(ctx context.Context, projectID int64) (PolicyRecord, error) {
	return s.policyByScope(ctx, `
		SELECT p.sort_strategy, p.default_model_id, p.updated_at, p.updated_by, COALESCE(u.role, '')
		FROM routing_policies p
		LEFT JOIN admin_users u ON u.username = p.updated_by
		WHERE p.scope='project' AND p.project_id=$1
	`, projectID)
}

// TokenAllowsAlias 为真表示该项目至少有一枚启用中的令牌可以使用这个模型。
func (s *PG) TokenAllowsAlias(ctx context.Context, projectID int64, alias string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM tokens
			WHERE project_id=$1 AND status='active'
			  AND (
			    model_scope_mode = 'all'
			    OR (model_scope_mode = 'allowlist' AND $2 = ANY(allowed_models))
			  )
		)
	`, projectID, alias).Scan(&ok)
	return ok, err
}
