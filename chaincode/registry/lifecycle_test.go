package registry

import (
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
)

func TestRevokeDiploma(t *testing.T) {
	e := newEnv(t)
	hash := digestOf("a")
	e.issue("d1", hash, "NIM-1")
	ctx := e.ctx(itb, RoleIssuerAdmin)
	got, err := e.c.RevokeDiploma(ctx, "d1", "FRAUD_CONFIRMED")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusRevoked || got.ReasonCode != ReasonFraudConfirmed || got.DocumentHash != hash || got.Version != 1 {
		t.Fatalf("unexpected revoked record: %+v", got)
	}
	evs := events(ctx)
	if len(evs) != 1 || evs[0].name != "DiplomaRevoked" ||
		string(evs[0].payload) != `{"issuerMSP":"ITBMSP","diplomaId":"d1","reasonCode":"FRAUD_CONFIRMED"}` {
		t.Fatalf("events: %+v", evs)
	}
	v, err := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "d1", hash)
	if err != nil || !v.Found || !v.DocumentMatch || v.Status != StatusRevoked {
		t.Fatalf("revoked record must match the file but report REVOKED: %+v, %v", v, err)
	}
	// The holder slot is freed, the reverse entry kept.
	if _, ok := e.holderSlot(itb, "NIM-1"); ok {
		t.Fatal("holder slot still taken after revoke")
	}
	if got := e.led.private[pk(holdersCollection(itb), byDiplomaKey("d1"))]; string(got) != holderRefFor("NIM-1") {
		t.Fatal("byDiploma entry must survive revoke")
	}
	// The holder can be issued again under a new ID.
	e.issue("d1-new", digestOf("b"), "NIM-1")
}

func TestRevokeRejections(t *testing.T) {
	for _, tc := range []struct {
		name, msp, role, id, reason, code string
	}{
		{"registrar cannot revoke", itb, RoleRegistrar, "d1", "ADMIN_ERROR", CodeUnauthorized},
		{"missing role", itb, "", "d1", "ADMIN_ERROR", CodeUnauthorized},
		{"other issuer cannot revoke", univB, RoleIssuerAdmin, "d1", "ADMIN_ERROR", CodeNotFound},
		{"regulator governanceAdmin cannot revoke", RegulatorMSP, RoleGovernanceAdmin, "d1", "ADMIN_ERROR", CodeUnauthorized},
		{"unknown reason", itb, RoleIssuerAdmin, "d1", "STUDENT_NAME_CHANGED", CodeBadArgument},
		{"empty reason", itb, RoleIssuerAdmin, "d1", "", CodeBadArgument},
		{"unknown diploma", itb, RoleIssuerAdmin, "missing", "ADMIN_ERROR", CodeNotFound},
		{"invalid ID", itb, RoleIssuerAdmin, "../d1", "ADMIN_ERROR", CodeBadArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.issue("d1", digestOf("a"), "NIM-1")
			before := e.snapshot()
			_, err := e.c.RevokeDiploma(e.ctx(tc.msp, tc.role), tc.id, tc.reason)
			wantCode(t, err, tc.code)
			if !sameState(before, e.snapshot()) {
				t.Fatal("rejected revocation wrote state")
			}
		})
	}
}

func TestRevokeIsTerminal(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	if _, err := e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d1", "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	before := e.snapshot()
	_, err := e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d1", "FRAUD_CONFIRMED")
	wantCode(t, err, CodeInvalidState)
	_, err = e.replace("d1", "d2", digestOf("b"), "NIM-1")
	wantCode(t, err, CodeInvalidState)
	if !sameState(before, e.snapshot()) {
		t.Fatal("rejected transitions changed state")
	}
	// The registrar cannot reissue under the same ID to bypass revocation.
	raw := e.attest(att{id: "d1", hash: digestOf("c")})
	_, err = e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d1", digestOf("c"))
	wantCode(t, err, CodeExists)
}

