-- +goose Up
-- +goose StatementBegin
-- T-001：内置 platform_admin 角色与平台权限/包管理许可。
-- 使用 ON CONFLICT DO NOTHING 保证重复迁移幂等，且不清除管理员后续手动追加的 deny 或调整。
INSERT INTO mw_role (id, name, description, system, created_at, updated_at)
VALUES (gen_random_uuid(), 'platform_admin', '内置平台管理员（权限管理与包管理许可）', true, now(), now())
ON CONFLICT (name) DO NOTHING;

INSERT INTO mw_grant (id, role_id, resource_id, action, effect, data_scope, created_at, created_by)
SELECT gen_random_uuid(), r.id, 'platform', a.action, 'allow', 'all', now(), 'system'
FROM mw_role r
CROSS JOIN (VALUES ('permission.manage'), ('package.manage')) AS a(action)
WHERE r.name = 'platform_admin'
ON CONFLICT (role_id, resource_id, action) DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM mw_role_assignment WHERE role_id IN (SELECT id FROM mw_role WHERE name = 'platform_admin');
DELETE FROM mw_grant WHERE role_id IN (SELECT id FROM mw_role WHERE name = 'platform_admin');
DELETE FROM mw_role WHERE name = 'platform_admin';
-- +goose StatementEnd
