package attestation

import (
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
	available bool
}

// NewSimulatedOracle returns an available oracle that signs with signer.
func NewSimulatedOracle(signer *Signer, validity time.Duration) *SimulatedOracle {
	return &SimulatedOracle{signer: signer, Validity: validity, records: make(map[string]AcademicStatus), available: true}
}

// SetStatus records the academic status the oracle will report for a diploma.
func (o *SimulatedOracle) SetStatus(diplomaID string, status AcademicStatus) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.records[diplomaID] = status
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
	return o.signer.Sign(req, status, now, now.Add(o.Validity))
}
