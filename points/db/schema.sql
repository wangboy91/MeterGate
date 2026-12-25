-- PointDesk owns this database. There are no foreign keys to other services.
CREATE TABLE IF NOT EXISTS applications (
 id text PRIMARY KEY, name text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS admin_accounts (
 username text PRIMARY KEY, password_hash text NOT NULL,
 role text NOT NULL CHECK(role IN ('platform','application')),
 app text REFERENCES applications(id),
 disabled boolean NOT NULL DEFAULT false,
 must_change boolean NOT NULL DEFAULT true,
 CHECK ((role='platform' AND app IS NULL) OR (role='application' AND app IS NOT NULL))
);
CREATE TABLE IF NOT EXISTS admin_sessions (
 token_hash text PRIMARY KEY,
 username text NOT NULL REFERENCES admin_accounts(username),
 expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS admin_sessions_user ON admin_sessions(username);
CREATE INDEX IF NOT EXISTS admin_sessions_expiry ON admin_sessions(expires_at);
CREATE TABLE IF NOT EXISTS admin_audit (
 seq bigserial PRIMARY KEY, actor text NOT NULL, action text NOT NULL,
 target text NOT NULL, role text NOT NULL, app text, disabled boolean NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS api_keys (
 app text NOT NULL REFERENCES applications, id text NOT NULL, name text NOT NULL,
 digest text NOT NULL UNIQUE, scope text NOT NULL CHECK(scope IN ('read','spend','fund','all')),
 revoked boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id)
);
CREATE TABLE IF NOT EXISTS currencies (
 app text NOT NULL REFERENCES applications, code text NOT NULL, name text NOT NULL,
 priority text NOT NULL, credit_limit bigint NOT NULL DEFAULT 0 CHECK(credit_limit>=0),
 disabled boolean NOT NULL DEFAULT false, PRIMARY KEY(app,code)
);
CREATE TABLE IF NOT EXISTS plans (
 app text NOT NULL, code text NOT NULL, version integer NOT NULL, currency text NOT NULL,
 name text NOT NULL, mode text NOT NULL CHECK(mode IN ('pre','post')),
 fixed bigint NOT NULL DEFAULT 0 CHECK(fixed>=0), rates jsonb NOT NULL, required text[] NOT NULL DEFAULT '{}',
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,code,version), FOREIGN KEY(app,currency) REFERENCES currencies
);
CREATE TABLE IF NOT EXISTS lots (
 app text NOT NULL, id text NOT NULL, member text NOT NULL, currency text NOT NULL,
 source text NOT NULL CHECK(source IN ('gift','purchase','membership')),
 amount bigint NOT NULL CHECK(amount>0), remaining bigint NOT NULL CHECK(remaining BETWEEN 0 AND amount),
 expires_at timestamptz, reversed boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(app,id),
 FOREIGN KEY(app,currency) REFERENCES currencies
);
CREATE INDEX IF NOT EXISTS lots_account ON lots(app,member,currency,expires_at);
CREATE TABLE IF NOT EXISTS orders (
 app text NOT NULL, id text NOT NULL, member text NOT NULL, currency text NOT NULL,
 plan text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 0, priority text NOT NULL,
 mode text NOT NULL CHECK(mode IN ('pre','post')),
 state text NOT NULL CHECK(state IN ('open','pending','settled','cancelled','partial','refunded')),
 budget bigint NOT NULL CHECK(budget>0), credit bigint NOT NULL DEFAULT 0 CHECK(credit>=0),
 due bigint NOT NULL DEFAULT 0 CHECK(due>=0), refunded bigint NOT NULL DEFAULT 0 CHECK(refunded BETWEEN 0 AND due),
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id), FOREIGN KEY(app,currency) REFERENCES currencies
);
CREATE INDEX IF NOT EXISTS order_account ON orders(app,member,currency,state);
CREATE TABLE IF NOT EXISTS allocations (
 seq bigserial PRIMARY KEY, app text NOT NULL, order_id text NOT NULL, lot_id text NOT NULL,
 original bigint NOT NULL CHECK(original>0), amount bigint NOT NULL CHECK(amount BETWEEN 0 AND original),
 FOREIGN KEY(app,order_id) REFERENCES orders, FOREIGN KEY(app,lot_id) REFERENCES lots
);
CREATE INDEX IF NOT EXISTS allocated_by_order ON allocations(app,order_id,seq);
CREATE TABLE IF NOT EXISTS items (
 app text NOT NULL, order_id text NOT NULL, id text NOT NULL, metric text NOT NULL,
 quantity bigint NOT NULL CHECK(quantity>0), rate bigint NOT NULL CHECK(rate>=0),
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(app,id),
 FOREIGN KEY(app,order_id) REFERENCES orders
);
CREATE INDEX IF NOT EXISTS items_by_order ON items(app,order_id,created_at);
-- A movement records the change to available lots, including reservations.
CREATE TABLE IF NOT EXISTS movements (
 seq bigserial PRIMARY KEY, app text NOT NULL, member text NOT NULL, currency text NOT NULL,
 action text NOT NULL, state text NOT NULL, reference text NOT NULL, amount bigint NOT NULL, delta bigint NOT NULL,
 available bigint NOT NULL, actor text NOT NULL, note text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), FOREIGN KEY(app,currency) REFERENCES currencies
);
CREATE INDEX IF NOT EXISTS movement_account ON movements(app,member,currency,seq DESC);
CREATE INDEX IF NOT EXISTS movement_app ON movements(app,seq DESC);
CREATE TABLE IF NOT EXISTS receipts (
 app text NOT NULL REFERENCES applications, id text NOT NULL, digest text NOT NULL, result jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(app,id)
);

-- Limit synchronous balance checks to live reservations, debt and unspent lots.
CREATE INDEX IF NOT EXISTS order_outstanding ON orders(app,member,currency)
 WHERE state IN ('open','pending') OR credit>0;
CREATE INDEX IF NOT EXISTS lots_live ON lots(app,member,currency,expires_at)
 WHERE remaining>0 AND NOT reversed;
CREATE INDEX IF NOT EXISTS orders_member_recent ON orders(app,member,created_at DESC,id);
CREATE INDEX IF NOT EXISTS lots_member_recent ON lots(app,member,created_at DESC,id);
CREATE INDEX IF NOT EXISTS movements_member_recent ON movements(app,member,seq DESC);
