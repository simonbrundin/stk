-- Seed data for development

-- Create test users
INSERT INTO users (email, name, password) VALUES
    ('admin@example.com', 'Admin User', '$2a$10$example.hash'),
    ('test@example.com', 'Test User', '$2a$10$example.hash'),
    ('demo@example.com', 'Demo User', '$2a$10$example.hash')
ON CONFLICT (email) DO NOTHING;

-- Create some audit entries. audit_log har ingen unik nyckel, så raderna
-- guardas med NOT EXISTS för att seeds ska gå att köra om.
INSERT INTO audit_log (user_id, action, entity_type, entity_id, details)
SELECT u.id, s.action, s.entity_type, s.entity_id, s.details
FROM (VALUES
    ('admin@example.com', 'login',  'session', NULL::bigint, '{"ip": "127.0.0.1"}'::jsonb),
    ('test@example.com',  'create', 'project', 1::bigint,
     '{"name": "Test Project"}'::jsonb),
    ('demo@example.com',  'update', 'project', 1::bigint,
     '{"field": "name", "value": "Updated Project"}'::jsonb)
) AS s(email, action, entity_type, entity_id, details)
JOIN users u ON u.email = s.email
WHERE NOT EXISTS (
    SELECT 1 FROM audit_log a WHERE a.user_id = u.id AND a.action = s.action
);
