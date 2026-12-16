package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/audit"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

// Memory is an in-memory Store with the same constraints as the SQL schema
// that matter to the service logic. It is for tests and FABRIC_MOCK
// development, not for production.
type Memory struct {
	mu        sync.Mutex
	Now       func() time.Time
	graduates map[string]model.Claims // by nim
	gradMSP   map[string]string
	diplomas  map[string]*DiplomaRecord
	pdfs      map[string][]byte
	outbox    []*OutboxRow
	shares    map[string]*ShareRecord
	audits    []AuditEntry
	anchors   []AnchorRecord
	erasures  []*ErasureRecord
	nextID    int64
}

// NewMemory returns an empty memory store.
func NewMemory() *Memory {
	return &Memory{
		graduates: map[string]model.Claims{}, gradMSP: map[string]string{},
		diplomas: map[string]*DiplomaRecord{}, pdfs: map[string][]byte{},
		shares: map[string]*ShareRecord{},
	}
}

func (m *Memory) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Memory) Ping(context.Context) error { return nil }
func (m *Memory) Close()                     {}

func (m *Memory) latestOutbox(id string) *OutboxRow {
	for i := len(m.outbox) - 1; i >= 0; i-- {
		if m.outbox[i].DiplomaID == id {
			return m.outbox[i]
		}
	}
	return nil
}

func isInFlight(s string) bool { return s == StateDraft || s == StateAttested || s == StateSubmitted }

func (m *Memory) CreateDraft(_ context.Context, in DraftInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Drop stale FAILED pending rows that would collide on the certificate key (the ID is derived from the
	// certificate number, so a failed attempt holds the same ID and must go first).
	for id, d := range m.diplomas {
		if d.IssuerMSP == in.IssuerMSP && d.CertificateNumber == in.Claims.CertificateNumber && d.Version == in.Version {
			if ob := m.latestOutbox(id); d.Status == StatusPending && ob != nil && ob.State == StateFailed {
				m.deleteDiploma(id)
				continue
			}
			return ErrConflict
		}
	}
	if _, ok := m.diplomas[in.DiplomaID]; ok {
		return ErrConflict
	}
	for _, g := range m.graduates {
		if g.NIM != in.Claims.NIM && g.CertificateNumber == in.Claims.CertificateNumber && m.gradMSP[g.NIM] == in.IssuerMSP {
			return ErrConflict
		}
	}
	for _, o := range m.outbox {
		if o.Challenge == in.Challenge {
			return ErrConflict
		}
	}
	m.graduates[in.Claims.NIM] = in.Claims
	m.gradMSP[in.Claims.NIM] = in.IssuerMSP
	now := m.now()
	m.diplomas[in.DiplomaID] = &DiplomaRecord{
		DiplomaID: in.DiplomaID, IssuerMSP: in.IssuerMSP, NIM: in.Claims.NIM, CertificateNumber: in.Claims.CertificateNumber,
		Version: in.Version, Status: StatusPending, DocumentHash: in.DocumentHash, Replaces: in.Replaces,
		Backfill: in.Backfill, CreatedAt: now,
	}
	m.pdfs[in.DiplomaID] = append([]byte(nil), in.PDF...)
	m.nextID++
	m.outbox = append(m.outbox, &OutboxRow{
		ID: m.nextID, DiplomaID: in.DiplomaID, IssuerMSP: in.IssuerMSP, Operation: in.Operation, ReasonCode: in.ReasonCode,
		State: StateDraft, Challenge: in.Challenge, Replaces: in.Replaces, DocumentHash: in.DocumentHash,
		CreatedAt: now, UpdatedAt: now,
	})
	return nil
}

func (m *Memory) deleteDiploma(id string) {
	delete(m.diplomas, id)
	delete(m.pdfs, id)
	kept := m.outbox[:0]
	for _, o := range m.outbox {
		if o.DiplomaID != id {
			kept = append(kept, o)
		}
	}
	m.outbox = kept
}

func (m *Memory) GetOutbox(_ context.Context, id string) (*OutboxRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.latestOutbox(id)
	if o == nil {
		return nil, ErrNotFound
	}
	c := *o
	return &c, nil
}

func (m *Memory) transition(id string, from []string, fn func(o *OutboxRow)) error {
	o := m.latestOutbox(id)
	if o == nil {
		return ErrNotFound
	}
	ok := false
	for _, f := range from {
		ok = ok || o.State == f
	}
	if !ok {
		return ErrConflict
	}
	fn(o)
	o.UpdatedAt = m.now()
	return nil
}

func (m *Memory) MarkAttested(_ context.Context, id string, att []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.transition(id, []string{StateDraft, StateAttested, StateSubmitted}, func(o *OutboxRow) {
		o.State = StateAttested
		o.Attestation = append([]byte(nil), att...)
	})
}

func (m *Memory) MarkSubmitted(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.transition(id, []string{StateAttested, StateSubmitted}, func(o *OutboxRow) {
		o.State = StateSubmitted
		o.Attempts++
	})
}

func (m *Memory) MarkCommitted(_ context.Context, id, txID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.transition(id, []string{StateSubmitted, StateAttested, StateDraft}, func(o *OutboxRow) {
		o.State = StateCommitted
		o.TxID = txID
	})
	if err != nil {
		return err
	}
	d := m.diplomas[id]
	d.Status, d.IssuedTxID = StatusActive, txID
	d.IssuedAt = &at
	if d.Replaces != "" {
		if old := m.diplomas[d.Replaces]; old != nil {
			old.Status, old.ReplacedBy = StatusSuperseded, id
		}
	}
	return nil
}

func (m *Memory) MarkFailed(_ context.Context, id, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.transition(id, []string{StateDraft, StateAttested, StateSubmitted}, func(o *OutboxRow) {
		o.State = StateFailed
		o.LastError = reason
	})
	if err != nil {
		return err
	}
	delete(m.pdfs, id)
	// Mirror the SQL store: a failed first issuance leaves no personal data.
	if o := m.latestOutbox(id); o != nil && o.Operation == OpIssue {
		if d := m.diplomas[id]; d != nil && d.NIM != "" {
			shared := false
			for oid, x := range m.diplomas {
				shared = shared || (oid != id && x.NIM == d.NIM)
			}
			if !shared {
				delete(m.graduates, d.NIM)
				delete(m.gradMSP, d.NIM)
				d.NIM = ""
			}
		}
	}
	return nil
}

func (m *Memory) ListInFlight(_ context.Context, olderThan time.Time) ([]OutboxRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []OutboxRow
	for _, o := range m.outbox {
		if isInFlight(o.State) && o.UpdatedAt.Before(olderThan) {
			out = append(out, *o)
		}
	}
	return out, nil
}

func (m *Memory) GetClaims(_ context.Context, id string) (model.Claims, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.diplomas[id]
	if d == nil || d.NIM == "" {
		return model.Claims{}, ErrNotFound
	}
	return m.graduates[d.NIM], nil
}

func (m *Memory) view(d *DiplomaRecord) DiplomaRecord {
	c := *d
	if c.NIM != "" {
		c.HolderName = m.graduates[c.NIM].Name
	}
	if c.Status == StatusPending {
		if o := m.latestOutbox(c.DiplomaID); o != nil {
			c.OutboxState = o.State
		}
	}
	c.Erased = c.NIM == "" && c.Erased
	return c
}

func (m *Memory) GetDiploma(_ context.Context, id string) (*DiplomaRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.diplomas[id]
	if d == nil {
		return nil, ErrNotFound
	}
	v := m.view(d)
	return &v, nil
}

func (m *Memory) list(match func(*DiplomaRecord) bool, limit, offset int) []DiplomaRecord {
	var all []DiplomaRecord
	for _, d := range m.diplomas {
		if match(d) {
			all = append(all, m.view(d))
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].DiplomaID < all[j].DiplomaID
	})
	if offset > len(all) {
		offset = len(all)
	}
	all = all[offset:]
	if limit > 0 && limit < len(all) {
		all = all[:limit]
	}
	return all
}

