package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/pdfgen"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// Caller identifies an institution user (from JWT claims).
type Caller struct {
	Sub string
	MSP string
}

// Issuance runs issue, replace and revoke with the outbox state machine
// DRAFT -> ATTESTED -> SUBMITTED -> COMMITTED | FAILED.
type Issuance struct {
	Ledger      fabric.Client
	Oracle      oracle.Client
	Store       store.Store
	FrontendURL string
	// IssuerLabel names an issuer on the printed diploma (MSP -> label).
	IssuerLabel func(msp string) string
	Now         func() time.Time
	// GiveUpAfter is how long a stuck row is retried before it is failed.
	GiveUpAfter   time.Duration
	OracleTimeout time.Duration
	Log           *slog.Logger

	active sync.Map // diplomaID -> struct{}: rows driven by a request goroutine
}

var validReasons = map[string]bool{"ADMIN_ERROR": true, "FRAUD_CONFIRMED": true, "DOCUMENT_REISSUED": true}

func (s *Issuance) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Issuance) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Issuance) giveUp() time.Duration {
	if s.GiveUpAfter > 0 {
		return s.GiveUpAfter
	}
	return 15 * time.Minute
}

// diplomaIDFor derives the ledger ID from the printed certificate number, so the number on the diploma is the
// number a verifier types ("ITB/2024/IJZ/000101" becomes "ITB-2024-IJZ-000101"). Version 1 uses it as is; a
// replacement is "<number>-v<version>" because the replacement keeps the certificate number but needs its own key.
// The ledger only ever sees this ID and hashes, never the claims. It falls back to a random ID if the number has
// no usable characters.
func diplomaIDFor(certificateNumber string, version int) (string, error) {
	id := model.SanitizeDiplomaID(certificateNumber)
	if id == "" {
		return newDiplomaID()
	}
	if version > 1 {
		suffix := fmt.Sprintf("-v%d", version)
		if len(id)+len(suffix) > 128 {
			id = strings.TrimRight(id[:128-len(suffix)], "-_")
		}
		id += suffix
	}
	return id, nil
}

func newDiplomaID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Issue creates a new diploma (version 1).
func (s *Issuance) Issue(ctx context.Context, c Caller, claims model.Claims, backfill bool) (*model.DiplomaView, error) {
	if !model.ValidMSP(c.MSP) {
		return nil, ErrForbidden
	}
	if msg := claims.Validate(); msg != "" {
		return nil, &ErrBadInput{msg}
	}
	return s.start(ctx, c, claims, store.OpIssue, "", 1, "", backfill)
}

// Replace issues a corrected version replacing an ACTIVE diploma.
func (s *Issuance) Replace(ctx context.Context, c Caller, oldID string, claims model.Claims, reason string) (*model.DiplomaView, error) {
	if !model.ValidMSP(c.MSP) {
		return nil, ErrForbidden
	}
	if !validReasons[reason] {
		return nil, &ErrBadInput{"reasonCode must be one of ADMIN_ERROR, FRAUD_CONFIRMED, DOCUMENT_REISSUED"}
	}
	if msg := claims.Validate(); msg != "" {
		return nil, &ErrBadInput{msg}
	}
	old, err := s.Store.GetDiploma(ctx, oldID)
	if err != nil || old.IssuerMSP != c.MSP {
		return nil, ErrNotFound
	}
	if old.Status != store.StatusActive {
		return nil, &ConflictError{"only an ACTIVE diploma can be replaced (current status " + old.Status + ")"}
	}
	if old.NIM == "" {
		return nil, &ConflictError{"holder data was erased; the diploma cannot be replaced"}
	}
	if old.NIM != claims.NIM {
		return nil, &ErrBadInput{"nim cannot change in a replacement: the holder must stay the same"}
	}
	return s.start(ctx, c, claims, store.OpReplace, reason, old.Version+1, oldID, old.Backfill)
}

