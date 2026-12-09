package guard

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
)

const approvalsFileVersion = 1

// approvalRetention is how long a record stays in the file after its ExpiresAt, by when it is
// resolved, consumed or can no longer be either. Until then its status and details can be read
// (approval cards, late button presses).
const approvalRetention = 30 * 24 * time.Hour

type approvalStateFile struct {
	Version int                       `json:"version"`
	Records map[string]ApprovalRecord `json:"records"`
}

type FileApprovalStore struct {
	path     string
	lockPath string
}

func NewFileApprovalStore(path string, lockRoot string) (*FileApprovalStore, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("missing approvals file path")
	}
	if strings.TrimSpace(lockRoot) == "" {
		return nil, fmt.Errorf("missing lock root")
	}
	lockPath, err := fsstore.BuildLockPath(lockRoot, "state.guard_approvals")
	if err != nil {
		return nil, err
	}
	return &FileApprovalStore{
		path:     path,
		lockPath: lockPath,
	}, nil
}

func (s *FileApprovalStore) Create(ctx context.Context, rec ApprovalRecord) (string, error) {
	if s == nil {
		return "", fmt.Errorf("nil approval store")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.ExpiresAt.IsZero() {
		rec.ExpiresAt = now.Add(5 * time.Minute)
	}
	rec.Status = ApprovalPending

	id := strings.TrimSpace(rec.ID)
	if id == "" {
		id = "apr_" + randHex(12)
	}
	rec.ID = id

	if err := fsstore.WithLock(ctx, s.lockPath, func() error {
		state, err := s.loadState()
		if err != nil {
			return err
		}
		pruneRecords(state.Records, now)
		state.Records[id] = rec
		return s.saveState(state)
	}); err != nil {
		return "", err
	}
	return id, nil
}

func (s *FileApprovalStore) Get(ctx context.Context, id string) (ApprovalRecord, bool, error) {
	if s == nil {
		return ApprovalRecord{}, false, fmt.Errorf("nil approval store")
	}
	_ = ctx
	id = strings.TrimSpace(id)
	if id == "" {
		return ApprovalRecord{}, false, nil
	}
	state, err := s.loadState()
	if err != nil {
		return ApprovalRecord{}, false, err
	}
	rec, ok := state.Records[id]
	if !ok {
		return ApprovalRecord{}, false, nil
	}
	return rec, true, nil
}

func (s *FileApprovalStore) Resolve(ctx context.Context, id string, status ApprovalStatus, actor string, comment string) error {
	if s == nil {
		return fmt.Errorf("nil approval store")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("missing approval id")
	}

	switch status {
	case ApprovalApproved, ApprovalDenied, ApprovalExpired:
	default:
		return fmt.Errorf("invalid approval status: %q", status)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	return fsstore.WithLock(ctx, s.lockPath, func() error {
		state, err := s.loadState()
		if err != nil {
			return err
		}
		rec, ok := state.Records[id]
		if !ok {
			return ErrApprovalNotFound
		}
		if rec.Status != ApprovalPending {
			return ErrApprovalNotPending
		}
		now := time.Now().UTC()
		// An approval past its expiry can never be consumed, so it cannot be approved: it is
		// stored as expired, and the approver gets the error.
		lateApproval := status == ApprovalApproved && !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt)
		if lateApproval {
			status = ApprovalExpired
		}
		rec.Status = status
		rec.Actor = strings.TrimSpace(actor)
		rec.Comment = strings.TrimSpace(comment)
		rec.ResolvedAt = &now
		if status != ApprovalApproved {
			finishRecord(&rec)
		}
		state.Records[id] = rec
		if err := s.saveState(state); err != nil {
			return err
		}
		if lateApproval {
			return ErrApprovalExpired
		}
		return nil
	})
}

func (s *FileApprovalStore) ConsumeApproved(ctx context.Context, id string) (ApprovalRecord, error) {
	if s == nil {
		return ApprovalRecord{}, fmt.Errorf("nil approval store")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ApprovalRecord{}, fmt.Errorf("missing approval id")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var consumed ApprovalRecord
	err := fsstore.WithLock(ctx, s.lockPath, func() error {
		state, err := s.loadState()
		if err != nil {
			return err
		}
		rec, ok := state.Records[id]
		if !ok {
			return ErrApprovalNotFound
		}
		if rec.ConsumedAt != nil {
			return ErrApprovalAlreadyConsumed
		}
		if rec.Status != ApprovalApproved {
			return ErrApprovalNotApproved
		}
		now := time.Now().UTC()
		if !rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt) {
			return ErrApprovalExpired
		}
		rec.ConsumedAt = &now
		// The caller gets the record with the run it resumes; the file no longer keeps that run.
		consumed = rec
		finishRecord(&rec)
		state.Records[id] = rec
		return s.saveState(state)
	})
	if err != nil {
		return ApprovalRecord{}, err
	}
	return consumed, nil
}

// finishRecord cuts a record that can never be resumed down to its FinishedState.
func finishRecord(rec *ApprovalRecord) {
	if len(rec.FinishedState) == 0 {
		return
	}
	rec.ResumeState = rec.FinishedState
	rec.FinishedState = nil
}

// pruneRecords drops the records whose expiry is more than approvalRetention ago, and cuts down
// those past their expiry that were never resolved or consumed: neither can be resumed.
func pruneRecords(records map[string]ApprovalRecord, now time.Time) {
	for id, rec := range records {
		if rec.ExpiresAt.IsZero() || !now.After(rec.ExpiresAt) {
			continue
		}
		if now.After(rec.ExpiresAt.Add(approvalRetention)) {
			delete(records, id)
			continue
		}
		if len(rec.FinishedState) > 0 {
			finishRecord(&rec)
			records[id] = rec
		}
	}
}

func (s *FileApprovalStore) loadState() (approvalStateFile, error) {
	var file approvalStateFile
	ok, err := fsstore.ReadJSON(s.path, &file)
	if err != nil {
		return approvalStateFile{}, err
	}
	if !ok {
		return approvalStateFile{
			Version: approvalsFileVersion,
			Records: map[string]ApprovalRecord{},
		}, nil
	}
	if file.Version == 0 {
		file.Version = approvalsFileVersion
	}
	if file.Records == nil {
		file.Records = map[string]ApprovalRecord{}
	}
	return file, nil
}

func (s *FileApprovalStore) saveState(file approvalStateFile) error {
	if file.Version == 0 {
		file.Version = approvalsFileVersion
	}
	if file.Records == nil {
		file.Records = map[string]ApprovalRecord{}
	}
	return fsstore.WriteJSONAtomic(s.path, file, fsstore.FileOptions{})
}
