package fabric_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/testenv"
)

var bg = context.Background()

func TestParseChaincodeError(t *testing.T) {
	cases := map[string]string{
		"transaction returned with failure: E_UNAUTHORIZED: role registrar required": "E_UNAUTHORIZED",
		"endorse error ... Message: E_ATTESTATION_CHALLENGE_REUSED challenge reused": "E_ATTESTATION_CHALLENGE_REUSED",
		"E_HOLDER_HAS_ACTIVE: x": "E_HOLDER_HAS_ACTIVE",
	}
	for msg, want := range cases {
		if e := fabric.ParseChaincodeError(msg); e == nil || e.Code != want {
			t.Errorf("%q -> %+v, want %s", msg, e, want)
		}
	}
	if fabric.ParseChaincodeError("rpc error: code = Unavailable desc = connection refused") != nil {
		t.Error("transport errors must not parse as chaincode errors")
	}
	if e := fabric.ParseChaincodeError("failure: E_NOT_FOUND: diploma not found"); e.Message != "diploma not found" {
		t.Errorf("message %q", e.Message)
	}
}

func TestMapErrorTransportIsUnavailable(t *testing.T) {
	if !fabric.IsUnavailable(fabric.MapError(context.DeadlineExceeded)) {
		t.Error("deadline must map to unavailable")
	}
	if !fabric.IsUnavailable(fabric.MapError(errors.New("dial tcp: connection refused"))) {
		t.Error("plain network error must map to unavailable")
	}
	if fabric.MapError(nil) != nil {
		t.Error("nil")
	}
}

func TestUserNames(t *testing.T) {
	for id, want := range map[fabric.Identity]string{
		{Role: fabric.RoleRegistrar, MSP: "ITBMSP"}:             "itb-registrar",
		{Role: fabric.RoleGovernanceAdmin, MSP: "RegulatorMSP"}: "regulator-governanceAdmin",
		{Role: fabric.RoleReader, MSP: "ITBMSP"}:                "itb-reader",
		{Role: fabric.RoleIssuerAdmin, MSP: "UnivBMSP"}:         "univb-issuerAdmin",
	} {
		if got := fabric.UserName(id); got != want {
			t.Errorf("%v: %s want %s", id, got, want)
		}
	}
}

// attest asks the simulated oracle for an ISSUE attestation.
func attest(t *testing.T, e *testenv.Env, claims int, id, digest, challenge string) []byte {
	t.Helper()
	c := testenv.Students[claims]
	resp, err := e.Sim.Attest(bg, oracle.Request{Purpose: "ISSUE", IssuerMSP: testenv.ITB, DiplomaID: id, DocumentDigest: digest, Challenge: challenge, Claims: &c})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Envelope
}

