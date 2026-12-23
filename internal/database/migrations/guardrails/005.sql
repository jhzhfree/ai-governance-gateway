ALTER TABLE sec_route_control
 ADD COLUMN IF NOT EXISTS input_limit integer NOT NULL DEFAULT 65536 CHECK (input_limit BETWEEN 1 AND 65536),
 ADD COLUMN IF NOT EXISTS previous_limit integer CHECK (previous_limit BETWEEN 1 AND 65536),
 ADD COLUMN IF NOT EXISTS draft jsonb;