func (s *Issuance) start(ctx context.Context, c Caller, claims model.Claims, op, reason string, version int, replaces string, backfill bool) (*model.DiplomaView, error) {
	id, err := diplomaIDFor(claims.CertificateNumber, version)
	if err != nil {
		return nil, err
	}
	challenge, err := attestation.NewChallenge()
	if err != nil {
		return nil, err
	}
	label := c.MSP
	if s.IssuerLabel != nil {
		label = s.IssuerLabel(c.MSP)
	}
	pdf, digest, err := pdfgen.Render(pdfgen.Spec{
		IssuerMSP: c.MSP, DiplomaID: id, Version: version, Claims: claims, FrontendURL: s.FrontendURL, IssuerLabel: label, IssuedAt: s.now(),
	})
	if err != nil {
		return nil, fmt.Errorf("render pdf: %w", err)
	}
	err = s.Store.CreateDraft(ctx, store.DraftInput{
		DiplomaID: id, IssuerMSP: c.MSP, Version: version, Replaces: replaces, Operation: op, ReasonCode: reason,
		Claims: claims, DocumentHash: digest, PDF: pdf, Backfill: backfill, Challenge: challenge,
	})
	if errors.Is(err, store.ErrConflict) {
		return nil, &ConflictError{"a diploma with this certificate number already exists or is being issued"}
	}
	if err != nil {
		return nil, err
	}
	row, err := s.Store.GetOutbox(ctx, id)
	if err != nil {
		return nil, err
	}
	s.active.Store(id, struct{}{})
	defer s.active.Delete(id)
	if err := s.drive(ctx, *row); err != nil {
		var un *ErrUnavailable
		if errors.As(err, &un) {
			un.DiplomaID = id
		}
		return nil, err
	}
	rec, err := s.Store.GetDiploma(ctx, id)
	if err != nil {
		return nil, err
	}
	v := ViewOf(*rec)
	return &v, nil
}

// drive advances an outbox row as far as it can. It returns nil when the row is
// COMMITTED, *Rejection when it ended FAILED by a refusal, and *ErrUnavailable
// when a dependency is down (the row stays recoverable).
func (s *Issuance) drive(ctx context.Context, row store.OutboxRow) error {
	rec, err := s.Store.GetDiploma(ctx, row.DiplomaID)
	if err != nil {
		return err
	}
	if row.State == store.StateDraft {
		att, hint, err := s.attest(ctx, row, rec)
		if err != nil {
			return s.classifyOracle(ctx, row, err)
		}
		if err := s.Store.MarkAttested(ctx, row.DiplomaID, att); err != nil {
			return err
		}
		row.State, row.Attestation = store.StateAttested, att
		return s.submitLoop(ctx, row, rec, hint)
	}
	return s.submitLoop(ctx, row, rec, "")
}

func (s *Issuance) classifyOracle(ctx context.Context, row store.OutboxRow, err error) error {
	var rej *oracle.RejectedError
	if oracle.IsHardError(err) && errors.As(err, &rej) {
		// A hard refusal (400, 409 id bound elsewhere, 413, ...) will not heal by retrying.
		s.fail(ctx, row.DiplomaID, fmt.Sprintf("oracle rejected request (%d)", rej.Status))
		return &Rejection{Code: "E_ORACLE_REJECTED", Reason: fmt.Sprintf("ORACLE_%d", rej.Status), Message: "the academic oracle rejected the request"}
	}
	return &ErrUnavailable{Dependency: "oracle", Err: err}
}

func (s *Issuance) fail(ctx context.Context, id, reason string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Store.MarkFailed(dctx, id, reason); err != nil {
		s.log().Error("mark failed", "diplomaId", id, "err", err)
	}
}

func (s *Issuance) attest(ctx context.Context, row store.OutboxRow, rec *store.DiplomaRecord) ([]byte, string, error) {
	claims, err := s.Store.GetClaims(ctx, row.DiplomaID)
	if err != nil {
		return nil, "", fmt.Errorf("claims unavailable: %w", err)
	}
	octx, cancel := context.WithTimeout(ctx, s.oracleTimeout())
	defer cancel()
	resp, err := s.Oracle.Attest(octx, oracle.Request{
		Purpose: oracle.PurposeIssue, IssuerMSP: rec.IssuerMSP, DiplomaID: row.DiplomaID,
		DocumentDigest: rec.DocumentHash, Challenge: row.Challenge, Claims: &claims,
	})
	if err != nil {
		return nil, "", err
	}
	return resp.Envelope, resp.Reason, nil
}

