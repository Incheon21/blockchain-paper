package registry

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// as returns a context that shares ctx's ledger state but uses another caller.
func as(ctx *contractapi.TransactionContext, msp, role string) *contractapi.TransactionContext {
	next := new(contractapi.TransactionContext)
	next.SetStub(ctx.GetStub())
	next.SetClientIdentity(&testIdentity{msp: msp, role: role})
	return next
}

func snapshot(ctx *contractapi.TransactionContext) map[string]string {
	out := make(map[string]string)
	for k, v := range ctx.GetStub().(*memoryStub).state {
		out[k] = string(v)
	}
	return out
}

func sameState(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// testOtherIssuer is a second registered, enabled issuer, so that cross-issuer
// attempts are rejected by record scoping and not merely by "not registered".
const testOtherIssuer = "OtherMSP"

// issued returns a ledger where testIssuer and testOtherIssuer are registered
// and testIssuer has issued one diploma. The returned context acts as
// testIssuer's issuerAdmin.
func issued(t *testing.T, id, hash string) (*contractapi.TransactionContext, *SmartContract) {
	t.Helper()
	base := ledgerWithIssuer(t)
	if _, err := new(SmartContract).RegisterIssuer(base, testOtherIssuer); err != nil {
		t.Fatal(err)
	}
	ctx := as(base, testIssuer, RoleRegistrar)
	c := new(SmartContract)
	if _, err := c.IssueDiploma(ctx, id, hash); err != nil {
		t.Fatal(err)
	}
	return as(ctx, testIssuer, RoleIssuerAdmin), c
}

func TestRevokeDiploma(t *testing.T) {
	hash := strings.Repeat("a", 64)
	ctx, c := issued(t, "d1", hash)
	got, err := c.RevokeDiploma(ctx, "d1", "FRAUD_CONFIRMED")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusRevoked || got.ReasonCode != ReasonFraudConfirmed {
		t.Fatalf("unexpected revoked record: %+v", got)
	}
	if got.DocumentHash != hash || got.IssuedTxID != "tx-test" {
		t.Fatalf("revocation changed issuance fields: %+v", got)
	}
	read, err := c.ReadDiploma(ctx, testIssuer, "d1")
	if err != nil || *read != *got {
		t.Fatalf("stored record differs from returned record: %+v, %v", read, err)
	}
	v, err := c.VerifyDiploma(ctx, testIssuer, "d1", hash)
	if err != nil || !v.Found || !v.DocumentMatch || v.Status != StatusRevoked {
		t.Fatalf("revoked record must match the file but report REVOKED: %+v, %v", v, err)
	}
}

func TestRevokeRejections(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, msp, role, id, reason string
	}{
		{"registrar cannot revoke", testIssuer, RoleRegistrar, "d1", "ADMIN_ERROR"},
		{"missing role", testIssuer, "", "d1", "ADMIN_ERROR"},
		{"registered other issuer cannot revoke", testOtherIssuer, RoleIssuerAdmin, "d1", "ADMIN_ERROR"},
		{"unregistered organization cannot revoke", "UnregisteredMSP", RoleIssuerAdmin, "d1", "ADMIN_ERROR"},
		{"unknown reason", testIssuer, RoleIssuerAdmin, "d1", "STUDENT_NAME_CHANGED"},
		{"empty reason", testIssuer, RoleIssuerAdmin, "d1", ""},
		{"unknown diploma", testIssuer, RoleIssuerAdmin, "missing", "ADMIN_ERROR"},
		{"invalid ID", testIssuer, RoleIssuerAdmin, "../d1", "ADMIN_ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, c := issued(t, "d1", hash)
			before := snapshot(base)
			if _, err := c.RevokeDiploma(as(base, tc.msp, tc.role), tc.id, tc.reason); err == nil {
				t.Fatal("expected rejection")
			}
			if !sameState(before, snapshot(base)) {
				t.Fatal("rejected revocation wrote state")
			}
		})
	}
}

