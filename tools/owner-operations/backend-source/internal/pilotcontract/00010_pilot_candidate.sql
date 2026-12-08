-- Isolated candidate migration. Never copied into the canonical ledger/runtime.
CREATE TABLE pilot_candidate_grants (
 pilot_id TEXT NOT NULL, person_id TEXT NOT NULL, grant_id TEXT NOT NULL UNIQUE,
 notice_digest TEXT NOT NULL CHECK(length(notice_digest)=64),
 adult INTEGER NOT NULL CHECK(adult=1), voluntary INTEGER NOT NULL CHECK(voluntary=1),
 granted_at TEXT NOT NULL, expires_at TEXT NOT NULL, withdrawn_at TEXT,
 data_class TEXT NOT NULL CHECK(data_class='OFFLINE_CONTRACT_FIXTURE'),
 PRIMARY KEY(pilot_id,person_id)
);
CREATE TABLE pilot_candidate_audit (
 id TEXT PRIMARY KEY, occurred_at TEXT NOT NULL, pilot_id TEXT NOT NULL,
 action TEXT NOT NULL CHECK(action IN ('CONSENT_GRANTED','CONSENT_WITHDRAWN'))
);
