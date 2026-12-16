package registry

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hyperledger/fabric-chaincode-go/v2/pkg/cid"
	"github.com/hyperledger/fabric-chaincode-go/v2/shim"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
	"github.com/hyperledger/fabric-contract-api-go/v2/metadata"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type memoryStub struct {
	shim.ChaincodeStubInterface
	state map[string][]byte
}

func (s *memoryStub) GetState(key string) ([]byte, error) { return s.state[key], nil }
func (s *memoryStub) PutState(key string, value []byte) error {
	s.state[key] = value
	return nil
}
func (s *memoryStub) CreateCompositeKey(kind string, attrs []string) (string, error) {
	return shim.CreateCompositeKey(kind, attrs)
}
func (s *memoryStub) GetTxID() string { return "tx-test" }
func (s *memoryStub) GetTxTimestamp() (*timestamppb.Timestamp, error) {
	return timestamppb.New(time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)), nil
}

type testIdentity struct {
	cid.ClientIdentity
	msp, role string
}

func (i *testIdentity) GetMSPID() (string, error) { return i.msp, nil }
func (i *testIdentity) AssertAttributeValue(name, value string) error {
	if name == "role" && i.role == value {
		return nil
	}
	return fmt.Errorf("attribute mismatch")
}

// testIssuer is the issuer organization used by tests. Production code has no
// built-in issuer; tests register it the same way a deployment would.
const testIssuer = "UniversityMSP"

// ledgerWithIssuer returns a context with testIssuer registered and enabled.
func ledgerWithIssuer(t *testing.T) *contractapi.TransactionContext {
	t.Helper()
	ctx := testContext(AuthorityMSP, RoleGovernanceAdmin)
	if _, err := new(SmartContract).RegisterIssuer(ctx, testIssuer); err != nil {
		t.Fatal(err)
	}
	return ctx
}

func testContext(msp, role string) *contractapi.TransactionContext {
	ctx := new(contractapi.TransactionContext)
	ctx.SetStub(&memoryStub{state: make(map[string][]byte)})
	ctx.SetClientIdentity(&testIdentity{msp: msp, role: role})
	return ctx
}

func TestContractCanBeRegistered(t *testing.T) {
	if _, err := contractapi.NewChaincode(&SmartContract{}); err != nil {
		t.Fatalf("register contract: %v", err)
	}
}

// Fabric validates transaction return values against its generated schema.
// Fields omitted from a newly issued diploma must not be required by that schema.
func TestDiplomaSchemaAllowsAbsentLifecycleFields(t *testing.T) {
	components := &metadata.ComponentMetadata{}
	if _, err := metadata.GetSchema(reflect.TypeOf(Diploma{}), components); err != nil {
		t.Fatal(err)
	}
	for _, required := range components.Schemas["Diploma"].Required {
		if required == "replaces" || required == "replacedBy" || required == "reasonCode" {
			t.Fatalf("unused lifecycle field %s must be optional", required)
		}
	}
}

func TestIssueReadVerify(t *testing.T) {
	ctx := as(ledgerWithIssuer(t), testIssuer, RoleRegistrar)
	contract := new(SmartContract)
	hash := strings.Repeat("a", 64)
	diploma, err := contract.IssueDiploma(ctx, "diploma-001", hash)
	if err != nil {
		t.Fatal(err)
	}
	if diploma.IssuerMSP != testIssuer || diploma.Status != StatusActive || diploma.IssuedTxID != "tx-test" || diploma.IssuedAt != "2026-11-03T00:00:00Z" {
		t.Fatalf("unexpected issuance metadata: %+v", diploma)
	}
	read, err := contract.ReadDiploma(ctx, testIssuer, "diploma-001")
	if err != nil || read == nil || *read != *diploma {
		t.Fatalf("read did not preserve issued record: %+v, %v", read, err)
	}
	for _, tc := range []struct {
		name, candidate string
		want            bool
	}{
		{"original file", hash, true},
		{"modified file", strings.Repeat("b", 64), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := contract.VerifyDiploma(ctx, testIssuer, "diploma-001", tc.candidate)
			if err != nil || !got.Found || got.DocumentMatch != tc.want || got.Status != StatusActive {
				t.Fatalf("verify = %+v, %v; want match=%v, ACTIVE", got, err, tc.want)
			}
		})
	}
	if _, err := contract.IssueDiploma(ctx, "diploma-001", strings.Repeat("c", 64)); err == nil {
		t.Fatal("duplicate issuance succeeded")
	}
	after, err := contract.ReadDiploma(ctx, testIssuer, "diploma-001")
	if err != nil || after.DocumentHash != hash {
		t.Fatal("duplicate issuance changed the original hash")
	}
}

func TestRejectUnauthorizedAndMalformedIssuance(t *testing.T) {
	for _, tc := range []struct{ name, msp, role, id, hash string }{
		{"unregistered organization", "OtherMSP", RoleRegistrar, "d1", strings.Repeat("a", 64)},
		{"wrong role", testIssuer, "verifier", "d1", strings.Repeat("a", 64)},
		{"missing role", testIssuer, "", "d1", strings.Repeat("a", 64)},
		{"invalid hash", testIssuer, RoleRegistrar, "d1", "not-a-hash"},
		{"invalid ID", testIssuer, RoleRegistrar, "../d1", strings.Repeat("a", 64)},
		{"empty ID", testIssuer, RoleRegistrar, "", strings.Repeat("a", 64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := ledgerWithIssuer(t)
			before := snapshot(base)
			if _, err := new(SmartContract).IssueDiploma(as(base, tc.msp, tc.role), tc.id, tc.hash); err == nil {
				t.Fatal("expected rejection")
			}
			if !sameState(before, snapshot(base)) {
				t.Fatal("rejected issuance wrote state")
			}
		})
	}
}

func TestVerificationErrors(t *testing.T) {
	ctx := as(ledgerWithIssuer(t), testIssuer, "verifier")
	contract := new(SmartContract)
	if _, err := contract.ReadDiploma(ctx, testIssuer, "missing"); err == nil {
		t.Fatal("unknown diploma should return an error")
	}
	for _, tc := range []struct{ name, issuer, id, hash string }{
		{"malformed hash", testIssuer, "missing", "invalid"},
		{"uppercase hash", testIssuer, "missing", strings.Repeat("A", 64)},
		{"malformed diploma ID", testIssuer, "../x", strings.Repeat("a", 64)},
		{"empty diploma ID", testIssuer, "", strings.Repeat("a", 64)},
		{"malformed issuer", "bad issuer", "d1", strings.Repeat("a", 64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := contract.VerifyDiploma(ctx, tc.issuer, tc.id, tc.hash); err == nil || got != nil {
				t.Fatalf("expected error, got %+v, %v", got, err)
			}
		})
	}
}
