package attestation

import (
	"sync"
	"time"
)

// ChallengeBook remembers the challenges a verifier has issued so that each can
// be used once. Verify only checks that the attestation echoes the challenge it
// is given; it cannot tell whether that challenge was fresh. A caller that
// generates challenges with NewChallenge but does not track them gets no replay
// protection if it ever reuses one.
//
// Typical use: Issue before querying the oracle, Verify, then Consume. Count a
// VALID result only if Consume returns true.
type ChallengeBook struct {
	// TTL is how long an issued challenge stays redeemable.
	TTL time.Duration
	// Now supplies the clock; nil means time.Now.
	Now func() time.Time

	mu          sync.Mutex
	outstanding map[string]time.Time // challenge -> issue time
}

// NewChallengeBook returns an empty book.
func NewChallengeBook(ttl time.Duration) *ChallengeBook {
	return &ChallengeBook{TTL: ttl, outstanding: make(map[string]time.Time)}
}

func (b *ChallengeBook) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// Issue creates a challenge and records it as outstanding. Expired entries are
// dropped on the way, so the book does not grow without bound.
func (b *ChallengeBook) Issue() (string, error) {
	c, err := NewChallenge()
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for k, issued := range b.outstanding {
		if now.Sub(issued) > b.TTL {
			delete(b.outstanding, k)
		}
	}
	b.outstanding[c] = now
	return c, nil
}

// Consume redeems a challenge. It returns true exactly once for a challenge
// that Issue created and that has not expired.
func (b *ChallengeBook) Consume(challenge string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	issued, ok := b.outstanding[challenge]
	if !ok {
		return false
	}
	delete(b.outstanding, challenge)
	return b.now().Sub(issued) <= b.TTL
}
