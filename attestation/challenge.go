package attestation

import (
	"sync"
	"time"
)

// nyatet challenge yang udah dikeluarin biar cuma bisa dipake sekali, soalnya Verify ga bisa
// bedain challenge baru atau bekas.
//
// urutannya: Issue sebelum nanya oracle, Verify, terus Consume. hasil VALID baru dihitung kalo
// Consume balikin true.
type ChallengeBook struct {
	// berapa lama challenge masih bisa dipake
	TTL time.Duration
	// nil = time.Now
	Now func() time.Time

	mu          sync.Mutex
	outstanding map[string]time.Time // challenge -> waktu dibikin
}

func NewChallengeBook(ttl time.Duration) *ChallengeBook {
	return &ChallengeBook{TTL: ttl, outstanding: make(map[string]time.Time)}
}

func (b *ChallengeBook) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// sekalian buang entri kedaluwarsa biar map-nya ga numpuk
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

// true cuma sekali buat challenge yang emang dibikin Issue dan belum kedaluwarsa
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