func (s *Issuance) oracleTimeout() time.Duration {
	if s.OracleTimeout > 0 {
		return s.OracleTimeout
	}
	return 10 * time.Second
}

func (s *Issuance) identity(row store.OutboxRow) fabric.Identity {
	if row.Operation == store.OpReplace {
		return fabric.Identity{Role: fabric.RoleIssuerAdmin, MSP: row.IssuerMSP}
	}
	return fabric.Identity{Role: fabric.RoleRegistrar, MSP: row.IssuerMSP}
}

// reattestable chaincode outcomes: the evidence was fine but too old.
func reattestable(code string) bool {
	switch code {
	case fabric.CodeAttPrefix + "EXPIRED", fabric.CodeAttPrefix + "STALE", fabric.CodeAttPrefix + "NOT_YET_VALID":
		return true
	}
	return false
}

func (s *Issuance) submitLoop(ctx context.Context, row store.OutboxRow, rec *store.DiplomaRecord, hint string) error {
	reattested := false
	for {
		// On a resumed row the transaction may already be on the ledger.
		if row.State == store.StateSubmitted || row.Attempts > 0 {
			if tx, ok := s.onLedger(ctx, row, rec); ok {
				return s.commit(ctx, row, tx)
			}
		}
		if err := s.Store.MarkSubmitted(ctx, row.DiplomaID); err != nil {
			return err
		}
		row.State = store.StateSubmitted
		res, err := s.submit(ctx, row, rec)
		if err == nil {
			return s.commit(ctx, row, res.TxID)
		}
		if ce, ok := fabric.AsError(err); ok {
			if reattestable(ce.Code) && !reattested {
				reattested = true
				att, h, aerr := s.attest(ctx, row, rec)
				if aerr != nil {
					return s.classifyOracle(ctx, row, aerr)
				}
				if err := s.Store.MarkAttested(ctx, row.DiplomaID, att); err != nil {
					return err
				}
				row.State, row.Attestation, hint = store.StateAttested, att, h
				continue
			}
			s.fail(ctx, row.DiplomaID, ce.Code+": "+truncate(ce.Message, 200))
			return &Rejection{Code: ce.Code, Reason: hint, Message: ce.Message}
		}
		var cf *fabric.CommitFailedError
		if errors.As(err, &cf) {
			s.fail(ctx, row.DiplomaID, "commit failed: "+cf.Detail)
			return &Rejection{Code: "E_COMMIT_FAILED", Message: "the transaction was invalidated at commit; please retry"}
		}
		return &ErrUnavailable{Dependency: "ledger", Err: err}
	}
}

func (s *Issuance) submit(ctx context.Context, row store.OutboxRow, rec *store.DiplomaRecord) (fabric.TxResult, error) {
	id := s.identity(row)
	if row.Operation == store.OpReplace {
		return s.Ledger.SubmitReplace(ctx, id, row.Replaces, row.DiplomaID, rec.DocumentHash, row.ReasonCode, row.Attestation)
	}
	return s.Ledger.SubmitIssue(ctx, id, row.DiplomaID, rec.DocumentHash, row.Attestation)
}

// onLedger reports whether the diploma of this row is already committed with
// the expected hash, returning the transaction id.
func (s *Issuance) onLedger(ctx context.Context, row store.OutboxRow, rec *store.DiplomaRecord) (string, bool) {
	d, err := s.Ledger.ReadDiploma(ctx, rec.IssuerMSP, row.DiplomaID)
	if err != nil || d.DocumentHash != rec.DocumentHash {
		return "", false
	}
	tx := ""
	if h, err := s.Ledger.GetHistory(ctx, rec.IssuerMSP, row.DiplomaID); err == nil && len(h) > 0 {
		tx = h[len(h)-1].TxID
	}
	if tx == "" {
		tx = "unknown-" + row.DiplomaID[:8]
	}
	return tx, true
}

