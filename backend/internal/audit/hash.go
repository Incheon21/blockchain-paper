// Package audit implements the verification audit hash chain. The hash
// definition matches backend/migrations/0006_verification_audit.up.sql
// (audit_entry_hash) so the chain can be recomputed in Go and compared with
// the database and with on-chain anchors.
package audit

import (
	"crypto/sha256"
	"strconv"
	"time"
)

// ZeroHash is the prev_hash of the first row.
var ZeroHash = make([]byte, 32)

func lp(s string) string { return strconv.Itoa(len(s)) + ":" + s }

// Micros returns microseconds since the Unix epoch, the form that is hashed.
func Micros(t time.Time) int64 { return t.UTC().UnixMicro() }

// EntryHash computes SHA-256(prev || lp(seq) || lp(actor) || lp(diploma) ||
// lp(msp) || lp(verdict) || lp(atMicros)) with lp(x) = len(x) ":" x.
func EntryHash(prev []byte, seq int64, actor, diplomaID, issuerMSP, verdict string, at time.Time) []byte {
	h := sha256.New()
	h.Write(prev)
	h.Write([]byte(lp(strconv.FormatInt(seq, 10)) + lp(actor) + lp(diplomaID) + lp(issuerMSP) + lp(verdict) + lp(strconv.FormatInt(Micros(at), 10))))
	return h.Sum(nil)
}