func ch(t *testing.T) string {
	c, err := attestation.NewChallenge()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func code(err error) string {
	if e, ok := fabric.AsError(err); ok {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return "NOT_A_CHAINCODE_ERROR:" + err.Error()
}

func TestMockIssueStateMachine(t *testing.T) {
	e := testenv.New(t)
	l := e.Ledger
	reg := fabric.Identity{Role: fabric.RoleRegistrar, MSP: testenv.ITB}
	adm := fabric.Identity{Role: fabric.RoleIssuerAdmin, MSP: testenv.ITB}
	digest := strings.Repeat("a", 64)
	c1 := ch(t)
	att := attest(t, e, 0, "dip00001", digest, c1)

	// Wrong role / unknown issuer / bad args.
	if got := code(func() error { _, err := l.SubmitIssue(bg, adm, "dip00001", digest, att); return err }()); got != "E_UNAUTHORIZED" {
		t.Errorf("admin issuing: %s", got)
	}
	if got := code(func() error {
		_, err := l.SubmitIssue(bg, fabric.Identity{Role: fabric.RoleRegistrar, MSP: "GhostMSP"}, "dip00001", digest, att)
		return err
	}()); got != "E_ISSUER_UNKNOWN" {
		t.Errorf("unknown issuer: %s", got)
	}
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "dip00001", "short", att); return err }()); got != "E_BAD_ARGUMENT" {
		t.Errorf("bad hash: %s", got)
	}
	// Binding: attestation for another diploma id or digest is rejected.
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "other-id", digest, att); return err }()); got != "E_ATTESTATION_BINDING_MISMATCH" {
		t.Errorf("binding: %s", got)
	}
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "dip00001", strings.Repeat("b", 64), att); return err }()); got != "E_ATTESTATION_BINDING_MISMATCH" {
		t.Errorf("digest binding: %s", got)
	}
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "dip00001", digest, nil); return err }()); !strings.HasPrefix(got, "E_ATTESTATION_") {
		t.Errorf("missing attestation: %s", got)
	}

	if _, err := l.SubmitIssue(bg, reg, "dip00001", digest, att); err != nil {
		t.Fatal(err)
	}
	// Duplicate id, replayed challenge on a new id, duplicate holder.
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "dip00001", digest, att); return err }()); got != "E_EXISTS" {
		t.Errorf("duplicate id: %s", got)
	}
	replay := attest(t, e, 1, "dip00002", digest, c1) // same challenge, other student
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "dip00002", digest, replay); return err }()); got != "E_ATTESTATION_CHALLENGE_REUSED" {
		t.Errorf("challenge replay: %s", got)
	}
	again := attest(t, e, 0, "dip00003", digest, ch(t))
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "dip00003", digest, again); return err }()); got != "E_HOLDER_HAS_ACTIVE" {
		t.Errorf("holder: %s", got)
	}

	// Revoke: role, reason, state, then holder slot is free again.
	if got := code(func() error { _, err := l.SubmitRevoke(bg, reg, "dip00001", "ADMIN_ERROR"); return err }()); got != "E_UNAUTHORIZED" {
		t.Errorf("registrar revoking: %s", got)
	}
	if got := code(func() error { _, err := l.SubmitRevoke(bg, adm, "dip00001", "WHIM"); return err }()); got != "E_BAD_ARGUMENT" {
		t.Errorf("reason: %s", got)
	}
	if got := code(func() error { _, err := l.SubmitRevoke(bg, adm, "nope", "ADMIN_ERROR"); return err }()); got != "E_NOT_FOUND" {
		t.Errorf("not found: %s", got)
	}
	if _, err := l.SubmitRevoke(bg, adm, "dip00001", "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	if got := code(func() error { _, err := l.SubmitRevoke(bg, adm, "dip00001", "ADMIN_ERROR"); return err }()); got != "E_INVALID_STATE" {
		t.Errorf("double revoke: %s", got)
	}
	if r, _ := l.VerifyDiploma(bg, testenv.ITB, "dip00001", digest); r.Status != "REVOKED" || !r.DocumentMatch {
		t.Errorf("verify after revoke: %+v", r)
	}
	again2 := attest(t, e, 0, "dip00004", digest, ch(t))
	if _, err := l.SubmitIssue(bg, reg, "dip00004", digest, again2); err != nil {
		t.Errorf("holder slot should be free after revoke: %v", err)
	}
	if h, _ := l.GetHistory(bg, testenv.ITB, "dip00001"); len(h) != 2 {
		t.Errorf("history: %+v", h)
	}
}

func TestMockAttestationTimeAndKeys(t *testing.T) {
	e := testenv.New(t)
	l := e.Ledger
	reg := fabric.Identity{Role: fabric.RoleRegistrar, MSP: testenv.ITB}
	digest := strings.Repeat("c", 64)

	att := attest(t, e, 0, "tt000001", digest, ch(t))
	e.Clock.Advance(3 * time.Minute) // past the oracle's 2 minute validity
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "tt000001", digest, att); return err }()); got != "E_ATTESTATION_EXPIRED" {
		t.Errorf("expired: %s", got)
	}

	att = attest(t, e, 0, "tt000002", digest, ch(t))
	if err := l.RevokeOracleKey(bg, testenv.ITB, "sim-key-1"); err != nil {
		t.Fatal(err)
	}
	if got := code(func() error { _, err := l.SubmitIssue(bg, reg, "tt000002", digest, att); return err }()); got != "E_ATTESTATION_UNKNOWN_KEY" {
		t.Errorf("revoked key: %s", got)
	}
	// Untrusted key never verifies.
	if got := code(l.RegisterOracleKey(bg, testenv.ITB, "k-bad", "AAAA")); got != "E_BAD_ARGUMENT" {
		t.Errorf("short key: %s", got)
	}
	if got := code(l.RegisterOracleKey(bg, "GhostMSP", "k1", e.Sim.PublicKey())); got != "E_ISSUER_UNKNOWN" {
		t.Errorf("unknown issuer: %s", got)
	}
	if got := code(l.RegisterOracleKey(bg, testenv.ITB, "sim-key-1", e.Sim.PublicKey())); got != "E_EXISTS" {
		t.Errorf("dup key: %s", got)
	}
	// An attestation with the NOT_GRADUATED status is refused.
	e2 := testenv.New(t)
	forged := testenv.Students[0]
	forged.Name = "Palsu"
	resp, _ := e2.Sim.Attest(bg, oracle.Request{Purpose: "ISSUE", IssuerMSP: testenv.ITB, DiplomaID: "ng000001", DocumentDigest: digest, Challenge: ch(t), Claims: &forged})
	if got := code(func() error { _, err := e2.Ledger.SubmitIssue(bg, reg, "ng000001", digest, resp.Envelope); return err }()); got != "E_ATTESTATION_NOT_GRADUATED" {
		t.Errorf("not graduated: %s", got)
	}
	// A VERIFY attestation cannot issue.
	vresp, _ := e2.Sim.Attest(bg, oracle.Request{Purpose: "VERIFY", IssuerMSP: testenv.ITB, DiplomaID: "ng000002", DocumentDigest: digest, Challenge: ch(t)})
	if got := code(func() error { _, err := e2.Ledger.SubmitIssue(bg, reg, "ng000002", digest, vresp.Envelope); return err }()); got != "E_ATTESTATION_PURPOSE_MISMATCH" {
		t.Errorf("purpose: %s", got)
	}
}

