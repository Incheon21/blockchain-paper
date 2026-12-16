package registry

import (
	"strings"
	"testing"
)

func TestRegisterAndReadIssuer(t *testing.T) {
	ctx := testContext(AuthorityMSP, RoleGovernanceAdmin)
	c := new(SmartContract)
	got, err := c.RegisterIssuer(ctx, "UniversityMSP")
	if err != nil {
		t.Fatal(err)
	}
	if got.MSPID != "UniversityMSP" || !got.Enabled || got.RegisteredAt != "2026-11-03T00:00:00Z" || got.UpdatedAt != got.RegisteredAt {
		t.Fatalf("unexpected issuer: %+v", got)
	}
	// Reads are open to any channel member, including a verifier.
	read, err := c.ReadIssuer(as(ctx, "SomeoneMSP", "verifier"), "UniversityMSP")
	if err != nil || *read != *got {
		t.Fatalf("read issuer: %+v, %v", read, err)
	}
	if _, err := c.ReadIssuer(ctx, "Unknown"); err == nil {
		t.Fatal("unknown issuer read succeeded")
	}
	if _, err := c.RegisterIssuer(ctx, "UniversityMSP"); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
}

func TestGovernanceRejections(t *testing.T) {
	for _, tc := range []struct{ name, msp, role, newID, existingID string }{
		{"issuer admin cannot govern", testIssuer, RoleIssuerAdmin, "NewMSP", testIssuer},
		{"issuer cannot self-govern with governance role", testIssuer, RoleGovernanceAdmin, "NewMSP", testIssuer},
		{"authority without role", AuthorityMSP, "", "NewMSP", testIssuer},
		{"authority registrar", AuthorityMSP, RoleRegistrar, "NewMSP", testIssuer},
		{"invalid MSP ID", AuthorityMSP, RoleGovernanceAdmin, "../x", "../x"},
		{"empty MSP ID", AuthorityMSP, RoleGovernanceAdmin, "", ""},
		{"unregistered MSP ID", AuthorityMSP, RoleGovernanceAdmin, testIssuer, "Unregistered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := ledgerWithIssuer(t)
			before := snapshot(base)
			c := new(SmartContract)
			caller := as(base, tc.msp, tc.role)
			if _, err := c.RegisterIssuer(caller, tc.newID); err == nil {
				t.Fatal("RegisterIssuer should be rejected")
			}
			if _, err := c.SetIssuerEnabled(caller, tc.existingID, false); err == nil {
				t.Fatal("SetIssuerEnabled should be rejected")
			}
			if !sameState(before, snapshot(base)) {
				t.Fatal("rejected governance call wrote state")
			}
		})
	}
}

func TestDisabledIssuerCannotIssueOrReplaceButCanRevoke(t *testing.T) {
	hash := strings.Repeat("a", 64)
	base, c := issued(t, "d1", hash)
	authority := as(base, AuthorityMSP, RoleGovernanceAdmin)
	disabled, err := c.SetIssuerEnabled(authority, testIssuer, false)
	if err != nil || disabled.Enabled {
		t.Fatalf("disable: %+v, %v", disabled, err)
	}
	before := snapshot(base)
	if _, err := c.IssueDiploma(as(base, testIssuer, RoleRegistrar), "d2", hash); err == nil {
		t.Fatal("disabled issuer issued a diploma")
	}
	if _, err := c.ReplaceDiploma(base, "d1", "d2", strings.Repeat("b", 64), "ADMIN_ERROR"); err == nil {
		t.Fatal("disabled issuer replaced a diploma")
	}
	if !sameState(before, snapshot(base)) {
		t.Fatal("rejected calls wrote state")
	}
	// Disabling does not rewrite history: the old diploma is still ACTIVE and verifies.
	v, err := c.VerifyDiploma(base, testIssuer, "d1", hash)
	if err != nil || !v.Found || !v.DocumentMatch || v.Status != StatusActive {
		t.Fatalf("existing diploma changed when issuer was disabled: %+v, %v", v, err)
	}
	if !v.IssuerRegistered || v.IssuerEnabled {
		t.Fatalf("issuer state must be reported separately: %+v", v)
	}
	if got, err := c.RevokeDiploma(base, "d1", "FRAUD_CONFIRMED"); err != nil || got.Status != StatusRevoked {
		t.Fatalf("disabled issuer could not revoke: %+v, %v", got, err)
	}
	// Re-enabling restores issuance.
	if _, err := c.SetIssuerEnabled(authority, testIssuer, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.IssueDiploma(as(base, testIssuer, RoleRegistrar), "d2", hash); err != nil {
		t.Fatalf("re-enabled issuer could not issue: %v", err)
	}
}

func TestUnregisteredOrganizationCannotIssue(t *testing.T) {
	base := ledgerWithIssuer(t)
	before := snapshot(base)
	// The authority is not an issuer unless it registers itself as one.
	if _, err := new(SmartContract).IssueDiploma(as(base, AuthorityMSP, RoleRegistrar), "d1", strings.Repeat("a", 64)); err == nil {
		t.Fatal("unregistered organization issued a diploma")
	}
	if !sameState(before, snapshot(base)) {
		t.Fatal("rejected issuance wrote state")
	}
}

func TestIssuersAreIsolated(t *testing.T) {
	base, c := issued(t, "d1", strings.Repeat("a", 64))
	authority := as(base, AuthorityMSP, RoleGovernanceAdmin)
	if _, err := c.RegisterIssuer(authority, "SecondMSP"); err != nil {
		t.Fatal(err)
	}
	second := "SecondMSP"
	// The same diploma ID under another issuer is a different record.
	if _, err := c.IssueDiploma(as(base, second, RoleRegistrar), "d1", strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RevokeDiploma(as(base, second, RoleIssuerAdmin), "d1", "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	first, err := c.ReadDiploma(base, testIssuer, "d1")
	if err != nil || first.Status != StatusActive {
		t.Fatalf("revocation by another issuer touched this record: %+v, %v", first, err)
	}
}
