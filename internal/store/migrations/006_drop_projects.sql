-- 去掉项目。令牌、限流、路由、终端用户和用量都归到控制台账号。
-- 已有项目及其令牌、调用记录是演示数据，直接删除。

ALTER TABLE admin_users
    ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'active',
    ADD COLUMN IF NOT EXISTS rpm_limit INT NOT NULL DEFAULT 60,
    ADD COLUMN IF NOT EXISTS tpm_limit INT NOT NULL DEFAULT 100000,
    ADD COLUMN IF NOT EXISTS concurrency_limit INT NOT NULL DEFAULT 10;

ALTER TABLE admin_users DROP CONSTRAINT IF EXISTS admin_users_status;
ALTER TABLE admin_users
    ADD CONSTRAINT admin_users_status CHECK (status IN ('active', 'disabled'));

DELETE FROM routing_policies WHERE scope = 'project';
DELETE FROM usage_records;
DELETE FROM sessions;
DELETE FROM end_users;
DELETE FROM tokens;

ALTER TABLE tokens DROP CONSTRAINT IF EXISTS tokens_project_id_fkey;
DROP INDEX IF EXISTS idx_tokens_project;
ALTER TABLE tokens DROP COLUMN IF EXISTS project_id;
ALTER TABLE tokens ADD COLUMN IF NOT EXISTS user_id BIGINT REFERENCES admin_users(id) ON DELETE CASCADE;
ALTER TABLE tokens ALTER COLUMN user_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_tokens_user ON tokens(user_id);

ALTER TABLE end_users DROP CONSTRAINT IF EXISTS end_users_project_id_external_user_id_key;
ALTER TABLE end_users DROP CONSTRAINT IF EXISTS end_users_project_id_fkey;
ALTER TABLE end_users DROP COLUMN IF EXISTS project_id;
ALTER TABLE end_users ADD COLUMN IF NOT EXISTS user_id BIGINT REFERENCES admin_users(id) ON DELETE CASCADE;
ALTER TABLE end_users ALTER COLUMN user_id SET NOT NULL;
ALTER TABLE end_users DROP CONSTRAINT IF EXISTS end_users_user_id_external_user_id_key;
ALTER TABLE end_users ADD CONSTRAINT end_users_user_id_external_user_id_key UNIQUE (user_id, external_user_id);

ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_project_id_external_session_id_key;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_project_id_fkey;
DROP INDEX IF EXISTS idx_usage_session;
ALTER TABLE sessions DROP COLUMN IF EXISTS project_id;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS user_id BIGINT REFERENCES admin_users(id) ON DELETE CASCADE;
ALTER TABLE sessions ALTER COLUMN user_id SET NOT NULL;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_user_id_external_session_id_key;
ALTER TABLE sessions ADD CONSTRAINT sessions_user_id_external_session_id_key UNIQUE (user_id, external_session_id);

ALTER TABLE usage_records DROP CONSTRAINT IF EXISTS usage_records_project_id_fkey;
DROP INDEX IF EXISTS idx_usage_project_created;
ALTER TABLE usage_records DROP COLUMN IF EXISTS project_id;
ALTER TABLE usage_records ADD COLUMN IF NOT EXISTS user_id BIGINT REFERENCES admin_users(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_usage_user_created ON usage_records(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_session ON usage_records(user_id, session_id);

DROP INDEX IF EXISTS routing_policies_one_project;
ALTER TABLE routing_policies DROP CONSTRAINT IF EXISTS routing_policies_scope_project;
ALTER TABLE routing_policies DROP CONSTRAINT IF EXISTS routing_policies_scope;
ALTER TABLE routing_policies DROP CONSTRAINT IF EXISTS routing_policies_project_id_fkey;
ALTER TABLE routing_policies DROP COLUMN IF EXISTS project_id;
ALTER TABLE routing_policies ADD COLUMN IF NOT EXISTS user_id BIGINT REFERENCES admin_users(id) ON DELETE CASCADE;
ALTER TABLE routing_policies
    ADD CONSTRAINT routing_policies_scope CHECK (scope IN ('global', 'user'));
ALTER TABLE routing_policies DROP CONSTRAINT IF EXISTS routing_policies_scope_user;
ALTER TABLE routing_policies
    ADD CONSTRAINT routing_policies_scope_user CHECK (
        (scope = 'global' AND user_id IS NULL) OR
        (scope = 'user' AND user_id IS NOT NULL)
    );
CREATE UNIQUE INDEX IF NOT EXISTS routing_policies_one_user
    ON routing_policies (user_id) WHERE scope = 'user';

ALTER TABLE admin_users DROP CONSTRAINT IF EXISTS admin_users_project_id_fkey;
ALTER TABLE admin_users DROP COLUMN IF EXISTS project_id;

DROP TABLE IF EXISTS projects;
