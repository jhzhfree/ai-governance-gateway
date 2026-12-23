BEGIN;
CREATE TABLE IF NOT EXISTS sec_approval (
 id text PRIMARY KEY, tenant text NOT NULL, subject text NOT NULL, binding text NOT NULL,
 execution text NOT NULL, summary jsonb NOT NULL, policy text NOT NULL,
 state text NOT NULL CHECK(state IN ('pending','approved','rejected','cancelled','redeemed')),
 expires timestamptz NOT NULL DEFAULT clock_timestamp()+interval '10 minutes',
 UNIQUE(tenant,subject,execution)
);
CREATE TABLE IF NOT EXISTS sec_event (
 id text PRIMARY KEY, tenant text NOT NULL, actor text NOT NULL, agent text NOT NULL,
 stage text NOT NULL, result jsonb NOT NULL, created timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS sec_event_recent ON sec_event(tenant,created DESC);
COMMIT;
