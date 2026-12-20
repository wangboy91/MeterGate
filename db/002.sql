BEGIN;
CREATE TABLE IF NOT EXISTS gateway_config (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL,
 document jsonb NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS admin_accounts (
 username text PRIMARY KEY,
 password_hash text NOT NULL,
 role text NOT NULL CHECK(role IN ('platform','application')),
 app text NOT NULL DEFAULT '',
 disabled boolean NOT NULL DEFAULT false,
 must_change boolean NOT NULL DEFAULT true
);
CREATE TABLE IF NOT EXISTS admin_sessions (
 token_hash text PRIMARY KEY,
 username text NOT NULL REFERENCES admin_accounts(username),
 expires timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS session_expiry ON admin_sessions(expires);
CREATE TABLE IF NOT EXISTS config_audit (
 seq bigserial PRIMARY KEY,
 actor text NOT NULL,
 app text NOT NULL DEFAULT '',
 action text NOT NULL,
 target text NOT NULL,
 revision bigint,
 created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS request_logs (
 app text NOT NULL,id text NOT NULL,alias text NOT NULL,mode text NOT NULL,
 request_body text,response_body text,
 expires timestamptz NOT NULL,
 PRIMARY KEY(app,id), FOREIGN KEY(app,id) REFERENCES operations(app,id)
);
CREATE INDEX IF NOT EXISTS request_logs_expiry ON request_logs(expires);
COMMIT;
