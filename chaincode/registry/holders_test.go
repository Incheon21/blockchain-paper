package registry

import (
	"encoding/json"
	"reflect"
	"strings"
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

// publicState copies the public world state, for "public records untouched".
func publicState(e *env) map[string]string {
	out := map[string]string{}
	for k, v := range e.led.state {
		out[k] = string(v)
	}
	return out
}

func TestPurgeHolderFollowsTheReplacementChain(t *testing.T) {
	for _, from := range []string{"dA", "dB", "dC"} {
		for _, caller := range []struct{ msp, role string }{{RegulatorMSP, RoleGovernanceAdmin}, {itb, RoleIssuerAdmin}} {
			t.Run(from+"/"+caller.msp, func(t *testing.T) {
				e := newEnv(t)
				e.issue("dA", digestOf("a"), "NIM-1")
				e.issue("dX", digestOf("e"), "NIM-9") // unrelated holder at the same issuer
				if _, err := e.replace("dA", "dB", digestOf("b"), "NIM-1"); err != nil {
					t.Fatal(err)
				}
				if _, err := e.replace("dB", "dC", digestOf("c"), "NIM-1"); err != nil {
					t.Fatal(err)
				}
				ref := holderRefFor("NIM-1")
				for _, id := range []string{"dA", "dB", "dC"} {
					if string(e.led.private[pk("holders_ITBMSP", "byDiploma~"+id)]) != ref {
						t.Fatalf("setup: byDiploma~%s missing", id)
					}
				}
				publicBefore := publicState(e)
				if err := e.c.PurgeHolder(e.ctx(caller.msp, caller.role), from); err != nil {
					t.Fatal(err)
				}
				for k, v := range e.led.private {
					if strings.Contains(k, ref) || string(v) == ref || strings.Contains(k, "byDiploma~dA") ||
						strings.Contains(k, "byDiploma~dB") || strings.Contains(k, "byDiploma~dC") {
						t.Fatalf("holder-derived private entry survived: %q", k)
					}
				}
				// The unrelated holder is untouched.
				if _, ok := e.holderSlot(itb, "NIM-9"); !ok {
					t.Fatal("unrelated holder purged")
				}
				if len(e.led.private) != 2 {
					t.Fatalf("private entries: %v", e.led.private)
				}
				if got := publicState(e); !reflect.DeepEqual(got, publicBefore) {
					t.Fatal("public diploma records changed by purge")
				}
				// Idempotent, and a second purge from another member is fine too.
				if err := e.c.PurgeHolder(e.ctx(caller.msp, caller.role), "dB"); err != nil {
					t.Fatalf("second purge: %v", err)
				}
			})
		}
	}
}

func TestPurgeHolderChainWalkSurvivesLoops(t *testing.T) {
	e := newEnv(t)
	e.issue("dA", digestOf("a"), "NIM-1")
	if _, err := e.replace("dA", "dB", digestOf("b"), "NIM-1"); err != nil {
		t.Fatal(err)
	}
	// Corrupt the public links into a cycle: dA.replacedBy=dB, dB.replacedBy=dA.
	kb := mustKey(t, e, itb, "dB")
	var b Diploma
	if err := json.Unmarshal(e.led.state[kb], &b); err != nil {
		t.Fatal(err)
	}
	b.ReplacedBy = "dA"
	raw, _ := json.Marshal(&b)
	e.led.state[kb] = raw
	if err := e.c.PurgeHolder(e.ctx(RegulatorMSP, RoleGovernanceAdmin), "dB"); err != nil {
		t.Fatal(err)
	}
	if len(e.led.private) != 0 {
		t.Fatalf("private entries survived: %v", e.led.private)
	}
}

func TestPurgeHolderIsDeterministic(t *testing.T) {
	var first []string
	for i := 0; i < 5; i++ {
		e := newEnv(t)
		e.issue("dA", digestOf("a"), "NIM-1")
		if _, err := e.replace("dA", "dB", digestOf("b"), "NIM-1"); err != nil {
			t.Fatal(err)
		}
		if err := e.c.PurgeHolder(e.ctx(RegulatorMSP, RoleGovernanceAdmin), "dB"); err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = e.led.purged
		} else if !reflect.DeepEqual(first, e.led.purged) {
			t.Fatalf("purge order differs: %v vs %v", first, e.led.purged)
		}
	}
}
