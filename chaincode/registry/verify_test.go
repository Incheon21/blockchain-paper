package registry

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hyperledger/fabric-contract-api-go/v2/metadata"
)

func TestVerifyUnknownRecordIsNotAnError(t *testing.T) {
	ctx := as(ledgerWithIssuer(t), testIssuer, "verifier")
	c := new(SmartContract)
	v, err := c.VerifyDiploma(ctx, testIssuer, "missing", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if v.Found || v.DocumentMatch || v.Status != "" || !v.IssuerRegistered || !v.IssuerEnabled {
		t.Fatalf("unexpected result for unknown record: %+v", v)
	}
	// Unknown issuer: still not an error, issuer flags are false.
	v, err = c.VerifyDiploma(ctx, "NobodyMSP", "d1", strings.Repeat("a", 64))
	if err != nil || v.Found || v.IssuerRegistered || v.IssuerEnabled {
		t.Fatalf("unexpected result for unknown issuer: %+v, %v", v, err)
	}
}

func TestVerifyReportsFactsSeparately(t *testing.T) {
	hash := strings.Repeat("a", 64)
	base, c := issued(t, "d1", hash)
	authority := as(base, AuthorityMSP, RoleGovernanceAdmin)
	other := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name   string
		setup  func()
		hash   string
		expect RegistryVerification
	}{
		{"active, matching", func() {}, hash,
			RegistryVerification{Found: true, DocumentMatch: true, Status: StatusActive, IssuerRegistered: true, IssuerEnabled: true}},
		{"active, modified file", func() {}, other,
			RegistryVerification{Found: true, Status: StatusActive, IssuerRegistered: true, IssuerEnabled: true}},
		{"issuer disabled later", func() {
			if _, err := c.SetIssuerEnabled(authority, testIssuer, false); err != nil {
				t.Fatal(err)
			}
		}, hash,
			RegistryVerification{Found: true, DocumentMatch: true, Status: StatusActive, IssuerRegistered: true}},
		{"revoked", func() {
			if _, err := c.RevokeDiploma(base, "d1", "FRAUD_CONFIRMED"); err != nil {
				t.Fatal(err)
			}
		}, hash,
			RegistryVerification{Found: true, DocumentMatch: true, Status: StatusRevoked, IssuerRegistered: true}},
	} {
		tc.setup() // cases build on one another, in order
		got, err := c.VerifyDiploma(base, testIssuer, "d1", tc.hash)
		if err != nil || *got != tc.expect {
			t.Fatalf("%s: got %+v, %v; want %+v", tc.name, got, err, tc.expect)
		}
	}
}

func TestVerifyResultHasNoOverallValidField(t *testing.T) {
	raw, err := json.Marshal(RegistryVerification{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		if strings.Contains(strings.ToLower(name), "valid") {
			t.Fatalf("field %q suggests a combined verdict", name)
		}
	}
}

func TestVerifyIsReadOnly(t *testing.T) {
	base, c := issued(t, "d1", strings.Repeat("a", 64))
	before := snapshot(base)
	for _, h := range []string{strings.Repeat("a", 64), strings.Repeat("b", 64)} {
		if _, err := c.VerifyDiploma(base, testIssuer, "d1", h); err != nil {
			t.Fatal(err)
		}
	}
	if !sameState(before, snapshot(base)) {
		t.Fatal("verification wrote state")
	}
}

// Fabric validates return values against the generated schema, so fields that
// are legitimately absent must be optional in it.
func TestVerificationSchemaAllowsAbsentFields(t *testing.T) {
	components := &metadata.ComponentMetadata{}
	if _, err := metadata.GetSchema(reflect.TypeOf(RegistryVerification{}), components); err != nil {
		t.Fatal(err)
	}
	for _, required := range components.Schemas["RegistryVerification"].Required {
		if required == "status" || required == "replacedBy" {
			t.Fatalf("field %s must be optional", required)
		}
	}
}
