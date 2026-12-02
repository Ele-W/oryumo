-- 独立数据库只管理 V2 资源，不读取或改写旧版 clients/tasks/hosts 文件。
CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash BLOB NOT NULL,
  active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  csrf_hash TEXT NOT NULL,
  owner_user_id TEXT NOT NULL REFERENCES users(id),
  expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_expiry ON sessions(expires_at);
CREATE TABLE IF NOT EXISTS devices (
  id TEXT PRIMARY KEY,
  owner_user_id TEXT NOT NULL REFERENCES users(id),
  name TEXT NOT NULL,
  platform TEXT NOT NULL CHECK(platform IN ('windows','macos','linux','other')),
  status TEXT NOT NULL CHECK(status IN ('pending','registered','revoked')),
  created_at INTEGER NOT NULL,
  UNIQUE(id, owner_user_id)
);
CREATE TABLE IF NOT EXISTS enrollment_codes (
  code_hash TEXT PRIMARY KEY,
  owner_user_id TEXT NOT NULL,
  device_id TEXT NOT NULL UNIQUE,
  expires_at INTEGER NOT NULL,
  FOREIGN KEY(device_id, owner_user_id) REFERENCES devices(id, owner_user_id)
);
CREATE TABLE IF NOT EXISTS device_credentials (
  token_hash TEXT PRIMARY KEY,
  owner_user_id TEXT NOT NULL,
  device_id TEXT NOT NULL UNIQUE,
  FOREIGN KEY(device_id, owner_user_id) REFERENCES devices(id, owner_user_id)
);
CREATE TABLE IF NOT EXISTS tunnels (
  id TEXT PRIMARY KEY,
  owner_user_id TEXT NOT NULL REFERENCES users(id),
  device_id TEXT NOT NULL,
  name TEXT NOT NULL,
  protocol TEXT NOT NULL CHECK(protocol IN ('tcp','http')),
  target TEXT NOT NULL,
  public_endpoint TEXT NOT NULL,
  enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
  version INTEGER NOT NULL CHECK(version > 0),
  state TEXT NOT NULL CHECK(state IN ('pending_engine','paused','device_revoked')),
  created_at INTEGER NOT NULL,
  UNIQUE(id, owner_user_id),
  FOREIGN KEY(device_id, owner_user_id) REFERENCES devices(id, owner_user_id)
);
-- 端口和域名在全部账户之间唯一；暂停时保留预留，避免恢复时被抢占。
CREATE TABLE IF NOT EXISTS public_bindings (
  kind TEXT NOT NULL,
  value TEXT NOT NULL,
  tunnel_id TEXT NOT NULL UNIQUE REFERENCES tunnels(id) ON DELETE CASCADE,
  PRIMARY KEY(kind, value)
);
CREATE TABLE IF NOT EXISTS config_revisions (
  owner_user_id TEXT NOT NULL,
  tunnel_id TEXT NOT NULL,
  version INTEGER NOT NULL,
  snapshot TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY(tunnel_id, version),
  FOREIGN KEY(tunnel_id, owner_user_id) REFERENCES tunnels(id, owner_user_id)
);
-- 与快照同一事务提交；调和器应用最新期望快照并记录对应事件结果。
CREATE TABLE IF NOT EXISTS outbox_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  owner_user_id TEXT NOT NULL,
  tunnel_id TEXT NOT NULL,
  version INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','applied','failed')),
  created_at INTEGER NOT NULL,
  UNIQUE(tunnel_id, version),
  FOREIGN KEY(tunnel_id, version) REFERENCES config_revisions(tunnel_id, version),
  FOREIGN KEY(tunnel_id, owner_user_id) REFERENCES tunnels(id, owner_user_id)
);
CREATE TABLE IF NOT EXISTS audit_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  owner_user_id TEXT NOT NULL REFERENCES users(id),
  action TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS devices_owner ON devices(owner_user_id);
CREATE INDEX IF NOT EXISTS tunnels_owner ON tunnels(owner_user_id);
CREATE INDEX IF NOT EXISTS audit_owner ON audit_events(owner_user_id, id);
PRAGMA user_version = 1;
