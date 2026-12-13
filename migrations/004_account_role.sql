-- 控制台账号的角色。已有账号保持原来的规则：user 是普通用户，其余是管理员。
-- 之后通过注册接口创建的账号默认是 user。

ALTER TABLE admin_users
    ADD COLUMN IF NOT EXISTS role TEXT;

UPDATE admin_users
SET role = CASE WHEN username = 'user' THEN 'user' ELSE 'admin' END
WHERE role IS NULL OR role = '';

ALTER TABLE admin_users ALTER COLUMN role SET DEFAULT 'user';
ALTER TABLE admin_users ALTER COLUMN role SET NOT NULL;

ALTER TABLE admin_users DROP CONSTRAINT IF EXISTS admin_users_role;
ALTER TABLE admin_users
    ADD CONSTRAINT admin_users_role CHECK (role IN ('admin', 'user'));
