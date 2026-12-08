package pilotenrollment

import (
	original "github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
	"time"
)

type Action = original.Action
type Result = original.Result
type Error = original.Error
type NoticeView = original.NoticeView
type ConsentView = original.ConsentView
type ClassRef = original.ClassRef
type IdentityBindingView = original.IdentityBindingView
type StudentView = original.StudentView
type ReviewView = original.ReviewView
type HistoryView = original.HistoryView
type EnrollmentView = original.EnrollmentView
type MutationReceipt = original.MutationReceipt
type ListItem = original.ListItem
type Page = original.Page
type ListView = original.ListView
type Processor = original.Processor
type Manifest = original.Manifest
type ProcessingResult = original.ProcessingResult
type ProcessingError = original.ProcessingError
type Request struct {
	Action                                                  Action
	ActorID, SessionID, RequestID                           string
	IdempotencyKey, IfMatch, TargetID, ConsentID            string
	NoticeVersion, ReplacesConsentID                        string
	Accepted, Confirmed                                     bool
	Scope, RequestMethod, RequestRef                        string
	IdentityCheckMethod, AttestationVersion, CampusCheckRef string
	ReasonCode                                              string
	JPEG                                                    []byte
	FilterStatus, Cursor                                    string
	Limit                                                   int
	verifiedPhotoHash                                       string
	rateCharged                                             bool
}

const (
	Notice           Action = "notice"
	Grant            Action = "grant"
	Withdraw         Action = "withdraw"
	Status           Action = "status"
	Submit           Action = "submit"
	List             Action = "list"
	Detail           Action = "detail"
	Photo            Action = "photo"
	Approve          Action = "approve"
	Reject           Action = "reject"
	Retry            Action = "retry"
	AssistedWithdraw Action = "assisted_withdraw"
)
const NoticeVersion = "pilot-v1"
const NoticeText = "PILOT STAGING. Explicit participant consent required; manual attendance remains available. No PAD/liveness claim."
const PhotoTTL = 72 * time.Hour
