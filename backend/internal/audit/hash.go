// package audit isinya rantai hash log verifikasi. rumusnya harus sama kaya audit_entry_hash di
// 0006_verification_audit.up.sql biar bisa dicocokin sama database dan anchor di ledger.
package audit

import (
	"crypto/sha256"
	"strconv"
	"time"
)

// prev_hash buat baris pertama
var ZeroHash = make([]byte, 32)

func lp(s string) string { return strconv.Itoa(len(s)) + ":" + s }

// mikrodetik sejak epoch, ini yang ikut di-hash
func Micros(t time.Time) int64 { return t.UTC().UnixMicro() }

// SHA-256(prev, lp(seq), lp(actor), lp(diploma), lp(msp), lp(verdict), lp(atMicros)), lp(x) itu
// len(x) ":" x
func EntryHash(prev []byte, seq int64, actor, diplomaID, issuerMSP, verdict string, at time.Time) []byte {
	h := sha256.New()
	h.Write(prev)
	h.Write([]byte(lp(strconv.FormatInt(seq, 10)) + lp(actor) + lp(diplomaID) + lp(issuerMSP) + lp(verdict) + lp(strconv.FormatInt(Micros(at), 10))))
	return h.Sum(nil)
}
