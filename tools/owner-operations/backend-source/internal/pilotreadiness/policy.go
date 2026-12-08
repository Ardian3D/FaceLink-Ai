// Package pilotreadiness evaluates candidate deployment prerequisites, not user
// supplied authorization. It never starts a service or enables human processing.
package pilotreadiness

import (
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotkeys"
	"github.com/google/uuid"
	"time"
)

// Participant is an operator-supplied prerequisite record, not proof of consent
// or a participant identity provisioning endpoint. Runtime must revalidate the
// server consent ledger and scope for every future biometric operation.
type Participant struct {
	PersonID, ConsentReference, NoticeDigest string
	ConsentExpiresAt                         time.Time
	Adult, Voluntary                         bool
}

type Policy struct {
	PilotID, NoticeVersion, NoticeDigest, DecisionReference                  string
	ClassID, DeviceID, ReviewerID                                            string
	StartsAt, EndsAt                                                         time.Time
	KeyPolicy                                                                pilotkeys.Policy
	RetentionApproved, BackupDecisionApproved, AdultConsentProcedureApproved bool
	Participants                                                             []Participant
}

// There is no runtime switch here. Human contracts remain unimplemented and
// synthetic guards remain mandatory even if deployment paperwork is complete.
const HumanRuntimeImplemented = false

func Blockers(p Policy, now time.Time) []string {
	out := []string{}
	if p.DecisionReference == "" {
		out = append(out, "OWNER_DECISION_MISSING")
	}
	if p.PilotID == "" || p.ClassID == "" || p.DeviceID == "" || p.ReviewerID == "" {
		out = append(out, "PILOT_SCOPE_MISSING")
	}
	digestValid := len(p.NoticeDigest) == 64
	for _, v := range p.NoticeDigest {
		if !(v >= '0' && v <= '9' || v >= 'a' && v <= 'f') {
			digestValid = false
		}
	}
	if p.NoticeVersion == "" || p.NoticeVersion == "synthetic-v1" || !digestValid {
		out = append(out, "HUMAN_NOTICE_MISSING")
	}
	if p.StartsAt.IsZero() || !p.EndsAt.After(p.StartsAt) || now.Before(p.StartsAt) || !now.Before(p.EndsAt) {
		out = append(out, "PILOT_WINDOW_INVALID")
	}
	if p.KeyPolicy != pilotkeys.DPAPIPersistent && p.KeyPolicy != pilotkeys.Disposable {
		out = append(out, "KEY_POLICY_UNSELECTED")
	}
	if !p.RetentionApproved || !p.BackupDecisionApproved {
		out = append(out, "RETENTION_BACKUP_UNDECIDED")
	}
	if !p.AdultConsentProcedureApproved {
		out = append(out, "PARTICIPANT_CONSENT_PROCEDURE_MISSING")
	}
	validParticipants := len(p.Participants) > 0 && len(p.Participants) <= 10
	seen := map[string]bool{}
	for _, participant := range p.Participants {
		id, err := uuid.Parse(participant.PersonID)
		if err != nil || id == uuid.Nil || seen[id.String()] || participant.ConsentReference == "" || participant.NoticeDigest != p.NoticeDigest || !participant.Adult || !participant.Voluntary || !participant.ConsentExpiresAt.After(now) || participant.ConsentExpiresAt.Before(p.EndsAt) {
			validParticipants = false
		}
		seen[id.String()] = true
	}
	if !validParticipants {
		out = append(out, "PARTICIPANT_ALLOWLIST_INVALID")
	}
	if !HumanRuntimeImplemented {
		out = append(out, "HUMAN_RUNTIME_DISABLED")
	}
	return out
}
