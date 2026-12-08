-- FL-FIX01-P0: synthetic/disposable rollout only. No historical backfill or repair.
-- A reason string is NOT proof. Store.Logout writes auth.logout only after
-- current/previous refresh proof, inside the same BEGIN IMMEDIATE transaction.
-- Persist classification so later audit retention cannot change cleanup policy.
ALTER TABLE session_tokens ADD COLUMN enrollment_logout_verified INTEGER NOT NULL DEFAULT 0 CHECK(enrollment_logout_verified IN (0,1));

CREATE INDEX enrollment_logout_audit_proof ON audit_events(entity_id,actor_id)
 WHERE action='auth.logout' AND actor_type='user' AND entity_type='session_token' AND result='success';

DROP TRIGGER enrollment_session_fence;
CREATE TRIGGER enrollment_session_fence AFTER UPDATE OF revoked_at,revoked_reason,user_id,access_expires_at,refresh_expires_at,absolute_expires_at ON session_tokens
WHEN NEW.revoked_at IS NOT OLD.revoked_at OR NEW.revoked_reason IS NOT OLD.revoked_reason
 OR NEW.user_id IS NOT OLD.user_id OR NEW.access_expires_at<OLD.access_expires_at
 OR NEW.refresh_expires_at<OLD.refresh_expires_at OR NEW.absolute_expires_at<OLD.absolute_expires_at BEGIN
 UPDATE session_tokens SET enrollment_epoch=enrollment_epoch+1,
  enrollment_logout_verified=CASE WHEN
   OLD.revoked_at IS NULL AND OLD.revoked_reason IS NULL
   AND NEW.revoked_at IS NOT NULL AND NEW.revoked_reason='logout'
   AND NEW.user_id IS OLD.user_id
   AND NEW.access_hash IS OLD.access_hash AND NEW.refresh_hash IS OLD.refresh_hash
   AND NEW.prev_refresh_hash IS OLD.prev_refresh_hash
   AND NEW.access_expires_at IS OLD.access_expires_at
   AND NEW.refresh_expires_at IS OLD.refresh_expires_at
   AND NEW.absolute_expires_at IS OLD.absolute_expires_at
   AND EXISTS(SELECT 1 FROM audit_events a WHERE a.action='auth.logout'
    AND a.actor_type='user' AND a.actor_id=OLD.user_id
    AND a.entity_type='session_token' AND a.entity_id=OLD.id AND a.result='success')
  THEN 1 ELSE 0 END WHERE id=NEW.id;
 UPDATE people SET biometric_epoch=biometric_epoch+1 WHERE account_user_id=OLD.user_id
  AND NOT EXISTS(SELECT 1 FROM session_tokens WHERE id=NEW.id AND enrollment_logout_verified=1);
END;

DROP TRIGGER enrollment_session_delete_fence;
CREATE TRIGGER enrollment_session_delete_fence AFTER DELETE ON session_tokens
WHEN NOT (OLD.enrollment_logout_verified=1 AND OLD.revoked_at IS NOT NULL AND OLD.revoked_reason='logout') BEGIN
 UPDATE people SET biometric_epoch=biometric_epoch+1 WHERE account_user_id=OLD.user_id;
END;
