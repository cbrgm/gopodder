-- Sessions of sync logins live in user_sessions. The old single-session
-- columns on users are unused.
DROP INDEX IF EXISTS idx_users_session_id;
ALTER TABLE users DROP COLUMN session_id;
ALTER TABLE users DROP COLUMN session_created;
