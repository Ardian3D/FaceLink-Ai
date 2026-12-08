package pilotenrollment

import (
	"context"
	original "github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
)

type HTTPBridge struct{ Service *Service }

func (b HTTPBridge) Execute(ctx context.Context, r original.Request) (original.Result, error) {
	return b.Service.Execute(ctx, Request{Action: r.Action, ActorID: r.ActorID, SessionID: r.SessionID, RequestID: r.RequestID, IdempotencyKey: r.IdempotencyKey, IfMatch: r.IfMatch, TargetID: r.TargetID, ConsentID: r.ConsentID, NoticeVersion: r.NoticeVersion, ReplacesConsentID: r.ReplacesConsentID, Accepted: r.Accepted, Confirmed: r.Confirmed, Scope: r.Scope, RequestMethod: r.RequestMethod, RequestRef: r.RequestRef, IdentityCheckMethod: r.IdentityCheckMethod, AttestationVersion: r.AttestationVersion, CampusCheckRef: r.CampusCheckRef, ReasonCode: r.ReasonCode, JPEG: r.JPEG, FilterStatus: r.FilterStatus, Cursor: r.Cursor, Limit: r.Limit})
}
