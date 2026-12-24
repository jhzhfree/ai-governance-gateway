ALTER TABLE sec_route_control
 ADD COLUMN IF NOT EXISTS content_rules jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(content_rules)='object'),
 ADD COLUMN IF NOT EXISTS previous_rules jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(previous_rules)='object');
