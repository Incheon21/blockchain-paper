package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/hyperledger/fabric-chaincode-go/v2/pkg/statebased"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
	"github.com/hyperledger/fabric-contract-api-go/v2/metadata"
)

func TestContractCanBeRegistered(t *testing.T) {
	if _, err := contractapi.NewChaincode(&SmartContract{}); err != nil {
		t.Fatalf("register contract: %v", err)
	}
}

// The exported methods of SmartContract are exactly the transactions in
// contracts/chaincode-api.md; a stray exported helper would become a callable
// transaction.
func TestTransactionSet(t *testing.T) {
	want := []string{"AnchorAuditLog", "GetDiplomaHistory", "IssueDiploma", "PurgeHolder", "ReadAuditAnchors",
		"ReadDiploma", "ReadIssuer", "ReadOracleKeys", "RegisterIssuer", "RegisterOracleKey", "ReplaceDiploma",
		"RevokeDiploma", "RevokeOracleKey", "SetIssuerEnabled", "VerifyDiploma"}
	typ := reflect.TypeOf(&SmartContract{})
	var got []string
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		switch name {
		case "GetInfo", "GetName", "GetIgnore", "GetUnknownTransaction", "GetBeforeTransaction", "GetAfterTransaction", "GetTransactionContextHandler":
			continue
		}
		got = append(got, name)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("transactions\n got %v\nwant %v", got, want)
	}
}

// Fabric validates return values against generated schemas; fields that are
// absent on a new record must be optional there.
func TestSchemasAllowAbsentFields(t *testing.T) {
	for _, tc := range []struct {
		typ      reflect.Type
		name     string
		optional []string
	}{
		{reflect.TypeOf(Diploma{}), "Diploma", []string{"replaces", "replacedBy", "reasonCode"}},
		{reflect.TypeOf(RegistryVerification{}), "RegistryVerification", []string{"status", "replacedBy", "version"}},
		{reflect.TypeOf(OracleKey{}), "OracleKey", []string{"revokedAt"}},
		{reflect.TypeOf(HistoryEntry{}), "HistoryEntry", []string{"status", "version"}},
	} {
		components := &metadata.ComponentMetadata{}
		if _, err := metadata.GetSchema(tc.typ, components); err != nil {
			t.Fatal(err)
		}
		required := map[string]bool{}
		for _, r := range components.Schemas[tc.name].Required {
			required[r] = true
		}
		for _, f := range tc.optional {
			if required[f] {
				t.Errorf("%s.%s must be optional", tc.name, f)
			}
		}
	}
}

func TestIssueReadVerify(t *testing.T) {
	e := newEnv(t)
	hash := digestOf("a")
	raw := e.attest(att{id: "diploma-001", hash: hash})
	ctx := e.withAttestation(itb, RoleRegistrar, raw)
	d, err := e.c.IssueDiploma(ctx, "diploma-001", hash)
	if err != nil {
		t.Fatal(err)
	}
	var env attestation.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(env.Payload)
	if d.SchemaVersion != 2 || d.Version != 1 || d.Status != StatusActive || d.IssuerMSP != itb ||
		d.AttestationDigest != hex.EncodeToString(sum[:]) || d.IssuedAt != "2026-12-01T10:00:00Z" || d.IssuedTxID == "" {
		t.Fatalf("unexpected record: %+v", d)
	}
	read, err := e.c.ReadDiploma(e.ctx(itb, "reader"), itb, "diploma-001")
	if err != nil || *read != *d {
		t.Fatalf("read: %+v, %v", read, err)
	}
	for _, tc := range []struct {
		candidate string
		match     bool
	}{{hash, true}, {digestOf("b"), false}} {
		v, err := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "diploma-001", tc.candidate)
		if err != nil || !v.Found || v.DocumentMatch != tc.match || v.Status != StatusActive || v.Version != 1 {
			t.Fatalf("verify = %+v, %v", v, err)
		}
	}
	// Duplicate ID.
	raw2 := e.attest(att{id: "diploma-001", hash: digestOf("c"), nim: "NIM-2"})
	_, err = e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw2), "diploma-001", digestOf("c"))
	wantCode(t, err, CodeExists)
	after, _ := e.c.ReadDiploma(e.ctx(itb, "reader"), itb, "diploma-001")
	if after.DocumentHash != hash {
		t.Fatal("duplicate issuance changed the record")
	}
}

func TestIssueEmitsEventAndSetsStateBasedEndorsement(t *testing.T) {
	e := newEnv(t)
	raw := e.attest(att{id: "d1", hash: digestOf("a")})
	ctx := e.withAttestation(itb, RoleRegistrar, raw)
	if _, err := e.c.IssueDiploma(ctx, "d1", digestOf("a")); err != nil {
		t.Fatal(err)
	}
	evs := events(ctx)
	if len(evs) != 1 || evs[0].name != "DiplomaIssued" || string(evs[0].payload) != `{"issuerMSP":"ITBMSP","diplomaId":"d1","version":1}` {
		t.Fatalf("events: %+v", evs)
	}
	key, _ := diplomaKey(ctx, itb, "d1")
	ep, err := statebased.NewStateEP(e.led.sbe[key])
	if err != nil {
		t.Fatalf("no state-based policy on the diploma key: %v", err)
	}
	orgs := ep.ListOrgs()
	if len(orgs) != 2 || !((orgs[0] == itb && orgs[1] == RegulatorMSP) || (orgs[1] == itb && orgs[0] == RegulatorMSP)) {
		t.Fatalf("policy orgs %v, want ITBMSP and RegulatorMSP", orgs)
	}
	// Revoke and replace must not rewrite the policy.
	e.issue("d2", digestOf("b"), "NIM-2")
	if _, err := e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d1", "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	if e.led.sbeSets[key] != 1 {
		t.Fatalf("policy set %d times", e.led.sbeSets[key])
	}
}