func TestReplaceDiploma(t *testing.T) {
	e := newEnv(t)
	oldHash, newHash := digestOf("a"), digestOf("b")
	e.issue("d1", oldHash, "NIM-1")
	raw := e.attest(att{id: "d2", hash: newHash, nim: "NIM-1"})
	ctx := e.withAttestation(itb, RoleIssuerAdmin, raw)
	got, err := e.c.ReplaceDiploma(ctx, "d1", "d2", newHash, "DOCUMENT_REISSUED")
	if err != nil {
		t.Fatal(err)
	}
	if got.DiplomaID != "d2" || got.Status != StatusActive || got.Replaces != "d1" || got.DocumentHash != newHash ||
		got.Version != 2 || len(got.AttestationDigest) != 64 {
		t.Fatalf("unexpected replacement: %+v", got)
	}
	// One event only, and it is DiplomaReplaced.
	evs := events(ctx)
	if len(evs) != 1 || evs[0].name != "DiplomaReplaced" ||
		string(evs[0].payload) != `{"issuerMSP":"ITBMSP","oldId":"d1","newId":"d2","version":2}` {
		t.Fatalf("events: %+v", evs)
	}
	old, err := e.c.ReadDiploma(e.ctx(itb, "reader"), itb, "d1")
	if err != nil {
		t.Fatal(err)
	}
	if old.Status != StatusSuperseded || old.ReplacedBy != "d2" || old.ReasonCode != ReasonDocumentReissued || old.DocumentHash != oldHash || old.Version != 1 {
		t.Fatalf("unexpected superseded record: %+v", old)
	}
	v, _ := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "d1", oldHash)
	if !v.DocumentMatch || v.Status != StatusSuperseded || v.ReplacedBy != "d2" || v.Version != 1 {
		t.Fatalf("superseded record must point to its successor: %+v", v)
	}
	v, _ = e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "d2", newHash)
	if !v.Found || !v.DocumentMatch || v.Status != StatusActive || v.ReplacedBy != "" || v.Version != 2 {
		t.Fatalf("replacement did not verify: %+v", v)
	}
	// The holder slot now points at the replacement, so it still blocks a
	// second ACTIVE diploma.
	if slot, _ := e.holderSlot(itb, "NIM-1"); slot != "d2" {
		t.Fatalf("holder slot = %q", slot)
	}
	raw = e.attest(att{id: "d9", hash: digestOf("e"), nim: "NIM-1"})
	_, err = e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d9", digestOf("e"))
	wantCode(t, err, CodeHolderHasActive)
	// The replacement has the issuer+Regulator policy; the old one is not rewritten.
	key, _ := diplomaKey(ctx, itb, "d2")
	if len(e.led.sbe[key]) == 0 {
		t.Fatal("replacement has no state-based endorsement policy")
	}
	// Superseded records cannot be replaced or revoked again.
	_, err = e.replace("d1", "d3", digestOf("c"), "NIM-1")
	wantCode(t, err, CodeInvalidState)
	_, err = e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d1", "ADMIN_ERROR")
	wantCode(t, err, CodeInvalidState)
	// A second replacement bumps the version again.
	third, err := e.replace("d2", "d3", digestOf("c"), "NIM-1")
	if err != nil || third.Version != 3 {
		t.Fatalf("third version: %+v, %v", third, err)
	}
}

