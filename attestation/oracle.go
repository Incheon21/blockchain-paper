package attestation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

// ErrOracleUnavailable is returned when the oracle cannot be reached.
var ErrOracleUnavailable = errors.New("academic oracle unavailable")

// Oracle answers academic-status queries with a signed attestation. A real one
// would sit in front of an institution's student information system, outside
// the blockchain network.
type Oracle interface {
	Attest(req Request) ([]byte, error)
}

// Fetch asks an oracle and verifies the answer. Any oracle error becomes an
// UNAVAILABLE result rather than a guess about the academic status.
func (v *Verifier) Fetch(o Oracle, req Request) Result {
	raw, err := o.Attest(req)
	if err != nil {
		return Result{Status: Unavailable}
	}
	return v.Verify(raw, req)
}

// SimulatedOracle is an in-memory oracle for synthetic experiments. It is not
// evidence about any real institution's system.
type SimulatedOracle struct {
	signer *Signer
	// Now supplies the oracle's clock; nil means time.Now.
	Now func() time.Time
	// Validity is how long an attestation stays valid after observation.
	Validity time.Duration

	mu        sync.Mutex
	records   map[string]AcademicStatus
	bindings  map[string]Binding
	available bool
}

// NewSimulatedOracle returns an available oracle that signs with signer.
func NewSimulatedOracle(signer *Signer, validity time.Duration) *SimulatedOracle {
	return &SimulatedOracle{signer: signer, Validity: validity, records: make(map[string]AcademicStatus), bindings: make(map[string]Binding), available: true}
}

// SetStatus records the academic status the oracle will report for a diploma.
func (o *SimulatedOracle) SetStatus(diplomaID string, status AcademicStatus) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.records[diplomaID] = status
}

// SetBinding sets the holderRef and claimsDigest the oracle will put in ISSUE
// attestations for a diploma. Without it the oracle derives a deterministic
// synthetic binding from the diploma ID, which is fine for tests that do not
// care about holder identity.
func (o *SimulatedOracle) SetBinding(diplomaID string, b Binding) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.bindings[diplomaID] = b
}

// SyntheticBinding is the binding SimulatedOracle uses when none was set.
func SyntheticBinding(diplomaID string) Binding {
	h := sha256.Sum256([]byte("simulated-holder|" + diplomaID))
	c := sha256.Sum256([]byte("simulated-claims|" + diplomaID))
	return Binding{HolderRef: hex.EncodeToString(h[:]), ClaimsDigest: hex.EncodeToString(c[:])}
}

// SetAvailable simulates an outage when false.
func (o *SimulatedOracle) SetAvailable(up bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.available = up
}

// Attest implements Oracle. Unknown diplomas get a signed NO_RECORD answer.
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
