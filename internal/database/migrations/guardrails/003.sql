-- Only EAC write routes use this ledger. Never persist the business payload.
CREATE TABLE IF NOT EXISTS sec_business_receipt (
 decision_id text PRIMARY KEY REFERENCES sec_dispatch(decision_id),
 owner_binding text NOT NULL,
 upstream_id text,
 business_status text NOT NULL DEFAULT 'UNKNOWN',
 changed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
