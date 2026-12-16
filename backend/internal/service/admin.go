package service

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/audit"
	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// Admin implements the Regulator governance operations and the audit views.
type Admin struct {
	Ledger fabric.Client
	Oracle oracle.Client
	Store  store.Store

	mu    sync.Mutex
	known map[string]struct{} // issuer MSPs the backend knows to ask the ledger about
}

// NewAdmin creates an admin service. The chaincode has no "list issuers"
// transaction, so the backend asks the ledger about each MSP it knows (from
// configuration plus issuers registered through this process).
func NewAdmin(l fabric.Client, o oracle.Client, s store.Store, knownIssuers []string) *Admin {
	a := &Admin{Ledger: l, Oracle: o, Store: s, known: map[string]struct{}{}}
	for _, m := range knownIssuers {
		a.known[m] = struct{}{}
	}
	return a
}

func (a *Admin) knownList() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, 0, len(a.known))
	for m := range a.known {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func mapLedgerErr(err error) error {
	if err == nil {
		return nil
	}
	if ce, ok := fabric.AsError(err); ok {
		return &Rejection{Code: ce.Code, Message: ce.Message}
	}
	return &ErrUnavailable{Dependency: "ledger", Err: err}
}

// ListIssuers returns registered issuers among the known MSPs.
func (a *Admin) ListIssuers(ctx context.Context) ([]fabric.Issuer, error) {
	out := []fabric.Issuer{}
	for _, m := range a.knownList() {
		is, err := a.Ledger.ReadIssuer(ctx, m)
		if err != nil {
			if ce, ok := fabric.AsError(err); ok && (ce.Code == fabric.CodeNotFound || ce.Code == fabric.CodeIssuerUnknown) {
				continue
			}
			return nil, mapLedgerErr(err)
		}
		out = append(out, is)
	}
	return out, nil
}

// RegisterIssuer registers an issuer on the ledger.
func (a *Admin) RegisterIssuer(ctx context.Context, msp string) (fabric.Issuer, error) {
	if !model.ValidMSP(msp) {
		return fabric.Issuer{}, &ErrBadInput{"mspId must look like ITBMSP"}
	}
	is, err := a.Ledger.RegisterIssuer(ctx, msp)
	if err != nil {
		return fabric.Issuer{}, mapLedgerErr(err)
	}
	a.mu.Lock()
	a.known[msp] = struct{}{}
	a.mu.Unlock()
	return is, nil
}

// SetIssuerEnabled toggles an issuer.
func (a *Admin) SetIssuerEnabled(ctx context.Context, msp string, enabled bool) (fabric.Issuer, error) {
	if !model.ValidMSP(msp) {
		return fabric.Issuer{}, &ErrBadInput{"mspId must look like ITBMSP"}
	}
	is, err := a.Ledger.SetIssuerEnabled(ctx, msp, enabled)
	return is, mapLedgerErr(err)
}

// OracleKeyView is the GET /admin/oracle-keys element.
type OracleKeyView struct {
	IssuerMSP    string `json:"issuerMSP"`
	KeyID        string `json:"keyId"`
	PublicKey    string `json:"publicKey,omitempty"`
	Revoked      bool   `json:"revoked"`
	RegisteredAt string `json:"registeredAt,omitempty"`
	RevokedAt    string `json:"revokedAt,omitempty"`
}

// ListOracleKeys returns registered keys of all known issuers.
func (a *Admin) ListOracleKeys(ctx context.Context) ([]OracleKeyView, error) {
	out := []OracleKeyView{}
	for _, m := range a.knownList() {
		ks, err := a.Ledger.ReadOracleKeys(ctx, m)
		if err != nil {
			return nil, mapLedgerErr(err)
		}
		for _, k := range ks {
			out = append(out, OracleKeyView{IssuerMSP: k.IssuerMSP, KeyID: k.KeyID, PublicKey: k.PublicKey, Revoked: k.RevokedAt != "", RegisteredAt: k.RegisteredAt, RevokedAt: k.RevokedAt})
		}
	}
	return out, nil
}

// RegisterOracleKey registers a key. When publicKey is empty the backend
// fetches it from the oracle's /keys (an operational convenience: the
// Regulator is trusting the oracle's own answer, so check it out of band).
func (a *Admin) RegisterOracleKey(ctx context.Context, msp, keyID, publicKey string) error {
	if !model.ValidMSP(msp) || !model.IDPattern.MatchString(keyID) {
		return &ErrBadInput{"issuerMSP or keyId malformed"}
	}
	if publicKey == "" {
		keys, err := a.Oracle.Keys(ctx)
		if err != nil {
			return &ErrUnavailable{Dependency: "oracle", Err: err}
		}
		for _, k := range keys {
			if k.KeyID == keyID {
				publicKey = k.PublicKey
			}
		}
		if publicKey == "" {
			return &ErrBadInput{"the oracle does not publish a key with this keyId"}
		}
	}
	if raw, err := base64.StdEncoding.DecodeString(publicKey); err != nil || len(raw) != 32 {
		return &ErrBadInput{"publicKey must be a base64 Ed25519 public key (32 bytes)"}
	}
	return mapLedgerErr(a.Ledger.RegisterOracleKey(ctx, msp, keyID, publicKey))
}

// RevokeOracleKey revokes a key.
func (a *Admin) RevokeOracleKey(ctx context.Context, msp, keyID string) error {
	return mapLedgerErr(a.Ledger.RevokeOracleKey(ctx, msp, keyID))
}

// AuditEntryView is a verification log entry without personal data.
type AuditEntryView struct {
	Seq       int64  `json:"seq"`
	At        string `json:"at"`
	Actor     string `json:"actor"`
	DiplomaID string `json:"diplomaId"`
	IssuerMSP string `json:"issuerMSP"`
	Verdict   string `json:"verdict"`
	PrevHash  string `json:"prevHash"`
	Hash      string `json:"hash"`
}

// AuditReport is the GET /admin/audit body.
type AuditReport struct {
	History []fabric.HistoryEntry `json:"history,omitempty"`
	Entries []AuditEntryView      `json:"entries"`
	Anchors []fabric.Anchor       `json:"anchors"`
}

func entryView(e store.AuditEntry) AuditEntryView {
	return AuditEntryView{Seq: e.Seq, At: e.At.UTC().Format(time.RFC3339Nano), Actor: e.Actor, DiplomaID: e.DiplomaID, IssuerMSP: e.IssuerMSP,
		Verdict: e.Verdict, PrevHash: hex.EncodeToString(e.PrevHash), Hash: hex.EncodeToString(e.Hash)}
}

// Audit returns the audit trail, optionally for one diploma.
func (a *Admin) Audit(ctx context.Context, diplomaID, issuerMSP string) (*AuditReport, error) {
	rep := &AuditReport{Entries: []AuditEntryView{}}
	var entries []store.AuditEntry
	var err error
	if diplomaID != "" {
		if !model.IDPattern.MatchString(diplomaID) {
			return nil, &ErrBadInput{"diplomaId malformed"}
		}
		entries, err = a.Store.ListAuditByDiploma(ctx, diplomaID, 200)
		if issuerMSP == "" {
			if rec, e := a.Store.GetDiploma(ctx, diplomaID); e == nil {
				issuerMSP = rec.IssuerMSP
			} else if len(entries) > 0 {
				issuerMSP = entries[0].IssuerMSP
			}
		}
		if issuerMSP != "" {
			if h, herr := a.Ledger.GetHistory(ctx, issuerMSP, diplomaID); herr == nil {
				rep.History = h
			} else {
				return nil, mapLedgerErr(herr)
			}
		}
	} else {
		var head *store.AuditEntry
		var n int64
		head, n, err = a.Store.AuditHead(ctx)
		if err == nil && head != nil {
			after := head.Seq - 100
			if after < 0 {
				after = 0
			}
			_ = n
			entries, err = a.Store.ListAudit(ctx, after, 100)
		}
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		rep.Entries = append(rep.Entries, entryView(e))
	}
	anchors, err := a.Ledger.ReadAuditAnchors(ctx)
	if err != nil {
		return nil, mapLedgerErr(err)
	}
	if anchors == nil {
		anchors = []fabric.Anchor{}
	}
	rep.Anchors = anchors
	return rep, nil
}

// ChainResult is the verify-chain answer.
type ChainResult struct {
	OK             bool   `json:"ok"`
	FirstBadSeq    *int64 `json:"firstBadSeq,omitempty"`
	Entries        int64  `json:"entries"`
	AnchorsChecked int    `json:"anchorsChecked"`
	Problem        string `json:"problem,omitempty"`
}

// VerifyChain recomputes the whole hash chain and compares it with the
// on-chain anchors. It fails closed: any link, hash or anchor mismatch yields
// ok=false with the first affected sequence number.
func (a *Admin) VerifyChain(ctx context.Context) (*ChainResult, error) {
	anchors, err := a.Ledger.ReadAuditAnchors(ctx)
	if err != nil {
		return nil, mapLedgerErr(err)
	}
	res := &ChainResult{OK: true}
	bad := func(seq int64, why string) {
		if res.OK {
			res.OK, res.FirstBadSeq, res.Problem = false, &seq, why
		}
	}
	prev := audit.ZeroHash
	var all []store.AuditEntry
	var after int64
	for {
		page, err := a.Store.ListAudit(ctx, after, 1000)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for _, e := range page {
			all = append(all, e)
			if string(e.PrevHash) != string(prev) {
				bad(e.Seq, "prev_hash does not match the previous entry")
			}
			want := audit.EntryHash(e.PrevHash, e.Seq, e.Actor, e.DiplomaID, e.IssuerMSP, e.Verdict, e.At)
			if string(want) != string(e.Hash) {
				bad(e.Seq, "stored hash does not match the entry content")
			}
			prev = e.Hash
			after = e.Seq
		}
	}
	res.Entries = int64(len(all))
	for _, an := range anchors {
		res.AnchorsChecked++
		if an.Count < 1 || an.Count > int64(len(all)) {
			seq := int64(len(all)) + 1
			bad(seq, "an on-chain anchor covers more entries than the local log holds (entries removed?)")
			continue
		}
		e := all[an.Count-1]
		if hex.EncodeToString(e.Hash) != an.HeadHash {
			bad(e.Seq, "entry hash differs from the on-chain anchor")
		}
	}
	return res, nil
}

// Anchoring periodically writes the audit head to the ledger.
type Anchoring struct {
	Ledger fabric.Client
	Store  store.Store
}

// Once anchors the current head if it has not been anchored yet.
func (a *Anchoring) Once(ctx context.Context) (bool, error) {
	head, count, err := a.Store.AuditHead(ctx)
	if err != nil || head == nil {
		return false, err
	}
	anchors, err := a.Store.ListAnchors(ctx)
	if err != nil {
		return false, err
	}
	if n := len(anchors); n > 0 && anchors[n-1].Seq == head.Seq {
		return false, nil
	}
	tx, err := a.Ledger.AnchorAuditLog(ctx, hex.EncodeToString(head.Hash), count)
	if err != nil {
		return false, err
	}
	if err := a.Store.InsertAnchor(ctx, store.AnchorRecord{Seq: head.Seq, HeadHash: head.Hash, Count: count, TxID: tx.TxID}); err != nil && !errors.Is(err, store.ErrConflict) {
		return true, err
	}
	return true, nil
}