func TestRevokeIsTerminal(t *testing.T) {
	ctx, c := issued(t, "d1", strings.Repeat("a", 64))
	if _, err := c.RevokeDiploma(ctx, "d1", "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(ctx)
	if _, err := c.RevokeDiploma(ctx, "d1", "FRAUD_CONFIRMED"); err == nil || !strings.Contains(err.Error(), "invalid state") {
		t.Fatalf("second revocation: %v", err)
	}
	if _, err := c.ReplaceDiploma(ctx, "d1", "d2", strings.Repeat("b", 64), "DOCUMENT_REISSUED"); err == nil || !strings.Contains(err.Error(), "invalid state") {
		t.Fatalf("replacing a revoked diploma: %v", err)
	}
	if !sameState(before, snapshot(ctx)) {
		t.Fatal("rejected transitions changed state")
	}
	// The registrar cannot reissue under the same ID to bypass revocation.
	if _, err := c.IssueDiploma(as(ctx, testIssuer, RoleRegistrar), "d1", strings.Repeat("c", 64)); err == nil {
		t.Fatal("revoked ID was reissued")
	}
}

func TestReplaceDiploma(t *testing.T) {
	oldHash, newHash := strings.Repeat("a", 64), strings.Repeat("b", 64)
	ctx, c := issued(t, "d1", oldHash)
	got, err := c.ReplaceDiploma(ctx, "d1", "d2", newHash, "DOCUMENT_REISSUED")
	if err != nil {
		t.Fatal(err)
	}
	if got.DiplomaID != "d2" || got.Status != StatusActive || got.Replaces != "d1" || got.DocumentHash != newHash {
		t.Fatalf("unexpected replacement: %+v", got)
	}
	old, err := c.ReadDiploma(ctx, testIssuer, "d1")
	if err != nil {
		t.Fatal(err)
	}
	if old.Status != StatusSuperseded || old.ReplacedBy != "d2" || old.ReasonCode != ReasonDocumentReissued || old.DocumentHash != oldHash {
		t.Fatalf("unexpected superseded record: %+v", old)
	}
	v, err := c.VerifyDiploma(ctx, testIssuer, "d1", oldHash)
	if err != nil || !v.DocumentMatch || v.Status != StatusSuperseded || v.ReplacedBy != "d2" {
		t.Fatalf("superseded record must point to its successor: %+v, %v", v, err)
	}
	v, err = c.VerifyDiploma(ctx, testIssuer, "d2", newHash)
	if err != nil || !v.Found || !v.DocumentMatch || v.Status != StatusActive || v.ReplacedBy != "" {
		t.Fatalf("replacement did not verify: %+v, %v", v, err)
	}
	if _, err := c.ReplaceDiploma(ctx, "d1", "d3", strings.Repeat("c", 64), "ADMIN_ERROR"); err == nil {
		t.Fatal("superseded diploma was replaced again")
	}
	if _, err := c.RevokeDiploma(ctx, "d1", "ADMIN_ERROR"); err == nil {
		t.Fatal("superseded diploma was revoked")
	}
	// The replacement itself can be revoked or replaced later.
	if _, err := c.RevokeDiploma(ctx, "d2", "ADMIN_ERROR"); err != nil {
		t.Fatalf("revoking replacement: %v", err)
	}
}

func TestReplaceRejections(t *testing.T) {
	good := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name, msp, role, oldID, newID, hash, reason string
	}{
		{"registrar cannot replace", testIssuer, RoleRegistrar, "d1", "d2", good, "ADMIN_ERROR"},
		{"registered other issuer cannot replace", testOtherIssuer, RoleIssuerAdmin, "d1", "d2", good, "ADMIN_ERROR"},
		{"unregistered organization cannot replace", "UnregisteredMSP", RoleIssuerAdmin, "d1", "d2", good, "ADMIN_ERROR"},
		{"unknown reason", testIssuer, RoleIssuerAdmin, "d1", "d2", good, "OTHER"},
		{"invalid hash", testIssuer, RoleIssuerAdmin, "d1", "d2", "xyz", "ADMIN_ERROR"},
		{"uppercase hash", testIssuer, RoleIssuerAdmin, "d1", "d2", strings.Repeat("B", 64), "ADMIN_ERROR"},
		{"same ID", testIssuer, RoleIssuerAdmin, "d1", "d1", good, "ADMIN_ERROR"},
		{"unknown old", testIssuer, RoleIssuerAdmin, "missing", "d2", good, "ADMIN_ERROR"},
		{"new ID taken", testIssuer, RoleIssuerAdmin, "d1", "taken", good, "ADMIN_ERROR"},
		{"invalid new ID", testIssuer, RoleIssuerAdmin, "d1", "../d2", good, "ADMIN_ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, c := issued(t, "d1", strings.Repeat("a", 64))
			if _, err := c.IssueDiploma(as(base, testIssuer, RoleRegistrar), "taken", strings.Repeat("c", 64)); err != nil {
				t.Fatal(err)
			}
			before := snapshot(base)
			if _, err := c.ReplaceDiploma(as(base, tc.msp, tc.role), tc.oldID, tc.newID, tc.hash, tc.reason); err == nil {
				t.Fatal("expected rejection")
			}
			if !sameState(before, snapshot(base)) {
				t.Fatal("rejected replacement wrote state")
			}
		})
	}
}

