package service

import (
	"context"
	"errors"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// Erasure implements the right to erasure: purge the on-chain holder entries,
// ask the oracle to forget its diploma -> NIM bindings, then delete the
// off-chain personal rows, keeping the diploma record.
type Erasure struct {
	Ledger fabric.Client
	Oracle oracle.Client
	Store  store.Store
	// OracleTimeout bounds each oracle call (0 = no extra bound).
	OracleTimeout time.Duration
}

// ErasureActor is the authorised caller.
type ErasureActor struct {
	Sub       string
	Regulator bool   // regulator-admin: any diploma
	MSP       string // institution-admin: own issuer only
}

// ErasureResult is the response body.
type ErasureResult struct {
	DiplomaID    string `json:"diplomaId"`
	State        string `json:"state"`
	PurgeTxID    string `json:"purgeTxId,omitempty"`
	DiplomasWipe int    `json:"offchainDiplomasErased"`
}

// Erase runs the workflow. It is idempotent and resumable: a request stuck in
// CHAIN_PURGED skips the on-chain step on retry.
func (e *Erasure) Erase(ctx context.Context, a ErasureActor, diplomaID, reason string) (*ErasureResult, error) {
	rec, err := e.Store.GetDiploma(ctx, diplomaID)
	if err != nil || (!a.Regulator && rec.IssuerMSP != a.MSP) {
		return nil, ErrNotFound
	}
	role := "institution-admin"
	id := fabric.Identity{Role: fabric.RoleIssuerAdmin, MSP: a.MSP}
	if a.Regulator {
		role = "regulator-admin"
		id = fabric.Identity{Role: fabric.RoleGovernanceAdmin, MSP: fabric.RegulatorMSP}
	}
	req, err := e.Store.CreateErasure(ctx, diplomaID, a.Sub, role, reason)
	if err != nil {
		return nil, err
	}
	res := &ErasureResult{DiplomaID: diplomaID, State: req.State, PurgeTxID: req.PurgeTxID}
	if req.State == store.ErasureRequested && rec.Status != store.StatusPending {
		tx, err := e.Ledger.PurgeHolder(ctx, id, diplomaID)
		if err != nil {
			_ = e.Store.UpdateErasure(ctx, req.ID, store.ErasureFailed, "", "purge failed")
			if ce, ok := fabric.AsError(err); ok {
				return nil, &Rejection{Code: ce.Code, Message: ce.Message}
			}
			return nil, &ErrUnavailable{Dependency: "ledger", Err: err}
		}
		res.PurgeTxID = tx.TxID
		if err := e.Store.UpdateErasure(ctx, req.ID, store.ErasureChainPurged, tx.TxID, ""); err != nil {
			return nil, err
		}
	}
	// The oracle keeps a binding per diploma ID (issuer + ID -> NIM). Delete
	// every one this holder has, before the off-chain rows (which are how we
	// find them) disappear. A failure leaves the request FAILED, so a retry
	// starts again; the calls are idempotent.
	if err := e.eraseOracleBindings(ctx, rec); err != nil {
		_ = e.Store.UpdateErasure(ctx, req.ID, store.ErasureFailed, "", "oracle erase failed")
		var rej *oracle.RejectedError
		if errors.As(err, &rej) && oracle.IsHardError(err) {
			return nil, &Rejection{Code: "E_ORACLE_REJECTED", Message: "the oracle refused to erase its holder binding"}
		}
		return nil, &ErrUnavailable{Dependency: "oracle", DiplomaID: diplomaID, Err: err}
	}
	n, err := e.Store.EraseHolder(ctx, diplomaID)
	if err != nil {
		_ = e.Store.UpdateErasure(ctx, req.ID, store.ErasureFailed, "", "off-chain erase failed")
		if errors.Is(err, store.ErrInFlight) {
			return nil, &ConflictError{"an issuance for this holder is still in progress; try again later"}
		}
		return nil, err
	}
	if err := e.Store.UpdateErasure(ctx, req.ID, store.ErasureCompleted, "", ""); err != nil {
		return nil, err
	}
	res.State, res.DiplomasWipe = store.ErasureCompleted, n
	return res, nil
}

func (e *Erasure) eraseOracleBindings(ctx context.Context, rec *store.DiplomaRecord) error {
	type ref struct{ msp, id string }
	targets := []ref{{rec.IssuerMSP, rec.DiplomaID}}
	if rec.NIM != "" {
		// Every diploma of this holder, including replaced ones, matching what
		// the off-chain erasure wipes.
		all, err := e.Store.ListByNIM(ctx, rec.NIM)
		if err != nil {
			return err
		}
		for _, d := range all {
			if d.DiplomaID != rec.DiplomaID {
				targets = append(targets, ref{d.IssuerMSP, d.DiplomaID})
			}
		}
	}
	for _, t := range targets {
		cctx, cancel := ctx, context.CancelFunc(func() {})
		if e.OracleTimeout > 0 {
			cctx, cancel = context.WithTimeout(ctx, e.OracleTimeout)
		}
		err := e.Oracle.DeleteHolder(cctx, t.msp, t.id)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}
