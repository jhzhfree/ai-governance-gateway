CREATE TABLE IF NOT EXISTS sec_route_control (
 tenant text NOT NULL, application text NOT NULL, scope text NOT NULL,
 paused boolean NOT NULL DEFAULT false,
 revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
 changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (tenant, application, scope)
);
