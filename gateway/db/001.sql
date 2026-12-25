BEGIN;

-- A request belongs to one application and one external member. A retry of
-- the same request never creates another logical call.
CREATE TABLE requests (
 app text NOT NULL, id text NOT NULL, member text NOT NULL, feature text NOT NULL,
 alias text NOT NULL, modality text NOT NULL, digest text NOT NULL,
 state text NOT NULL CHECK (state IN ('running','succeeded','failed','cancelled','review')),
 access_key_id text NOT NULL DEFAULT '', config_revision bigint NOT NULL,
 session_hash text NOT NULL DEFAULT '', access_mode text NOT NULL DEFAULT '',
 affinity_hit boolean NOT NULL DEFAULT false, token_reserve bigint NOT NULL DEFAULT 0,
 first_ms bigint, created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id)
);
CREATE INDEX requests_member ON requests(app,member,created DESC,id);
CREATE INDEX requests_recent ON requests(app,created DESC,id DESC);
CREATE INDEX requests_route ON requests(app,feature,alias,created DESC,id DESC);
CREATE INDEX requests_key ON requests(app,access_key_id,created DESC);
CREATE INDEX requests_running ON requests(app,member,feature) WHERE state='running';

-- Units are determined by modality. Money is integer micro-USD. Rates are
-- captured per 1000 units. NULL cost means unknown, never the reserved cap.
CREATE TABLE attempts (
 app text NOT NULL, id text NOT NULL, n int NOT NULL CHECK(n>0),
 provider text NOT NULL, model text NOT NULL, supplier text NOT NULL,
 protocol text NOT NULL, lane text NOT NULL, status int NOT NULL DEFAULT 0,
 input_units bigint, output_units bigint, cached_units bigint, cache_write bigint,
 provider_usage jsonb NOT NULL DEFAULT '{}', cost_unit text NOT NULL,
 input_rate bigint NOT NULL, output_rate bigint NOT NULL,
 cache_read_rate bigint, cache_write_rate bigint,
 reserved bigint NOT NULL CHECK(reserved>=0), cost bigint CHECK(cost>=0),
 confirmed_cost bigint CHECK(confirmed_cost>=0),
 created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id,n), FOREIGN KEY(app,id) REFERENCES requests(app,id)
);
CREATE INDEX attempts_daily ON attempts(app,created,id);

CREATE TABLE gateway_config (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL,
 document jsonb NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE admin_accounts (
 username text PRIMARY KEY,
 password_hash text NOT NULL,
 role text NOT NULL CHECK(role IN ('platform','application')),
 app text NOT NULL DEFAULT '',
 disabled boolean NOT NULL DEFAULT false,
 must_change boolean NOT NULL DEFAULT true
);
CREATE TABLE admin_sessions (
 token_hash text PRIMARY KEY,
 username text NOT NULL REFERENCES admin_accounts(username),
 expires timestamptz NOT NULL
);
CREATE INDEX session_expiry ON admin_sessions(expires);
CREATE TABLE config_audit (
 seq bigserial PRIMARY KEY,
 actor text NOT NULL,
 app text NOT NULL DEFAULT '',
 action text NOT NULL,
 target text NOT NULL,
 revision bigint,
 created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE request_logs (
 app text NOT NULL,id text NOT NULL,alias text NOT NULL,mode text NOT NULL,
 request_body text,response_body text,
 expires timestamptz NOT NULL,
 PRIMARY KEY(app,id), FOREIGN KEY(app,id) REFERENCES requests(app,id)
);
CREATE INDEX request_logs_expiry ON request_logs(expires);

CREATE TABLE media_jobs (
 app text NOT NULL,id text NOT NULL,member text NOT NULL,feature text NOT NULL,
 alias text NOT NULL,kind text NOT NULL,provider text NOT NULL,protocol text NOT NULL,
 poll_url text NOT NULL DEFAULT '',credential_cipher text NOT NULL DEFAULT '',
 credential_env text NOT NULL DEFAULT '',supplier text NOT NULL DEFAULT '',
 vendor_id text NOT NULL DEFAULT '',state text NOT NULL,
 body jsonb NOT NULL DEFAULT '{}',result jsonb,native boolean NOT NULL DEFAULT false,native_result jsonb,
 provider_snapshot jsonb NOT NULL DEFAULT '{}',
 next_poll timestamptz NOT NULL DEFAULT now(), created timestamptz NOT NULL DEFAULT now(),
 updated timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id),FOREIGN KEY(app,id) REFERENCES requests(app,id)
);
CREATE INDEX media_jobs_poll ON media_jobs(state,next_poll);
CREATE UNIQUE INDEX media_vendor_unique ON media_jobs(app,supplier,vendor_id) WHERE vendor_id<>'';
CREATE TABLE media_assets (
 app text NOT NULL, member text NOT NULL, id text NOT NULL, kind text NOT NULL,
 url text NOT NULL, expires timestamptz NOT NULL,
 PRIMARY KEY(app,member,id)
);
CREATE INDEX media_assets_expiry ON media_assets(expires);
CREATE TABLE usage_reconciliations (
 seq bigserial PRIMARY KEY, app text NOT NULL,id text NOT NULL,actor text NOT NULL,
 succeeded boolean NOT NULL,known boolean NOT NULL,input_units bigint,output_units bigint,cached_units bigint,
 evidence text NOT NULL,created timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(app,id) REFERENCES requests(app,id)
);
CREATE TABLE cost_reconciliations (
 seq bigserial PRIMARY KEY, app text NOT NULL,id text NOT NULL,n int NOT NULL,
 actor text NOT NULL, amount bigint NOT NULL, evidence text NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(app,id,n) REFERENCES attempts(app,id,n)
);
COMMIT;