func TestReplaceRejections(t *testing.T) {
	good := digestOf("b")
	for _, tc := range []struct {
		name, msp, role, oldID, newID, hash, reason, code string
		att                                               *att
	}{
		{name: "registrar cannot replace", msp: itb, role: RoleRegistrar, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR", code: CodeUnauthorized},
		{name: "other issuer cannot replace", msp: univB, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR", code: CodeNotFound, att: &att{msp: univB, id: "d2", hash: good}},
		{name: "unregistered organization", msp: "GhostMSP", role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR", code: CodeIssuerUnknown},
		{name: "unknown reason", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "OTHER", code: CodeBadArgument},
		{name: "invalid hash", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: "xyz", reason: "ADMIN_ERROR", code: CodeBadArgument},
		{name: "uppercase hash", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: digestOf("B"), reason: "ADMIN_ERROR", code: CodeBadArgument},
		{name: "same ID", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d1", hash: good, reason: "ADMIN_ERROR", code: CodeBadArgument},
		{name: "unknown old", msp: itb, role: RoleIssuerAdmin, oldID: "missing", newID: "d2", hash: good, reason: "ADMIN_ERROR", code: CodeNotFound},
		{name: "new ID taken", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "taken", hash: good, reason: "ADMIN_ERROR", code: CodeExists, att: &att{id: "taken", hash: good}},
		{name: "invalid new ID", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "../d2", hash: good, reason: "ADMIN_ERROR", code: CodeBadArgument},
		{name: "no attestation", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR", code: "E_ATTESTATION_MISSING", att: &att{}},
		{name: "replacement for a different holder", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR",
			code: "E_ATTESTATION_HOLDER_MISMATCH", att: &att{id: "d2", hash: good, nim: "NIM-999"}},
		{name: "VERIFY attestation", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR",
			code: "E_ATTESTATION_PURPOSE_MISMATCH", att: &att{purpose: attestation.PurposeVerify, id: "d2", hash: good}},
		{name: "attestation for other hash", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR",
			code: "E_ATTESTATION_BINDING_MISMATCH", att: &att{id: "d2", hash: digestOf("e")}},
		{name: "not graduated", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR",
			code: "E_ATTESTATION_NOT_GRADUATED", att: &att{id: "d2", hash: good, status: attestation.NotGraduated}},
		{name: "expired attestation", msp: itb, role: RoleIssuerAdmin, oldID: "d1", newID: "d2", hash: good, reason: "ADMIN_ERROR",
			code: "E_ATTESTATION_EXPIRED", att: &att{id: "d2", hash: good, observed: t0.Add(-time.Hour), validity: time.Minute}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.issue("d1", digestOf("a"), "NIM-1")
			e.issue("taken", digestOf("c"), "NIM-2")
			var raw []byte
			if tc.att == nil {
				id, hash := tc.newID, tc.hash
				if !idPattern.MatchString(id) || !hashPattern.MatchString(hash) {
					id, hash = "d2", good // argument errors are caught before the attestation matters
				}
				raw = e.attest(att{id: id, hash: hash, nim: "NIM-1"})
			} else if tc.att.id != "" {
				a := *tc.att
				if a.nim == "" {
					a.nim = "NIM-1"
				}
				raw = e.attest(a)
			}
			before := e.snapshot()
			_, err := e.c.ReplaceDiploma(e.withAttestation(tc.msp, tc.role, raw), tc.oldID, tc.newID, tc.hash, tc.reason)
			wantCode(t, err, tc.code)
			if !sameState(before, e.snapshot()) {
				t.Fatal("rejected replacement wrote state")
			}
		})
	}
}

// The in-memory stub cannot show atomicity; that comes from Fabric discarding a
// failed transaction's write set. This only checks what a successful
// replacement writes to the public state.
func TestReplaceWritesExactlyTheExpectedPublicKeys(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	before := e.snapshot()
	if _, err := e.replace("d1", "d2", digestOf("b"), "NIM-1"); err != nil {
		t.Fatal(err)
	}
	after := e.snapshot()
	var changed, created []string
	for k, v := range after {
		if !strings.HasPrefix(k, "pub|") {
			continue
		}
		if old, ok := before[k]; !ok {
			created = append(created, k)
		} else if old != v {
			changed = append(changed, k)
		}
	}
	// changed: old diploma. created: new diploma and the challenge record.
	if len(changed) != 1 || len(created) != 2 {
		t.Fatalf("changed %q, created %q", changed, created)
	}
}

func TestCrossIssuerAttemptsFail(t *testing.T) {
	e := newEnv(t)
	e.issue("only-under-itb", digestOf("a"), "NIM-1")
	before := e.snapshot()
	_, err := e.c.RevokeDiploma(e.ctx(univB, RoleIssuerAdmin), "only-under-itb", "ADMIN_ERROR")
	wantCode(t, err, CodeNotFound)
	raw := e.attest(att{msp: univB, id: "new-id", hash: digestOf("b")})
	_, err = e.c.ReplaceDiploma(e.withAttestation(univB, RoleIssuerAdmin, raw), "only-under-itb", "new-id", digestOf("b"), "ADMIN_ERROR")
	wantCode(t, err, CodeNotFound)
	if !sameState(before, e.snapshot()) {
		t.Fatal("rejected cross-issuer calls wrote state")
	}
}
