package pilotreadiness

import (
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotkeys"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultAndEvenCompletePaperworkCannotEnableHumanMode(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	if len(Blockers(Policy{}, now)) < 6 {
		t.Fatal("missing prerequisite admitted")
	}
	p := Policy{PilotID: "dummy", ClassID: "dummy", DeviceID: "dummy", ReviewerID: "dummy", NoticeVersion: "human-pilot-DRAFT", NoticeDigest: strings.Repeat("a", 64), DecisionReference: "UNIT_TEST_NOT_OWNER_APPROVAL", StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), KeyPolicy: pilotkeys.DPAPIPersistent, RetentionApproved: true, BackupDecisionApproved: true, AdultConsentProcedureApproved: true}
	p.Participants = []Participant{{PersonID: "00000000-0000-4000-8000-000000000001", ConsentReference: "UNIT_TEST_DUMMY", NoticeDigest: p.NoticeDigest, ConsentExpiresAt: p.EndsAt, Adult: true, Voluntary: true}}
	if got := Blockers(p, now); len(got) != 1 || got[0] != "HUMAN_RUNTIME_DISABLED" {
		t.Fatal("human mode inadvertently enabled")
	}
	p.EndsAt = now
	if !slices.Contains(Blockers(p, now), "PILOT_WINDOW_INVALID") {
		t.Fatal("expired pilot accepted")
	}
}

func TestParticipantAllowlistPrerequisitesFailClosed(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	p := Policy{NoticeDigest: strings.Repeat("a", 64), EndsAt: now.Add(time.Hour)}
	valid := Participant{PersonID: "00000000-0000-4000-8000-000000000001", ConsentReference: "UNIT_TEST_DUMMY", NoticeDigest: p.NoticeDigest, ConsentExpiresAt: p.EndsAt, Adult: true, Voluntary: true}
	cases := map[string][]Participant{"empty": nil, "duplicate": {valid, valid}, "invalid identity": {func() Participant { v := valid; v.PersonID = "not-an-id"; return v }()}, "minor": {func() Participant { v := valid; v.Adult = false; return v }()}, "involuntary": {func() Participant { v := valid; v.Voluntary = false; return v }()}, "wrong notice": {func() Participant { v := valid; v.NoticeDigest = strings.Repeat("b", 64); return v }()}, "expired": {func() Participant { v := valid; v.ConsentExpiresAt = now; return v }()}, "short grant": {func() Participant { v := valid; v.ConsentExpiresAt = now.Add(time.Minute); return v }()}, "no reference": {func() Participant { v := valid; v.ConsentReference = ""; return v }()}}
	for name, participants := range cases {
		t.Run(name, func(t *testing.T) {
			p.Participants = participants
			if !slices.Contains(Blockers(p, now), "PARTICIPANT_ALLOWLIST_INVALID") {
				t.Fatal("invalid allowlist accepted")
			}
			if !slices.Contains(Blockers(p, now), "HUMAN_RUNTIME_DISABLED") {
				t.Fatal("human mode enabled")
			}
		})
	}
}
