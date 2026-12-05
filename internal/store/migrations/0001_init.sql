-- SubFusion initial schema. Mirrors docs/design/storage.md section "模式".
-- Timestamps are UTC RFC 3339 strings, booleans are 0/1 and JSON columns are TEXT.

CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE admin (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  password_hash TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL,
  csrf_token TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

CREATE TABLE sources (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  url TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL DEFAULT '',
  format TEXT NOT NULL,
  headers TEXT NOT NULL,              -- JSON object
  prefix TEXT NOT NULL,
  include TEXT NOT NULL DEFAULT '',
  exclude TEXT NOT NULL DEFAULT '',
  pseudo_filter TEXT NOT NULL,        -- JSON array
  disable_pseudo_filter INTEGER NOT NULL DEFAULT 0,
  hosts_policy TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  timeout_ms INTEGER NOT NULL,
  last_status TEXT NOT NULL,
  last_error TEXT NOT NULL DEFAULT '',
  last_fetched_at TEXT,
  etag TEXT NOT NULL DEFAULT '',
  last_modified TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE routings (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  model_yaml TEXT NOT NULL,
  import_meta TEXT NOT NULL DEFAULT '', -- JSON
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE routing_imports (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  routing_id TEXT NOT NULL REFERENCES routings(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  location TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  report TEXT NOT NULL                -- JSON
);

CREATE TABLE profiles (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  source_ids TEXT NOT NULL,           -- JSON array, ordered
  routing_id TEXT NOT NULL REFERENCES routings(id) ON DELETE RESTRICT,
  base_yaml TEXT NOT NULL DEFAULT '',
  output_mode TEXT NOT NULL,
  provider_interval INTEGER NOT NULL,
  provider_health_check INTEGER NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE current_configs (
  profile_id TEXT PRIMARY KEY REFERENCES profiles(id) ON DELETE CASCADE,
  generation TEXT NOT NULL,
  config_yaml TEXT NOT NULL,
  status TEXT NOT NULL,
  diagnostics TEXT NOT NULL,          -- JSON array
  stale INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);

CREATE TABLE provider_current (
  profile_id TEXT NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
  source_id TEXT NOT NULL,
  generation TEXT NOT NULL,
  provider_yaml TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  PRIMARY KEY (profile_id, source_id)
);

CREATE TABLE ruleset_approved (
  ruleset_id TEXT PRIMARY KEY,        -- URL 的稳定 hash
  url TEXT NOT NULL,
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  approved_at TEXT NOT NULL
);

CREATE TABLE ruleset_pending (
  ruleset_id TEXT PRIMARY KEY,
  url TEXT NOT NULL,
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  fetched_at TEXT NOT NULL
);

CREATE TABLE fetch_cache (
  kind TEXT NOT NULL,                 -- source / ruleset
  cache_key TEXT NOT NULL,            -- source id 或 ruleset url hash
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  etag TEXT NOT NULL DEFAULT '',
  last_modified TEXT NOT NULL DEFAULT '',
  fetched_at TEXT NOT NULL,
  PRIMARY KEY (kind, cache_key)
);

CREATE INDEX idx_sessions_expires ON sessions(expires_at);
CREATE INDEX idx_routing_imports_routing ON routing_imports(routing_id, position);
