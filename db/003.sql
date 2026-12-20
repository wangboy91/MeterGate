BEGIN;
ALTER TABLE grants ADD COLUMN IF NOT EXISTS currency text NOT NULL DEFAULT 'general';
ALTER TABLE operations ADD COLUMN IF NOT EXISTS currency text NOT NULL DEFAULT 'general';
ALTER TABLE operations ADD COLUMN IF NOT EXISTS debit_mode text NOT NULL DEFAULT 'pre';
ALTER TABLE operations ADD COLUMN IF NOT EXISTS credit bigint NOT NULL DEFAULT 0 CHECK(credit>=0);
ALTER TABLE operations ADD COLUMN IF NOT EXISTS billing jsonb NOT NULL DEFAULT '{}';
ALTER TABLE operations ADD COLUMN IF NOT EXISTS usage_milli bigint;
ALTER TABLE operations ADD COLUMN IF NOT EXISTS expected_milli bigint NOT NULL DEFAULT 0;
ALTER TABLE operations ADD COLUMN IF NOT EXISTS due bigint;
ALTER TABLE operations ADD COLUMN IF NOT EXISTS alias text NOT NULL DEFAULT '';
ALTER TABLE operations ADD COLUMN IF NOT EXISTS config_revision bigint;
ALTER TABLE events ADD COLUMN IF NOT EXISTS currency text NOT NULL DEFAULT 'general';
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS cached_units bigint;
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS input_rate bigint NOT NULL DEFAULT 0;
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS output_rate bigint NOT NULL DEFAULT 0;
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS protocol text NOT NULL DEFAULT '';
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS supplier text NOT NULL DEFAULT '';
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS cost_unit text NOT NULL DEFAULT 'units';
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS provider_usage jsonb NOT NULL DEFAULT '{}';
ALTER TABLE attempts ADD COLUMN IF NOT EXISTS confirmed_cost bigint CHECK(confirmed_cost>=0);
CREATE INDEX IF NOT EXISTS grants_wallet ON grants(app,member,currency);
CREATE INDEX IF NOT EXISTS operations_wallet ON operations(app,member,currency,state);
CREATE TABLE IF NOT EXISTS media_jobs (
 app text NOT NULL,id text NOT NULL,member text NOT NULL,feature text NOT NULL,
 alias text NOT NULL,kind text NOT NULL,provider text NOT NULL,protocol text NOT NULL,
 poll_url text NOT NULL DEFAULT '',credential_cipher text NOT NULL DEFAULT '',
 credential_env text NOT NULL DEFAULT '',supplier text NOT NULL DEFAULT '',
 vendor_id text NOT NULL DEFAULT '',state text NOT NULL,
 body jsonb NOT NULL DEFAULT '{}',result jsonb,native boolean NOT NULL DEFAULT false,native_result jsonb,
 pricing jsonb NOT NULL DEFAULT '{}',provider_snapshot jsonb NOT NULL DEFAULT '{}',
 next_poll timestamptz NOT NULL DEFAULT now(), created timestamptz NOT NULL DEFAULT now(),
 updated timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id),FOREIGN KEY(app,id) REFERENCES operations(app,id)
);
CREATE INDEX IF NOT EXISTS media_jobs_poll ON media_jobs(state,next_poll);
CREATE UNIQUE INDEX IF NOT EXISTS media_vendor_unique ON media_jobs(app,supplier,vendor_id) WHERE vendor_id<>'';
CREATE TABLE IF NOT EXISTS media_assets (
 app text NOT NULL, member text NOT NULL, id text NOT NULL, kind text NOT NULL,
 url text NOT NULL, expires timestamptz NOT NULL,
 PRIMARY KEY(app,member,id)
);
CREATE INDEX IF NOT EXISTS media_assets_expiry ON media_assets(expires);
CREATE TABLE IF NOT EXISTS usage_reconciliations (
 seq bigserial PRIMARY KEY, app text NOT NULL,id text NOT NULL,actor text NOT NULL,
 delivered boolean NOT NULL,known boolean NOT NULL,input_units bigint,output_units bigint,cached_units bigint,
 evidence text NOT NULL,created timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(app,id) REFERENCES operations(app,id)
);
CREATE TABLE IF NOT EXISTS cost_reconciliations (
 seq bigserial PRIMARY KEY, app text NOT NULL,id text NOT NULL,n int NOT NULL,
 actor text NOT NULL, amount bigint NOT NULL, evidence text NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(app,id,n) REFERENCES attempts(app,id,n)
);
COMMIT;
