package registry

import (
	"testing"
)

func TestSecondActiveDiplomaForSameHolderIsRefused(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	before := e.snapshot()
	raw := e.attest(att{id: "d2", hash: digestOf("b"), nim: "NIM-1"})
	_, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d2", digestOf("b"))
	wantCode(t, err, CodeHolderHasActive)
	if !sameState(before, e.snapshot()) {
		t.Fatal("rejected issuance wrote state")
	}
	// A different person is fine.
	e.issue("d3", digestOf("c"), "NIM-2")
}

func TestHolderEntriesLiveOnlyInTheIssuersCollection(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	want := map[string]string{
		pk("holders_ITBMSP", "holder~"+holderRefFor("NIM-1")): "d1",
		pk("holders_ITBMSP", "byDiploma~d1"):                  holderRefFor("NIM-1"),
	}
	if len(e.led.private) != len(want) {
		t.Fatalf("private entries: %v", e.led.private)
	}
	for k, v := range want {
		if string(e.led.private[k]) != v {
			t.Fatalf("missing private entry %q", k)
		}
	}
}

func TestPurgeHolder(t *testing.T) {
	for _, tc := range []struct{ name, msp, role string }{
		{"regulator governanceAdmin", RegulatorMSP, RoleGovernanceAdmin},
		{"own issuerAdmin", itb, RoleIssuerAdmin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.issue("d1", digestOf("a"), "NIM-1")
			e.issue("d2", digestOf("b"), "NIM-2")
			diplomaBefore := string(e.led.state[mustKey(t, e, itb, "d1")])
			if err := e.c.PurgeHolder(e.ctx(tc.msp, tc.role), "d1"); err != nil {
				t.Fatal(err)
			}
			if _, ok := e.holderSlot(itb, "NIM-1"); ok {
				t.Fatal("holder slot survived the purge")
			}
			if _, ok := e.led.private[pk("holders_ITBMSP", "byDiploma~d1")]; ok {
				t.Fatal("reverse entry survived the purge")
			}
			if len(e.led.purged) != 2 {
				t.Fatalf("expected 2 PurgePrivateData calls, got %v", e.led.purged)
			}
			// The other holder is untouched and the diploma record unchanged.
			if _, ok := e.holderSlot(itb, "NIM-2"); !ok {
				t.Fatal("unrelated holder purged")
			}
			if string(e.led.state[mustKey(t, e, itb, "d1")]) != diplomaBefore {
				t.Fatal("diploma record changed by purge")
			}
			// Idempotent.
			if err := e.c.PurgeHolder(e.ctx(tc.msp, tc.role), "d1"); err != nil {
				t.Fatalf("second purge: %v", err)
			}
			// Consequences: the diploma can still be revoked, but not replaced
			// (its holder is gone), and the freed holder may be issued again.
			_, err := e.replace("d1", "d3", digestOf("c"), "NIM-1")
			wantCode(t, err, CodeInvalidState)
			if _, err := e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d1", "ADMIN_ERROR"); err != nil {
				t.Fatalf("revoke after purge: %v", err)
			}
			e.issue("d4", digestOf("d"), "NIM-1")
		})
	}
}

func TestPurgeHolderRejections(t *testing.T) {
	for _, tc := range []struct {
		name, msp, role, id, code string
	}{
		{"registrar", itb, RoleRegistrar, "d1", CodeUnauthorized},
		{"reader", itb, "reader", "d1", CodeUnauthorized},
		{"regulator without governance role", RegulatorMSP, "reader", "d1", CodeUnauthorized},
		{"other issuer's admin", univB, RoleIssuerAdmin, "d1", CodeNotFound},
		{"governanceAdmin claim from a non-regulator MSP", itb, RoleGovernanceAdmin, "d1", CodeUnauthorized},
		{"unknown diploma", RegulatorMSP, RoleGovernanceAdmin, "missing", CodeNotFound},
		{"bad id", RegulatorMSP, RoleGovernanceAdmin, "../x", CodeBadArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.issue("d1", digestOf("a"), "NIM-1")
			before := e.snapshot()
			wantCode(t, e.c.PurgeHolder(e.ctx(tc.msp, tc.role), tc.id), tc.code)
			if !sameState(before, e.snapshot()) {
				t.Fatal("rejected purge wrote state")
			}
		})
	}
}

func mustKey(t *testing.T, e *env, msp, id string) string {
	t.Helper()
	k, err := diplomaKey(e.ctx(msp, ""), msp, id)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
