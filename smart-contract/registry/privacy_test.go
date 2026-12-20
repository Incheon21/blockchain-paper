package registry

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// holderRef turunan nim itu data pribadi, jadi cuma boleh ada di private data sama atestasi
// transient. ga boleh bocor ke key, value, event, atau record yang dibalikin
func TestNoPersonalDataInPublicWriteSetOrEvents(t *testing.T) {
	e := newEnv(t)
	secrets := []string{holderRefFor("NIM-13520001"), "NIM-13520001", "13520001", "Budi Santoso", "Budi"}
	var returned []any

	// siklus lengkap satu pemegang, plus pemegang kedua sama penghapusan
	d1 := e.issue("d1", digestOf("a"), "NIM-13520001")
	d2, err := e.replace("d1", "d2", digestOf("b"), "NIM-13520001")
	if err != nil {
		t.Fatal(err)
	}
	e.issue("d3", digestOf("c"), "NIM-2")
	rev, err := e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d2", "ADMIN_ERROR")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.c.PurgeHolder(e.ctx(RegulatorMSP, RoleGovernanceAdmin), "d3"); err != nil {
		t.Fatal(err)
	}
	ver, _ := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "d2", digestOf("b"))
	hist, _ := e.c.GetDiplomaHistory(e.ctx(itb, "reader"), itb, "d1")
	keys, _ := e.c.ReadOracleKeys(e.ctx(itb, "reader"), itb)
	returned = append(returned, d1, d2, rev, ver, hist, keys)

	var publicBlob bytes.Buffer
	for k, v := range e.led.state {
		publicBlob.WriteString(k)
		publicBlob.Write(v)
	}
	for key, recs := range e.led.history {
		publicBlob.WriteString(key)
		for _, h := range recs {
			publicBlob.Write(h.value)
		}
	}
	for k, v := range e.led.sbe {
		publicBlob.WriteString(k)
		publicBlob.Write(v)
	}
	for _, ev := range e.led.events {
		publicBlob.WriteString(ev.name)
		publicBlob.Write(ev.payload)
	}
	for _, r := range returned {
		b, _ := json.Marshal(r)
		publicBlob.Write(b)
	}
	if publicBlob.Len() == 0 || len(e.led.events) == 0 {
		t.Fatal("test inspected nothing")
	}
	for _, secret := range secrets {
		if strings.Contains(publicBlob.String(), secret) {
			t.Errorf("%q leaked into public state, events or a return value", secret)
		}
	}

	// pastiin holderRef-nya emang ada di private data, biar tesnya ga lolos kosong
	var privateBlob bytes.Buffer
	for k, v := range e.led.private {
		privateBlob.WriteString(k)
		privateBlob.Write(v)
	}
	if len(e.led.private) == 0 {
		t.Fatal("no private data written")
	}
	if !strings.Contains(privateBlob.String(), holderRefFor("NIM-13520001")) {
		t.Error("holder pseudonym missing from the private collection")
	}
	// digest atestasi ga boleh sama atau isi holderRef
	if strings.Contains(d1.AttestationDigest, holderRefFor("NIM-13520001")) {
		t.Error("attestation digest equals the holder reference")
	}
}

// envelope dateng lewat transient, ga boleh ikut ketulis
func TestAttestationBytesAreNotPersisted(t *testing.T) {
	e := newEnv(t)
	raw := e.attest(att{id: "d1", hash: digestOf("a")})
	if _, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d1", digestOf("a")); err != nil {
		t.Fatal(err)
	}
	for k, v := range e.led.state {
		if bytes.Contains(v, raw) || bytes.Contains([]byte(k), raw) {
			t.Fatalf("attestation stored under %q", k)
		}
	}
	for k, v := range e.led.private {
		if bytes.Contains(v, raw) {
			t.Fatalf("attestation stored privately under %q", k)
		}
	}
}

// maksimal satu event per transaksi
func TestAtMostOneEventPerTransaction(t *testing.T) {
	e := newEnv(t)
	seen := map[string]int{}
	e.issue("d1", digestOf("a"), "NIM-1")
	if _, err := e.replace("d1", "d2", digestOf("b"), "NIM-1"); err != nil {
		t.Fatal(err)
	}
	for _, ev := range e.led.events {
		seen[ev.txID]++
	}
	for tx, n := range seen {
		if n != 1 {
			t.Errorf("%s emitted %d events", tx, n)
		}
	}
}