func TestIssueRoleAndArgumentRejections(t *testing.T) {
	for _, tc := range []struct {
		name, msp, role, id, hash, code string
	}{
		{"unregistered organization", "OtherMSP", RoleRegistrar, "d1", digestOf("a"), CodeIssuerUnknown},
		{"wrong role", itb, "verifier", "d1", digestOf("a"), CodeUnauthorized},
		{"issuerAdmin cannot issue", itb, RoleIssuerAdmin, "d1", digestOf("a"), CodeUnauthorized},
		{"regulator cannot issue", RegulatorMSP, RoleRegistrar, "d1", digestOf("a"), CodeIssuerUnknown},
		{"missing role", itb, "", "d1", digestOf("a"), CodeUnauthorized},
		{"invalid hash", itb, RoleRegistrar, "d1", "not-a-hash", CodeBadArgument},
		{"uppercase hash", itb, RoleRegistrar, "d1", digestOf("A"), CodeBadArgument},
		{"invalid ID", itb, RoleRegistrar, "../d1", digestOf("a"), CodeBadArgument},
		{"empty ID", itb, RoleRegistrar, "", digestOf("a"), CodeBadArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			raw := e.attest(att{id: "d1", hash: digestOf("a")})
			before := e.snapshot()
			_, err := e.c.IssueDiploma(e.withAttestation(tc.msp, tc.role, raw), tc.id, tc.hash)
			wantCode(t, err, tc.code)
			if !sameState(before, e.snapshot()) {
				t.Fatal("rejected issuance wrote state")
			}
		})
	}
}

func TestDisabledIssuerCannotIssueOrReplaceButCanRevoke(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	e.issue("d2", digestOf("b"), "NIM-2")
	if _, err := e.c.SetIssuerEnabled(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, false); err != nil {
		t.Fatal(err)
	}
	raw := e.attest(att{id: "d3", hash: digestOf("c"), nim: "NIM-3"})
	_, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d3", digestOf("c"))
	wantCode(t, err, CodeIssuerDisabled)
	_, err = e.replace("d1", "d1b", digestOf("d"), "NIM-1")
	wantCode(t, err, CodeIssuerDisabled)
	if _, err := e.c.RevokeDiploma(e.ctx(itb, RoleIssuerAdmin), "d2", "ADMIN_ERROR"); err != nil {
		t.Fatalf("disabled issuer must still revoke: %v", err)
	}
	// Existing records still read and verify, with the issuer flag reported.
	v, err := e.c.VerifyDiploma(e.ctx(itb, "reader"), itb, "d1", digestOf("a"))
	if err != nil || !v.Found || v.Status != StatusActive || !v.IssuerRegistered || v.IssuerEnabled {
		t.Fatalf("verify: %+v, %v", v, err)
	}
}

func TestIssuersAreIsolated(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	// The same ID is free at another issuer, and a record is invisible there.
	raw := e.attest(att{msp: univB, id: "d1", hash: digestOf("b")})
	if _, err := e.c.IssueDiploma(e.withAttestation(univB, RoleRegistrar, raw), "d1", digestOf("b")); err != nil {
		t.Fatal(err)
	}
	a, _ := e.c.ReadDiploma(e.ctx(itb, "reader"), itb, "d1")
	b, _ := e.c.ReadDiploma(e.ctx(itb, "reader"), univB, "d1")
	if a.DocumentHash == b.DocumentHash || a.IssuerMSP != itb || b.IssuerMSP != univB {
		t.Fatalf("records mixed up: %+v %+v", a, b)
	}
	// NIM-1 holds ACTIVE diplomas at both issuers (the two issuances above and
	// in e.issue): holder slots are per issuer. A second one at UnivB is refused.
	raw = e.attest(att{msp: univB, id: "d9", hash: digestOf("e"), nim: "NIM-1"})
	_, err := e.c.IssueDiploma(e.withAttestation(univB, RoleRegistrar, raw), "d9", digestOf("e"))
	wantCode(t, err, CodeHolderHasActive)
}

func TestRegulatorPeerIsNeverAnIssuerIdentity(t *testing.T) {
	e := newEnv(t)
	raw := e.attest(att{id: "d1", hash: digestOf("a")})
	_, err := e.c.IssueDiploma(e.withAttestation(RegulatorMSP, RoleRegistrar, raw), "d1", digestOf("a"))
	wantCode(t, err, CodeIssuerUnknown)
}

// Freshness is judged against the transaction timestamp, not the wall clock: an
// attestation made in the year 2031 verifies when the transaction says it is
// 2031, which also proves the contract does not call time.Now.
func TestFreshnessUsesTransactionTimestamp(t *testing.T) {
	e := newEnv(t)
	e.now = time.Date(2031, 5, 1, 8, 0, 0, 0, time.UTC)
	e.issue("d1", digestOf("a"), "NIM-1")
}

func TestContractSourceHasNoNondeterminism(t *testing.T) {
	files, err := readNonTestSources()
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range files {
		for _, banned := range []string{"time.Now(", "math/rand", "crypto/rand", "net/http", "os.Getenv", "os.ReadFile"} {
			if strings.Contains(src, banned) {
				t.Errorf("%s uses %s", name, banned)
			}
		}
	}
}
