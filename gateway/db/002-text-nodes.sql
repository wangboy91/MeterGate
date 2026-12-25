-- Run after 001.sql, once, while writers are stopped. Existing requests
-- belong to the primary. The projection is derived entirely from attempts.
BEGIN;
ALTER TABLE requests ADD COLUMN IF NOT EXISTS execution_node text NOT NULL DEFAULT '';
LOCK TABLE attempts IN SHARE ROW EXCLUSIVE MODE;
CREATE TABLE daily_budget (
 app text NOT NULL, dimension text NOT NULL, subject text NOT NULL, day date NOT NULL,
 amount numeric NOT NULL,
 PRIMARY KEY(app,dimension,subject,day)
);
INSERT INTO daily_budget(app,dimension,subject,day,amount)
SELECT a.app, d.kind, d.subject, (a.created AT TIME ZONE 'UTC')::date,
 sum(coalesce(a.confirmed_cost,a.cost,a.reserved))
FROM attempts a JOIN requests r USING(app,id)
CROSS JOIN LATERAL (VALUES ('app',''), ('member',r.member), ('feature',r.feature), ('key',r.access_key_id)) d(kind,subject)
GROUP BY 1,2,3,4;

-- Ownership, request dimensions and attempt timestamps are immutable.
-- Settlement and operator corrections change the original UTC day atomically.
CREATE FUNCTION update_daily_budget() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 entry attempts%ROWTYPE;
 delta numeric := 0;
BEGIN
 IF TG_OP <> 'INSERT' THEN
   entry := OLD;
   delta := -coalesce(OLD.confirmed_cost,OLD.cost,OLD.reserved);
 END IF;
 IF TG_OP <> 'DELETE' THEN
   entry := NEW;
   delta := delta + coalesce(NEW.confirmed_cost,NEW.cost,NEW.reserved);
 END IF;
 IF delta <> 0 THEN
   INSERT INTO daily_budget(app,dimension,subject,day,amount)
   SELECT entry.app, d.kind, d.subject, (entry.created AT TIME ZONE 'UTC')::date, delta
   FROM requests r
   CROSS JOIN LATERAL (VALUES ('app',''), ('member',r.member), ('feature',r.feature), ('key',r.access_key_id)) d(kind,subject)
   WHERE r.app=entry.app AND r.id=entry.id
   ON CONFLICT (app,dimension,subject,day) DO UPDATE SET amount=daily_budget.amount+excluded.amount;
 END IF;
 RETURN NULL;
END;
$$;
CREATE TRIGGER budget_delta AFTER INSERT OR UPDATE OF confirmed_cost,cost,reserved OR DELETE ON attempts
 FOR EACH ROW EXECUTE FUNCTION update_daily_budget();
COMMIT;
