package guard

import (
	"context"
	"errors"
	"time"
)

type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalDenied   ApprovalStatus = "denied"
	ApprovalExpired  ApprovalStatus = "expired"
)

var (
	ErrApprovalNotFound        = errors.New("approval not found")
	ErrApprovalNotPending      = errors.New("approval is not pending")
	ErrApprovalNotApproved     = errors.New("approval is not approved")
	ErrApprovalAlreadyConsumed = errors.New("approval is already consumed")
	// ErrApprovalExpired is what approving, or consuming, an approval past its ExpiresAt returns.
	ErrApprovalExpired = errors.New("approval is expired")
)

type ApprovalRecord struct {
	ID         string
	RunID      string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	ResolvedAt *time.Time
	ConsumedAt *time.Time

	Status  ApprovalStatus
	Actor   string
	Comment string

	ActionType ActionType
	ToolName   string
	ActionHash string

	RiskLevel RiskLevel
	Decision  Decision
	Reasons   []string

	ActionSummaryRedacted string

	// ResumeState is the paused run, kept while the approval can still be resumed.
	ResumeState []byte
	// FinishedState replaces ResumeState once the approval can never be resumed (denied, expired
	// or consumed): what is still worth showing of it, without the paused run. A record created
	// without one keeps its ResumeState until the record is dropped.
	FinishedState []byte `json:",omitempty"`
}

type ApprovalStore interface {
	Create(ctx context.Context, rec ApprovalRecord) (string, error)
	Get(ctx context.Context, id string) (ApprovalRecord, bool, error)
	Resolve(ctx context.Context, id string, status ApprovalStatus, actor string, comment string) error
	ConsumeApproved(ctx context.Context, id string) (ApprovalRecord, error)
}
