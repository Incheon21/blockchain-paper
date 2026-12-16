package registry

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVerifyUnknownRecordIsNotAnError(t *testing.T) {
	e := newEnv(t)
	got, err := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "missing", digestOf("a"))
	if err != nil || got.Found || got.DocumentMatch || got.Status != "" || !got.IssuerRegistered || !got.IssuerEnabled || got.Version != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = e.c.VerifyDiploma(e.ctx(itb, "reader"), "UnknownMSP", "missing", digestOf("a"))
	if err != nil || got.Found || got.IssuerRegistered || got.IssuerEnabled {
		t.Fatalf("unregistered issuer: %+v, %v", got, err)
	}
}

func TestVerifyReportsFactsSeparately(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	e.issue("d2", digestOf("b"), "NIM-2")
	if _, err := e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d2", "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SetIssuerEnabled(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, false); err != nil {
		t.Fatal(err)
	}
	v := func(id, hash string) *RegistryVerification {
		got, err := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, id, hash)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := v("d1", digestOf("a")); !got.Found || !got.DocumentMatch || got.Status != StatusActive || !got.IssuerRegistered || got.IssuerEnabled {
		t.Fatalf("active record of a disabled issuer: %+v", got)
	}
	if got := v("d1", digestOf("9")); !got.Found || got.DocumentMatch {
		t.Fatalf("changed file: %+v", got)
	}
	if got := v("d2", digestOf("b")); !got.DocumentMatch || got.Status != StatusRevoked {
		t.Fatalf("revoked: %+v", got)
	}
}

func TestVerifyResultHasNoOverallValidField(t *testing.T) {
	e := newEnv(t)
	got, _ := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "x", digestOf("a"))
	raw, _ := json.Marshal(got)
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	for name := range fields {
		if strings.Contains(strings.ToLower(name), "valid") {
			t.Fatalf("combined verdict field %q", name)
		}
	}
}

func TestVerificationErrors(t *testing.T) {
	e := newEnv(t)
	_, err := e.c.ReadDiploma(e.ctx(itb, "reader"), itb, "missing")
	wantCode(t, err, CodeNotFound)
	for _, tc := range []struct{ name, issuer, id, hash string }{
		{"malformed hash", itb, "missing", "invalid"},
		{"uppercase hash", itb, "missing", digestOf("A")},
		{"malformed diploma ID", itb, "../x", digestOf("a")},
		{"empty diploma ID", itb, "", digestOf("a")},
		{"malformed issuer", "bad issuer", "d1", digestOf("a")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.c.VerifyDiploma(e.ctx(itb, "reader"), tc.issuer, tc.id, tc.hash)
			if got != nil {
				t.Fatalf("got %+v", got)
			}
			wantCode(t, err, CodeBadArgument)
		})
	}
}

func TestVerifyIsReadOnly(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	before := e.snapshot()
	ctx := e.ctx(itb, "reader")
	_, _ = e.c.VerifyDiploma(ctx, itb, "d1", digestOf("a"))
	_, _ = e.c.ReadDiploma(ctx, itb, "d1")
	_, _ = e.c.ReadOracleKeys(ctx, itb)
	_, _ = e.c.GetDiplomaHistory(ctx, itb, "d1")
	_, _ = e.c.ReadAuditAnchors(ctx)
	if !sameState(before, e.snapshot()) || len(events(ctx)) != 0 {
		t.Fatal("a read transaction wrote state or emitted an event")
	}
}