func (m *Memory) ListByIssuer(_ context.Context, msp string, limit, offset int) ([]DiplomaRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.list(func(d *DiplomaRecord) bool { return d.IssuerMSP == msp }, limit, offset), nil
}

func (m *Memory) ListByNIM(_ context.Context, nim string) ([]DiplomaRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.list(func(d *DiplomaRecord) bool { return nim != "" && d.NIM == nim && d.Status != StatusPending }, 0, 0), nil
}

func (m *Memory) GetPDF(_ context.Context, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.pdfs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), b...), nil
}

func (m *Memory) SetStatus(_ context.Context, id, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.diplomas[id]
	if d == nil {
		return ErrNotFound
	}
	d.Status = status
	return nil
}

func (m *Memory) CreateShare(_ context.Context, r ShareRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.diplomas[r.DiplomaID]; !ok {
		return ErrNotFound
	}
	k := string(r.TokenHash)
	if _, ok := m.shares[k]; ok {
		return ErrConflict
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = m.now()
	}
	m.shares[k] = &r
	return nil
}

func (m *Memory) GetShare(_ context.Context, h []byte) (*ShareRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.shares[string(h)]
	if r == nil {
		return nil, ErrNotFound
	}
	c := *r
	return &c, nil
}

func (m *Memory) RevokeShare(_ context.Context, h []byte, by string, at time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.shares[string(h)]
	if r == nil || r.CreatedBy != by {
		return false, nil
	}
	if r.RevokedAt == nil {
		r.RevokedAt = &at
	}
	return true, nil
}

