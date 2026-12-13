-- 每个对外模型绑定一个供应商。public_id = 供应商 slug + / + 上游模型名。
-- 原本挂了多条路由的模型不自动拆分，只写入差异清单，并继续走原来的路由。

ALTER TABLE providers ADD COLUMN IF NOT EXISTS slug TEXT;

UPDATE providers
SET slug = trim(both '-' from regexp_replace(lower(name), '[^a-z0-9]+', '-', 'g'))
WHERE slug IS NULL OR slug = '';

UPDATE providers SET slug = 'provider-' || id::text WHERE slug IS NULL OR slug = '';

UPDATE providers p
SET slug = p.slug || '-' || p.id::text
WHERE EXISTS (
    SELECT 1 FROM providers o WHERE o.slug = p.slug AND o.id < p.id
);

ALTER TABLE providers ALTER COLUMN slug SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS providers_slug_key ON providers(slug);

ALTER TABLE models ADD COLUMN IF NOT EXISTS public_id TEXT;
ALTER TABLE models ADD COLUMN IF NOT EXISTS provider_id BIGINT REFERENCES providers(id);
ALTER TABLE models ADD COLUMN IF NOT EXISTS upstream_model TEXT;
ALTER TABLE models ADD COLUMN IF NOT EXISTS vendor TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS model_name TEXT NOT NULL DEFAULT '';
ALTER TABLE models ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS model_migration_diffs (
    id BIGSERIAL PRIMARY KEY,
    model_id BIGINT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    alias TEXT NOT NULL,
    reason TEXT NOT NULL,
    routes JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO model_migration_diffs (model_id, alias, reason, routes)
SELECT m.id, m.alias, '模型原本挂了多条路由，未自动拆分',
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object(
               'route_id', r.id,
               'provider_id', r.provider_id,
               'provider', p.name,
               'slug', p.slug,
               'upstream_model', r.upstream_model,
               'priority', r.priority,
               'status', r.status
           ) ORDER BY r.priority, r.id)
           FROM model_routes r
           JOIN providers p ON p.id = r.provider_id
           WHERE r.model_id = m.id
       ), '[]'::jsonb)
FROM models m
WHERE (SELECT COUNT(*) FROM model_routes r WHERE r.model_id = m.id) > 1
  AND NOT EXISTS (SELECT 1 FROM model_migration_diffs d WHERE d.model_id = m.id);

UPDATE models m
SET provider_id = r.provider_id,
    upstream_model = r.upstream_model,
    vendor = CASE WHEN position('/' in r.upstream_model) > 0 THEN split_part(r.upstream_model, '/', 1) ELSE '' END,
    model_name = CASE WHEN position('/' in r.upstream_model) > 0 THEN substr(r.upstream_model, position('/' in r.upstream_model) + 1) ELSE r.upstream_model END,
    display_name = CASE WHEN m.display_name = '' THEN m.alias ELSE m.display_name END,
    public_id = p.slug || '/' || r.upstream_model
FROM model_routes r
JOIN providers p ON p.id = r.provider_id
WHERE r.model_id = m.id
  AND (SELECT COUNT(*) FROM model_routes x WHERE x.model_id = m.id) = 1
  AND (m.public_id IS NULL OR m.public_id = '');

UPDATE models
SET display_name = alias,
    model_name = CASE WHEN model_name = '' THEN alias ELSE model_name END,
    public_id = alias
WHERE public_id IS NULL OR public_id = '';

CREATE UNIQUE INDEX IF NOT EXISTS models_public_id_key ON models(public_id);
CREATE UNIQUE INDEX IF NOT EXISTS models_provider_upstream_key
    ON models(provider_id, upstream_model)
    WHERE provider_id IS NOT NULL AND upstream_model IS NOT NULL;

CREATE TABLE IF NOT EXISTS model_upstream_costs (
    model_id BIGINT PRIMARY KEY REFERENCES models(id) ON DELETE CASCADE,
    input_cost DOUBLE PRECISION,
    output_cost DOUBLE PRECISION,
    source TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS provider_model_snapshots (
    id BIGSERIAL PRIMARY KEY,
    provider_id BIGINT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ok BOOLEAN NOT NULL,
    error TEXT NOT NULL DEFAULT '',
    items JSONB NOT NULL DEFAULT '[]'::jsonb
);

CREATE INDEX IF NOT EXISTS idx_provider_model_snapshots_provider
    ON provider_model_snapshots(provider_id, fetched_at DESC);

ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS public_id TEXT;
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS requested_model TEXT;
