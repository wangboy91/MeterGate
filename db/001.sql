BEGIN;
CREATE TABLE grants (
 app text NOT NULL, member text NOT NULL, source text NOT NULL,
 amount bigint NOT NULL CHECK(amount>0), expires timestamptz, reversed boolean NOT NULL DEFAULT false,
 PRIMARY KEY(app,source)
);
CREATE TABLE operations (
 app text NOT NULL, id text NOT NULL, member text NOT NULL, feature text NOT NULL,
 required text[] NOT NULL DEFAULT '{}', modality text NOT NULL DEFAULT '', kind text NOT NULL, digest text NOT NULL, state text NOT NULL, parent text NOT NULL DEFAULT '',
 points bigint NOT NULL CHECK(points>=0), created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id)
);
CREATE INDEX operations_member ON operations(app, member,created DESC);
CREATE INDEX children ON operations(app,parent);
CREATE TABLE allocations (
 app text NOT NULL, id text NOT NULL, source text NOT NULL, qty bigint NOT NULL CHECK(qty>0),
 PRIMARY KEY(app,id,source), FOREIGN KEY(app,id) REFERENCES operations, FOREIGN KEY(app,source) REFERENCES grants
);
CREATE TABLE events (
 seq bigserial PRIMARY KEY, app text NOT NULL, member text NOT NULL,id text NOT NULL,
 event text NOT NULL, points bigint NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 UNIQUE(app,id,event)
);
CREATE INDEX events_member ON events(app,member,seq DESC);
CREATE TABLE attempts (
 app text NOT NULL,id text NOT NULL, n int NOT NULL, provider text NOT NULL, model text NOT NULL,
 lane text NOT NULL, status int NOT NULL DEFAULT 0, input_units bigint, output_units bigint,
 reserved bigint NOT NULL, cost bigint, created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(app,id,n),FOREIGN KEY(app,id) REFERENCES operations
);
CREATE INDEX daily ON attempts(app,created);
COMMIT;
