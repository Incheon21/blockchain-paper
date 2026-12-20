package attestation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

var ErrOracleUnavailable = errors.New("academic oracle unavailable")

// jawab status akademik pake atestasi bertanda tangan. aslinya ada di depan sistem kampus, di luar
// blockchain
type Oracle interface {
	Attest(req Request) ([]byte, error)
}

// nanya oracle terus langsung diverifikasi. error apapun jadi UNAVAILABLE, ga nebak status
func (v *Verifier) Fetch(o Oracle, req Request) Result {
	raw, err := o.Attest(req)
	if err != nil {
		return Result{Status: Unavailable}
	}
	return v.Verify(raw, req)
}

// oracle di memori, buat percobaan pake data sintetis
type SimulatedOracle struct {
	signer *Signer
	// nil = time.Now
	Now func() time.Time
	// masa berlaku atestasi sejak diamati
	Validity time.Duration

	mu        sync.Mutex
	records   map[string]AcademicStatus
	bindings  map[string]Binding
	available bool
}

func NewSimulatedOracle(signer *Signer, validity time.Duration) *SimulatedOracle {
	return &SimulatedOracle{signer: signer, Validity: validity, records: make(map[string]AcademicStatus), bindings: make(map[string]Binding), available: true}
}

func (o *SimulatedOracle) SetStatus(diplomaID string, status AcademicStatus) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.records[diplomaID] = status
}

// nentuin holderRef sama claimsDigest buat atestasi ISSUE. kalo ga diset dibikin otomatis dari
// diploma id
func (o *SimulatedOracle) SetBinding(diplomaID string, b Binding) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.bindings[diplomaID] = b
}

// binding default kalo ga diset
func SyntheticBinding(diplomaID string) Binding {
	h := sha256.Sum256([]byte("simulated-holder|" + diplomaID))
	c := sha256.Sum256([]byte("simulated-claims|" + diplomaID))
	return Binding{HolderRef: hex.EncodeToString(h[:]), ClaimsDigest: hex.EncodeToString(c[:])}
}

// false = pura pura mati
func (o *SimulatedOracle) SetAvailable(up bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.available = up
}

// ijazah yang ga dikenal tetep dijawab NO_RECORD bertanda tangan
func (o *SimulatedOracle) Attest(req Request) ([]byte, error) {
	o.mu.Lock()
	up := o.available
	status, ok := o.records[req.DiplomaID]
	binding, hasBinding := o.bindings[req.DiplomaID]
	o.mu.Unlock()
	if !up {
		return nil, ErrOracleUnavailable
	}
	if !ok {
		status = NoRecord
	}
	now := time.Now()
	if o.Now != nil {
		now = o.Now()
	}
	var b Binding
	if req.Purpose == PurposeIssue {
		b = SyntheticBinding(req.DiplomaID)
		if hasBinding {
			b = binding
		}
	}
	return o.signer.Sign(req, status, now, now.Add(o.Validity), b)
}
