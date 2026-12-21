BEGIN;
ALTER TABLE operations ADD COLUMN IF NOT EXISTS access_key_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS operations_app_recent ON operations(app,created DESC,id DESC);
CREATE INDEX IF NOT EXISTS operations_route_recent ON operations(app,feature,alias,created DESC,id DESC) WHERE kind='call';
CREATE INDEX IF NOT EXISTS allocations_source ON allocations(app,source);
COMMIT;
