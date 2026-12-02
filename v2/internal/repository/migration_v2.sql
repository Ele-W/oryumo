-- 状态扩展需要重建 CHECK 约束；由迁移器在外键检查关闭的独立事务内执行。
CREATE TABLE tunnels_v2 (
  id TEXT PRIMARY KEY,
  owner_user_id TEXT NOT NULL REFERENCES users(id),
  device_id TEXT NOT NULL,
  name TEXT NOT NULL,
  protocol TEXT NOT NULL CHECK(protocol IN ('tcp','http')),
  target TEXT NOT NULL,
  public_endpoint TEXT NOT NULL,
  enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
  version INTEGER NOT NULL CHECK(version > 0),
  state TEXT NOT NULL CHECK(state IN ('pending_engine','waiting_device','running','apply_failed','paused','device_revoked')),
  created_at INTEGER NOT NULL,
  applied_version INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  UNIQUE(id, owner_user_id),
  FOREIGN KEY(device_id, owner_user_id) REFERENCES devices(id, owner_user_id)
);
INSERT INTO tunnels_v2(id,owner_user_id,device_id,name,protocol,target,public_endpoint,enabled,version,state,created_at)
SELECT id,owner_user_id,device_id,name,protocol,target,public_endpoint,enabled,version,state,created_at FROM tunnels;
DROP TABLE tunnels;
ALTER TABLE tunnels_v2 RENAME TO tunnels;
CREATE INDEX tunnels_owner ON tunnels(owner_user_id);
PRAGMA user_version = 2;