func (m *Memory) AppendAudit(_ context.Context, actor, diplomaID, msp, verdict string, at time.Time) (AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := audit.ZeroHash
	var seq int64 = 1
	if n := len(m.audits); n > 0 {
		prev, seq = m.audits[n-1].Hash, m.audits[n-1].Seq+1
	}
	at = at.UTC().Truncate(time.Microsecond)
	e := AuditEntry{Seq: seq, PrevHash: prev, Actor: actor, DiplomaID: diplomaID, IssuerMSP: msp, Verdict: verdict, At: at}
	e.Hash = audit.EntryHash(prev, seq, actor, diplomaID, msp, verdict, at)
	m.audits = append(m.audits, e)
	return e, nil
}

func (m *Memory) ListAudit(_ context.Context, after int64, limit int) ([]AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AuditEntry
	for _, e := range m.audits {
		if e.Seq > after {
			out = append(out, e)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *Memory) ListAuditByDiploma(_ context.Context, id string, limit int) ([]AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AuditEntry
	for _, e := range m.audits {
		if e.DiplomaID == id {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (m *Memory) AuditHead(context.Context) (*AuditEntry, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.audits) == 0 {
		return nil, 0, nil
	}
	e := m.audits[len(m.audits)-1]
	return &e, int64(len(m.audits)), nil
}

func (m *Memory) InsertAnchor(_ context.Context, a AnchorRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.anchors {
		if x.Seq == a.Seq {
			return ErrConflict
		}
	}
	if a.At.IsZero() {
		a.At = m.now()
	}
	m.anchors = append(m.anchors, a)
	return nil
}

func (m *Memory) ListAnchors(context.Context) ([]AnchorRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]AnchorRecord(nil), m.anchors...), nil
}

// TamperAudit rewrites an entry's verdict without fixing hashes. Tests use it
// to prove the chain check notices modification; the SQL schema forbids this
// with triggers.
func (m *Memory) TamperAudit(seq int64, verdict string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.audits {
		if m.audits[i].Seq == seq {
			m.audits[i].Verdict = verdict
		}
	}
}

func (m *Memory) CreateErasure(_ context.Context, diplomaID, _, _, _ string) (ErasureRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.diplomas[diplomaID]; !ok {
		return ErasureRecord{}, ErrNotFound
	}
	for _, e := range m.erasures {
		if e.DiplomaID == diplomaID && (e.State == ErasureRequested || e.State == ErasureChainPurged) {
			return *e, nil
		}
	}
	m.nextID++
	e := &ErasureRecord{ID: m.nextID, DiplomaID: diplomaID, State: ErasureRequested}
	m.erasures = append(m.erasures, e)
	return *e, nil
}

func (m *Memory) UpdateErasure(_ context.Context, id int64, state, purgeTx, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.erasures {
		if e.ID == id {
			e.State = state
			if purgeTx != "" {
				e.PurgeTxID = purgeTx
			}
			return nil
		}
	}
	return ErrNotFound
}

func (m *Memory) EraseHolder(_ context.Context, diplomaID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.diplomas[diplomaID]
	if d == nil {
		return 0, ErrNotFound
	}
	if d.NIM == "" {
		d.Erased = true
		return 0, nil
	}
	nim := d.NIM
	var ids []string
	for id, x := range m.diplomas {
		if x.NIM == nim {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if o := m.latestOutbox(id); o != nil && isInFlight(o.State) {
			return 0, ErrInFlight
		}
	}
	for _, id := range ids {
		delete(m.pdfs, id)
		for k, s := range m.shares {
			if s.DiplomaID == id {
				delete(m.shares, k)
			}
		}
		kept := m.outbox[:0]
		for _, o := range m.outbox {
			if o.DiplomaID != id {
				kept = append(kept, o)
			}
		}
		m.outbox = kept
		m.diplomas[id].NIM, m.diplomas[id].Erased = "", true
	}
	delete(m.graduates, nim)
	delete(m.gradMSP, nim)
	return len(ids), nil
}

// PersonalDataPresent is a test helper: does any name or NIM remain?
func (m *Memory) PersonalDataPresent(nim string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.graduates[nim]; ok {
		return true
	}
	for _, d := range m.diplomas {
		if d.NIM == nim {
			return true
		}
	}
	return false
}

var _ Store = (*Memory)(nil)

// ForceOutboxState is a test helper that rewinds the latest outbox row of a
// diploma to the given state (simulating a crash between ledger commit and
// local bookkeeping).
func (m *Memory) ForceOutboxState(id, state string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if o := m.latestOutbox(id); o != nil {
		o.State, o.TxID = state, ""
		o.UpdatedAt = m.now()
		if d := m.diplomas[id]; d != nil && !(state == StateCommitted) {
			d.Status, d.IssuedTxID = StatusPending, ""
			if _, ok := m.pdfs[id]; !ok {
				m.pdfs[id] = nil
			}
		}
	}
}