func (s *Issuance) commit(ctx context.Context, row store.OutboxRow, txID string) error {
	// The ledger accepted it; use a detached context so a cancelled request
	// cannot leave the row half-finished.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Store.MarkCommitted(cctx, row.DiplomaID, txID, s.now()); err != nil {
		return fmt.Errorf("record commit: %w", err)
	}
	return nil
}

// Reconcile makes one pass over stuck rows: it finishes rows whose transaction
// reached the ledger, resumes rows that can still be completed, and fails rows
// that have been stuck longer than GiveUpAfter. It is safe to call repeatedly.
func (s *Issuance) Reconcile(ctx context.Context, stuckAfter time.Duration) (finished, failed, pending int, err error) {
	rows, err := s.Store.ListInFlight(ctx, s.now().Add(-stuckAfter))
	if err != nil {
		return 0, 0, 0, err
	}
	for _, row := range rows {
		if _, busy := s.active.Load(row.DiplomaID); busy {
			continue
		}
		rec, err := s.Store.GetDiploma(ctx, row.DiplomaID)
		if err != nil {
			continue
		}
		// Ledger first: a transaction may have committed before a crash.
		if tx, ok := s.onLedger(ctx, row, rec); ok {
			if err := s.commit(ctx, row, tx); err == nil {
				finished++
			}
			continue
		}
		if s.now().Sub(row.CreatedAt) > s.giveUp() {
			s.fail(ctx, row.DiplomaID, "timed out before the ledger confirmed the transaction")
			failed++
			continue
		}
		derr := s.drive(ctx, row)
		var rej *Rejection
		switch {
		case derr == nil:
			finished++
		case errors.As(derr, &rej):
			failed++
		default:
			pending++
			s.log().Warn("reconcile: still pending", "diplomaId", row.DiplomaID, "state", row.State, "err", derr)
		}
	}
	return finished, failed, pending, nil
}

// Revoke revokes an ACTIVE diploma of the caller's issuer.
func (s *Issuance) Revoke(ctx context.Context, c Caller, id, reason string) error {
	if !validReasons[reason] {
		return &ErrBadInput{"reasonCode must be one of ADMIN_ERROR, FRAUD_CONFIRMED, DOCUMENT_REISSUED"}
	}
	rec, err := s.Store.GetDiploma(ctx, id)
	if err != nil || rec.IssuerMSP != c.MSP {
		return ErrNotFound
	}
	if rec.Status == store.StatusPending {
		return &ConflictError{"diploma issuance is not complete"}
	}
	_, err = s.Ledger.SubmitRevoke(ctx, fabric.Identity{Role: fabric.RoleIssuerAdmin, MSP: c.MSP}, id, reason)
	if err != nil {
		ce, isCC := fabric.AsError(err)
		if isCC && ce.Code == fabric.CodeInvalidState {
			// Maybe an earlier call committed but the local update was lost.
			if d, rerr := s.Ledger.ReadDiploma(ctx, c.MSP, id); rerr == nil && d.Status == "REVOKED" {
				return s.Store.SetStatus(ctx, id, store.StatusRevoked)
			}
			return &ConflictError{ce.Message}
		}
		if isCC {
			return &Rejection{Code: ce.Code, Message: ce.Message}
		}
		return &ErrUnavailable{Dependency: "ledger", Err: err}
	}
	return s.Store.SetStatus(ctx, id, store.StatusRevoked)
}

// ViewOf converts a stored record to the API view.
func ViewOf(r store.DiplomaRecord) model.DiplomaView {
	v := model.DiplomaView{
		DiplomaID: r.DiplomaID, IssuerMSP: r.IssuerMSP, Version: r.Version, Status: r.Status,
		DocumentHash: r.DocumentHash, HolderName: r.HolderName, CertificateNumber: r.CertificateNumber,
	}
	if r.Status == store.StatusPending && r.OutboxState != "" {
		v.Status = r.OutboxState
	}
	if r.IssuedAt != nil {
		v.IssuedAt = r.IssuedAt.UTC().Format(time.RFC3339)
	}
	return v
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}
