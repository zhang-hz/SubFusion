-- Per-profile structured DNS model (JSON). An empty string marks a legacy
-- profile whose regular DNS fields still live in base_yaml.
ALTER TABLE profiles ADD COLUMN dns_config TEXT NOT NULL DEFAULT '';