func TestMockReplaceAndPurge(t *testing.T) {
	e := testenv.New(t)
	l := e.Ledger
	reg := fabric.Identity{Role: fabric.RoleRegistrar, MSP: testenv.ITB}
	adm := fabric.Identity{Role: fabric.RoleIssuerAdmin, MSP: testenv.ITB}
	d1, d2 := strings.Repeat("1", 64), strings.Repeat("2", 64)
	if _, err := l.SubmitIssue(bg, reg, "old00001", d1, attest(t, e, 0, "old00001", d1, ch(t))); err != nil {
		t.Fatal(err)
	}
	// Replacement for a different holder is refused.
	other := attest(t, e, 1, "new00001", d2, ch(t))
	if got := code(func() error {
		_, err := l.SubmitReplace(bg, adm, "old00001", "new00001", d2, "ADMIN_ERROR", other)
		return err
	}()); got != "E_ATTESTATION_HOLDER_MISMATCH" {
		t.Errorf("other holder: %s", got)
	}
	if _, err := l.SubmitReplace(bg, adm, "old00001", "new00001", d2, "ADMIN_ERROR", attest(t, e, 0, "new00001", d2, ch(t))); err != nil {
		t.Fatal(err)
	}
	r, _ := l.VerifyDiploma(bg, testenv.ITB, "old00001", d1)
	n, _ := l.ReadDiploma(bg, testenv.ITB, "new00001")
	if r.Status != "SUPERSEDED" || r.ReplacedBy != "new00001" || n.Version != 2 || n.Replaces != "old00001" {
		t.Errorf("old=%+v new=%+v", r, n)
	}
	if got := code(func() error {
		_, err := l.SubmitReplace(bg, adm, "old00001", "new00002", d2, "ADMIN_ERROR", attest(t, e, 0, "new00002", d2, ch(t)))
		return err
	}()); got != "E_INVALID_STATE" {
		t.Errorf("replace superseded: %s", got)
	}

	// PurgeHolder authorization and effect.
	if got := code(func() error { _, err := l.PurgeHolder(bg, reg, "new00001"); return err }()); got != "E_UNAUTHORIZED" {
		t.Errorf("registrar purge: %s", got)
	}
	if e.Ledger.HolderEntries() == 0 {
		t.Fatal("no holder entries")
	}
	if _, err := l.PurgeHolder(bg, fabric.Identity{Role: fabric.RoleGovernanceAdmin, MSP: fabric.RegulatorMSP}, "new00001"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ReadDiploma(bg, testenv.ITB, "new00001"); err != nil {
		t.Error("diploma record must survive a purge")
	}
	// Anchors.
	if _, err := l.AnchorAuditLog(bg, "zz", 1); code(err) != "E_BAD_ARGUMENT" {
		t.Errorf("anchor arg: %v", err)
	}
	if _, err := l.AnchorAuditLog(bg, strings.Repeat("e", 64), 3); err != nil {
		t.Fatal(err)
	}
	if a, _ := l.ReadAuditAnchors(bg); len(a) != 1 || a[0].Count != 3 {
		t.Errorf("anchors: %+v", a)
	}
	_ = fmt.Sprint()
}

func TestMockDown(t *testing.T) {
	e := testenv.New(t)
	e.Ledger.Down = true
	if _, err := e.Ledger.ReadDiploma(bg, testenv.ITB, "x"); !fabric.IsUnavailable(err) {
		t.Fatalf("%v", err)
	}
}
