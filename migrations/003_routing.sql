-- 路由策略。不改 models、model_routes、tokens 的列。

ALTER TABLE admin_users
    ADD COLUMN IF NOT EXISTS project_id BIGINT REFERENCES projects(id) ON DELETE SET NULL;

CREATE TABLE IF NOT EXISTS routing_policies (
    id BIGSERIAL PRIMARY KEY,
    scope TEXT NOT NULL,
    project_id BIGINT REFERENCES projects(id) ON DELETE CASCADE,
    sort_strategy TEXT,
    default_model_id BIGINT REFERENCES models(id) ON DELETE RESTRICT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by TEXT NOT NULL DEFAULT '',
    CONSTRAINT routing_policies_scope CHECK (scope IN ('global', 'project')),
    CONSTRAINT routing_policies_sort CHECK (sort_strategy IS NULL OR sort_strategy IN ('price', 'throughput', 'latency')),
    CONSTRAINT routing_policies_scope_project CHECK (
        (scope = 'global' AND project_id IS NULL) OR
        (scope = 'project' AND project_id IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS routing_policies_one_global
    ON routing_policies (scope) WHERE scope = 'global';
CREATE UNIQUE INDEX IF NOT EXISTS routing_policies_one_project
    ON routing_policies (project_id) WHERE scope = 'project';

-- 上游成本按端点存放。没有记录时视为彼此相同，再按 priority。
CREATE TABLE IF NOT EXISTS route_upstream_costs (
    model_route_id BIGINT PRIMARY KEY REFERENCES model_routes(id) ON DELETE CASCADE,
    input_cost DOUBLE PRECISION NOT NULL
);

ALTER TABLE usage_records
    ADD COLUMN IF NOT EXISTS sort_strategy TEXT;

-- 演示控制台的普通账号属于 Eva。没有这个项目时不更新任何行。
UPDATE admin_users u
SET project_id = p.id
FROM projects p
WHERE u.username = 'user' AND u.project_id IS NULL AND p.name = 'Eva';