// The in-memory stub cannot show atomicity: that comes from Fabric discarding
// a transaction's write set when the chaincode returns an error. This test only
// checks what a successful replacement writes.
func TestReplaceWritesBothDiplomaRecordsAndNothingElse(t *testing.T) {
	ctx, c := issued(t, "d1", strings.Repeat("a", 64))
	before := snapshot(ctx)
	if _, err := c.ReplaceDiploma(ctx, "d1", "d2", strings.Repeat("b", 64), "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	after := snapshot(ctx)
	changed, created := 0, 0
	for k, v := range after {
		old, existed := before[k]
		switch {
		case !existed:
			created++
		case old != v:
			changed++
		}
	}
	if changed != 1 || created != 1 || len(after) != len(before)+1 {
		t.Fatalf("expected one updated and one new record, got %d changed, %d created", changed, created)
	}
	for key, raw := range ctx.GetStub().(*memoryStub).state {
		if strings.HasPrefix(key, "\x00issuer\x00") {
			continue
		}
		for _, field := range []string{`"diplomaId"`, `"issuerMSP"`, `"documentHash"`, `"status"`} {
			if !bytes.Contains(raw, []byte(field)) {
				t.Fatalf("record lacks %s: %s", field, raw)
			}
		}
	}
}

// A cross-issuer attempt on an ID that exists only under the first issuer must
// fail even though the caller is a registered, enabled issuer admin.
func TestRegisteredIssuerCannotTouchAnotherIssuersDiploma(t *testing.T) {
	base, c := issued(t, "only-under-first", strings.Repeat("a", 64))
	other := as(base, testOtherIssuer, RoleIssuerAdmin)
	before := snapshot(base)
	if _, err := c.RevokeDiploma(other, "only-under-first", "ADMIN_ERROR"); err == nil {
		t.Fatal("cross-issuer revoke succeeded")
	}
	if _, err := c.ReplaceDiploma(other, "only-under-first", "new-id", strings.Repeat("b", 64), "ADMIN_ERROR"); err == nil {
		t.Fatal("cross-issuer replace succeeded")
	}
	if !sameState(before, snapshot(base)) {
		t.Fatal("rejected cross-issuer calls wrote state")
	}
	v, err := c.VerifyDiploma(other, testIssuer, "only-under-first", strings.Repeat("a", 64))
	if err != nil || v.Status != StatusActive {
		t.Fatalf("record changed: %+v, %v", v, err)
	}
}
