-- Isolated PUSH01 only. No Firebase identity/database migration.
CREATE TABLE push_installations (
 id TEXT PRIMARY KEY, revision INTEGER NOT NULL CHECK(revision>0), proof_hash TEXT NOT NULL, user_id TEXT NOT NULL REFERENCES users(id),
 session_id TEXT NOT NULL REFERENCES session_tokens(id), binding_id TEXT NOT NULL UNIQUE,
 token_hash TEXT NOT NULL UNIQUE, token_cipher BLOB NOT NULL, package_id TEXT NOT NULL,
 enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), updated_at TEXT NOT NULL, revoked_at TEXT
);
CREATE INDEX push_owner ON push_installations(user_id,enabled);
CREATE TABLE push_events (
 id TEXT PRIMARY KEY, attendance_id TEXT NOT NULL REFERENCES attendance_records(id),
 recipient_id TEXT NOT NULL REFERENCES users(id), kind TEXT NOT NULL CHECK(kind IN('student','lecturer')),
 created_at TEXT NOT NULL, expires_at TEXT NOT NULL,
 UNIQUE(attendance_id,recipient_id)
);
CREATE TABLE push_outbox (
 id TEXT PRIMARY KEY, event_id TEXT NOT NULL REFERENCES push_events(id),
 installation_id TEXT NOT NULL REFERENCES push_installations(id), binding_id TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN('QUEUED','LEASED','ACCEPTED','CANCELLED','DEAD')),
 attempts INTEGER NOT NULL DEFAULT 0, next_at TEXT NOT NULL, lease_id TEXT, lease_until TEXT,
 last_code TEXT, accepted_at TEXT, UNIQUE(event_id,installation_id,binding_id)
);
CREATE INDEX push_due ON push_outbox(state,next_at);
CREATE TRIGGER push_unbind_session AFTER UPDATE OF revoked_at ON session_tokens
WHEN NEW.revoked_at IS NOT NULL
BEGIN
 UPDATE push_installations SET enabled=0,revoked_at=NEW.revoked_at WHERE session_id=NEW.id;
 UPDATE push_outbox SET state='CANCELLED',last_code='SESSION_REVOKED'
 WHERE state IN('QUEUED','LEASED') AND installation_id IN(SELECT id FROM push_installations WHERE session_id=NEW.id);
END;
CREATE TRIGGER push_account_fence AFTER UPDATE OF status,role ON users
WHEN NEW.status<>OLD.status OR NEW.role<>OLD.role
BEGIN
 UPDATE push_installations SET enabled=0,revoked_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE user_id=NEW.id;
 UPDATE push_outbox SET state='CANCELLED',last_code='ACCOUNT_CHANGED' WHERE state IN('QUEUED','LEASED')
 AND installation_id IN(SELECT id FROM push_installations WHERE user_id=NEW.id);
END;
