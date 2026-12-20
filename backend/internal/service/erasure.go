package service

import (
	"context"
	"errors"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// hapus data pribadi: bersihin private data di ledger, suruh oracle lupa, baru hapus data off-chain.
// catatan ijazahnya tetep ada
type Erasure struct {
	Ledger fabric.Client
	Oracle oracle.Client
	Store  store.Store
	// batas waktu tiap panggilan oracle (0 = ga dibatesin)
	OracleTimeout time.Duration
}

type ErasureActor struct {
	Sub       string
	Regulator bool   // regulator-admin: ijazah mana aja
	MSP       string // institution-admin: punya sendiri doang
}

type ErasureResult struct {
	DiplomaID    string `json:"diplomaId"`
	State        string `json:"state"`
	PurgeTxID    string `json:"purgeTxId,omitempty"`
	DiplomasWipe int    `json:"offchainDiplomasErased"`
}

// aman diulang. kalo nyangkut di CHAIN_PURGED, langkah on-chain-nya dilewatin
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
	// oracle harus duluan sebelum data off-chain, soalnya dari situ kita tau ijazahnya apa aja. kalo
	// gagal statusnya FAILED dan bisa diulang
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
		// semua ijazah orang ini termasuk yang udah diganti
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
