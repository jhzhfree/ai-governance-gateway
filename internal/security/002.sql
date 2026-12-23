CREATE TABLE IF NOT EXISTS sec_dispatch (
 tenant text NOT NULL, subject text NOT NULL, execution text NOT NULL,
 decision_id text NOT NULL UNIQUE, created timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,subject,execution)
);
