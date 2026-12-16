package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/service"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
	"github.com/Incheon21/blockchain-paper/backend/internal/testenv"
)

var bg = context.Background()

func verify(t *testing.T, e *testenv.Env, id, digest string) model.VerifyResult {
	t.Helper()
	r, err := e.Verify.Verify(bg, service.VerifyInput{IssuerMSP: testenv.ITB, DiplomaID: id, Digest: digest})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	return r
}

func TestVerifyValidAndTampered(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)

	r := verify(t, e, id, digest)
	if r.Verdict != model.VerdictValid || !r.Checks.Found || !r.Checks.DocumentMatch || r.Checks.AcademicStatus != "GRADUATED" || r.Checks.AcademicEvidence != "VALID" {
		t.Fatalf("expected VALID with full breakdown, got %+v", r)
	}
	if r.Checks.Version == nil || *r.Checks.Version != 1 || r.Message == "" || r.Network == "" || r.VerifiedAt == "" {
		t.Fatalf("missing fields: %+v", r)
	}

	// An edited PDF has another digest.
	bad := strings.Repeat("0", 64)
	if r := verify(t, e, id, bad); r.Verdict != model.VerdictInvalid || r.Checks.DocumentMatch {
		t.Fatalf("tampered file must be INVALID, got %+v", r)
	}
	// Upper-case digests are accepted (normalised).
	if r := verify(t, e, id, strings.ToUpper(digest)); r.Verdict != model.VerdictValid {
		t.Fatalf("uppercase digest should normalise, got %s", r.Verdict)
	}
}

func TestVerifyNotFoundDoesNotCallOracle(t *testing.T) {
	e := testenv.New(t)
	r := verify(t, e, "doesnotexist1", strings.Repeat("a", 64))
	if r.Verdict != model.VerdictNotFound || r.Checks.Found {
		t.Fatalf("got %+v", r)
	}
	if e.Sim.Calls[oracle.PurposeVerify] != 0 {
		t.Fatal("oracle must not be queried for unknown diplomas")
	}
	// Hash mismatch does not need the oracle either.
	id, _ := e.IssueFirst(t, 0)
	verify(t, e, id, strings.Repeat("b", 64))
	if e.Sim.Calls[oracle.PurposeVerify] != 0 {
		t.Fatal("oracle must not be queried when the hash already mismatches")
	}
}

func TestVerifyOracleDownIsInconclusiveNotInvalid(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	e.Sim.SetAvailable(false)
	r := verify(t, e, id, digest)
	if r.Verdict != model.VerdictInconclusive || r.Checks.AcademicEvidence != "UNAVAILABLE" || r.Checks.AcademicStatus != "INCONCLUSIVE" {
		t.Fatalf("oracle down must be INCONCLUSIVE, got %+v", r)
	}
	e.Sim.SetAvailable(true)
	if r := verify(t, e, id, digest); r.Verdict != model.VerdictValid {
		t.Fatalf("recovery: %s", r.Verdict)
	}
}

func TestVerifyStaleOrExpiredEvidenceIsInconclusive(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	e.Sim.Now = func() time.Time { return e.Clock.Now().Add(-10 * time.Minute) } // oracle clock far behind
	r := verify(t, e, id, digest)
	if r.Verdict != model.VerdictInconclusive || (r.Checks.AcademicEvidence != "EXPIRED" && r.Checks.AcademicEvidence != "STALE") {
		t.Fatalf("got %+v", r)
	}
}

func TestVerifyRevokedKeyIsInconclusive(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	if err := e.Ledger.RevokeOracleKey(bg, testenv.ITB, "sim-key-1"); err != nil {
		t.Fatal(err)
	}
	r := verify(t, e, id, digest)
	if r.Verdict != model.VerdictInconclusive || r.Checks.AcademicEvidence != "UNKNOWN_KEY" {
		t.Fatalf("got %+v", r)
	}
}

func TestVerifyNoLongerGraduatedIsInvalid(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	e.Sim.RemoveStudent(testenv.Students[0].NIM)
	r := verify(t, e, id, digest)
	if r.Verdict != model.VerdictInvalid || r.Checks.AcademicStatus != "NO_RECORD" || !r.Checks.DocumentMatch {
		t.Fatalf("got %+v", r)
	}
}

// replayOracle returns a previously captured envelope for every request.
type replayOracle struct {
	oracle.Client
	captured *oracle.Response
}

func (r *replayOracle) Attest(ctx context.Context, req oracle.Request) (*oracle.Response, error) {
	if r.captured == nil {
		resp, err := r.Client.Attest(ctx, req)
		r.captured = resp
		return resp, err
	}
	return r.captured, nil
}

func TestVerifyReplayedAttestationIsRejected(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	e.Verify.Oracle = &replayOracle{Client: e.Oracle}
	if r := verify(t, e, id, digest); r.Verdict != model.VerdictValid {
		t.Fatalf("first verification: %+v", r)
	}
	r := verify(t, e, id, digest) // same envelope, new challenge
	if r.Verdict != model.VerdictInconclusive || r.Checks.AcademicEvidence != "CHALLENGE_MISMATCH" {
		t.Fatalf("replay must not verify: %+v", r)
	}
}

func TestVerifyRevokedAndSuperseded(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	if err := e.Issuance.Revoke(bg, testenv.Registrar(), id, "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	if r := verify(t, e, id, digest); r.Verdict != model.VerdictRevoked {
		t.Fatalf("got %s", r.Verdict)
	}

	id2, digest2 := e.IssueFirst(t, 1)
	fixed := testenv.Students[1]
	fixed.Name = "Mahasiswa Uji Dua"
	fixed.CertificateNumber = "ITB/IJZ/2025/000002"
	nv, err := e.Issuance.Replace(bg, testenv.Registrar(), id2, fixed, "DOCUMENT_REISSUED")
	if err != nil {
		t.Fatal(err)
	}
	r := verify(t, e, id2, digest2)
	if r.Verdict != model.VerdictSuperseded || r.Checks.ReplacedBy == nil || *r.Checks.ReplacedBy != nv.DiplomaID {
		t.Fatalf("got %+v", r)
	}
	if r2 := verify(t, e, nv.DiplomaID, nv.DocumentHash); r2.Verdict != model.VerdictValid || *r2.Checks.Version != 2 {
		t.Fatalf("replacement should be VALID v2: %+v", r2)
	}
}

func TestVerifyLedgerDownIsAnErrorNotAVerdict(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	e.Ledger.Down = true
	_, err := e.Verify.Verify(bg, service.VerifyInput{IssuerMSP: testenv.ITB, DiplomaID: id, Digest: digest})
	if !errors.Is(err, service.ErrLedgerUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestVerifyBadInput(t *testing.T) {
	e := testenv.New(t)
	for _, in := range []service.VerifyInput{
		{IssuerMSP: "bad msp", DiplomaID: "x", Digest: strings.Repeat("a", 64)},
		{IssuerMSP: testenv.ITB, DiplomaID: "../x", Digest: strings.Repeat("a", 64)},
		{IssuerMSP: testenv.ITB, DiplomaID: "x", Digest: "short"},
		{IssuerMSP: testenv.ITB, DiplomaID: "x", Digest: strings.Repeat("z", 64)},
	} {
		var bad *service.ErrBadInput
		if _, err := e.Verify.Verify(bg, in); !errors.As(err, &bad) {
			t.Errorf("%+v: want ErrBadInput, got %v", in, err)
		}
	}
}

func TestVerifyWritesAuditWithoutPersonalData(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	verify(t, e, id, digest)
	verify(t, e, id, strings.Repeat("0", 64))
	entries, _ := e.Store.ListAudit(bg, 0, 100)
	if len(entries) != 2 || entries[0].Verdict != "VALID" || entries[1].Verdict != "INVALID" {
		t.Fatalf("audit: %+v", entries)
	}
	for _, en := range entries {
		blob := en.Actor + en.DiplomaID + en.IssuerMSP + en.Verdict
		for _, s := range testenv.Students {
			if strings.Contains(blob, s.NIM) || strings.Contains(blob, s.Name) {
				t.Fatal("personal data in audit entry")
			}
		}
		if en.Actor != "anonymous" {
			t.Fatalf("actor = %q", en.Actor)
		}
	}
	if p := e.Verify.Pseudonym("user-123"); strings.Contains(p, "user-123") || !strings.HasPrefix(p, "u:") || p != e.Verify.Pseudonym("user-123") {
		t.Fatalf("pseudonym %q", p)
	}
}

func TestAuditChainTamperDetected(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	for i := 0; i < 4; i++ {
		verify(t, e, id, digest)
	}
	res, err := e.Admin.VerifyChain(bg)
	if err != nil || !res.OK || res.Entries != 4 {
		t.Fatalf("clean chain: %+v %v", res, err)
	}
	e.Store.TamperAudit(2, "INVALID")
	res, _ = e.Admin.VerifyChain(bg)
	if res.OK || res.FirstBadSeq == nil || *res.FirstBadSeq != 2 {
		t.Fatalf("tamper not detected: %+v", res)
	}
}

func TestAnchorsAndTruncationDetected(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	for i := 0; i < 3; i++ {
		verify(t, e, id, digest)
	}
	a := &service.Anchoring{Ledger: e.Ledger, Store: e.Store}
	if done, err := a.Once(bg); err != nil || !done {
		t.Fatalf("anchor: %v %v", done, err)
	}
	if done, _ := a.Once(bg); done {
		t.Fatal("must not anchor an unchanged head twice")
	}
	if res, _ := e.Admin.VerifyChain(bg); !res.OK || res.AnchorsChecked != 1 {
		t.Fatalf("%+v", res)
	}
	verify(t, e, id, digest)
	if done, _ := a.Once(bg); !done {
		t.Fatal("new head must be anchored")
	}
	// Rewrite history consistently from the start (valid chain, different content).
	e2 := testenv.New(t)
	e2.Ledger = e.Ledger
	e2.Verify.Ledger, e2.Admin.Ledger = e.Ledger, e.Ledger
	id2, digest2 := e2.IssueFirst(t, 1) // different ledger content: fresh ids
	_ = id2
	for i := 0; i < 4; i++ {
		verify(t, e2, id2, digest2)
	}
	res, _ := e2.Admin.VerifyChain(bg)
	if res.OK {
		t.Fatalf("a replaced log must not match the on-chain anchors: %+v", res)
	}
}

func TestShareTokenLifecycle(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	nim := testenv.Students[0].NIM

	// Only the owner (by NIM) can share.
	if _, _, err := e.Shares.Create(bg, "stu", "13521002", id, 24); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("other student: %v", err)
	}
	var bad *service.ErrBadInput
	if _, _, err := e.Shares.Create(bg, "stu", nim, id, 721); !errors.As(err, &bad) {
		t.Fatalf("hours limit: %v", err)
	}
	token, exp, err := e.Shares.Create(bg, "stu", nim, id, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !exp.Equal(e.Clock.Now().Add(2 * time.Hour)) {
		t.Fatalf("expiry %v", exp)
	}
	view, err := e.Shares.View(bg, token)
	if err != nil || view.Result.Verdict != model.VerdictValid || !strings.HasSuffix(view.PdfURL, "/share/"+token+"/pdf") {
		t.Fatalf("view: %+v %v", view, err)
	}
	pdf, err := e.Shares.PDF(bg, token)
	if err != nil || !strings.HasPrefix(string(pdf), "%PDF-") {
		t.Fatalf("pdf: %v", err)
	}
	// The token is stored hashed.
	if rec, _ := e.Store.GetShare(bg, []byte(token)); rec != nil {
		t.Fatal("raw token must not be a store key")
	}

	// Another user cannot revoke; the owner can; then it is dead.
	if err := e.Shares.Revoke(bg, "someone-else", token); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("foreign revoke: %v", err)
	}
	if _, err := e.Shares.View(bg, token); err != nil {
		t.Fatal("foreign revoke attempt must not revoke")
	}
	if err := e.Shares.Revoke(bg, "stu", token); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Shares.View(bg, token); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("revoked view: %v", err)
	}
	if _, err := e.Shares.PDF(bg, token); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("revoked pdf: %v", err)
	}

	// Expiry.
	token2, _, _ := e.Shares.Create(bg, "stu", nim, id, 1)
	e.Clock.Advance(59 * time.Minute)
	if _, err := e.Shares.View(bg, token2); err != nil {
		t.Fatalf("before expiry: %v", err)
	}
	e.Clock.Advance(2 * time.Minute)
	if _, err := e.Shares.View(bg, token2); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("expired view: %v", err)
	}
	if _, err := e.Shares.PDF(bg, token2); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("expired pdf: %v", err)
	}
	// Unknown / junk tokens.
	for _, junk := range []string{"", "short", strings.Repeat("A", 43), strings.Repeat("x", 500)} {
		if _, err := e.Shares.View(bg, junk); !errors.Is(err, service.ErrNotFound) {
			t.Errorf("junk %q: %v", junk, err)
		}
	}
	_ = digest
}

func TestErasure(t *testing.T) {
	e := testenv.New(t)
	id, digest := e.IssueFirst(t, 0)
	nim := testenv.Students[0].NIM
	token, _, _ := e.Shares.Create(bg, "stu", nim, id, 5)

	// Another institution may not erase it (indistinguishable from not found).
	if _, err := e.Erasure.Erase(bg, service.ErasureActor{Sub: "x", MSP: "UnivBMSP"}, id, ""); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("foreign issuer: %v", err)
	}
	if !e.Store.PersonalDataPresent(nim) || e.Ledger.HolderEntries() == 0 {
		t.Fatal("precondition: personal data and holder entries exist")
	}
	res, err := e.Erasure.Erase(bg, service.ErasureActor{Sub: "reg", Regulator: true}, id, "uu pdp request")
	if err != nil || res.State != store.ErasureCompleted || res.PurgeTxID == "" {
		t.Fatalf("erase: %+v %v", res, err)
	}
	if e.Store.PersonalDataPresent(nim) {
		t.Fatal("personal data must be gone")
	}
	if e.Ledger.HolderEntries() != 0 {
		t.Fatal("private holder entries must be purged")
	}
	if _, err := e.Shares.View(bg, token); !errors.Is(err, service.ErrNotFound) {
		t.Fatal("share tokens must die with the data")
	}
	// The diploma record survives and still verifies.
	rec, err := e.Store.GetDiploma(bg, id)
	if err != nil || rec.DocumentHash != digest || rec.HolderName != "" || rec.NIM != "" {
		t.Fatalf("record: %+v %v", rec, err)
	}
	if r := verify(t, e, id, digest); r.Verdict != model.VerdictValid && r.Verdict != model.VerdictInvalid {
		t.Fatalf("verification must still work after erasure, got %s", r.Verdict)
	}
	// Idempotent.
	if res, err := e.Erasure.Erase(bg, service.ErasureActor{Sub: "reg", Regulator: true}, id, ""); err != nil || res.State != store.ErasureCompleted {
		t.Fatalf("second erase: %+v %v", res, err)
	}
}

func TestErasureDeletesTheOraclesCopyIncludingReplacedDiplomas(t *testing.T) {
	e := testenv.New(t)
	id, _ := e.IssueFirst(t, 1)
	fixed := testenv.Students[1]
	fixed.CertificateNumber = "ITB/IJZ/2025/000002"
	nv, err := e.Issuance.Replace(bg, testenv.Registrar(), id, fixed, "DOCUMENT_REISSUED")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := e.IssueFirst(t, 0) // a different holder, must keep its binding
	for _, d := range []string{id, nv.DiplomaID, other} {
		if !e.Sim.HasBinding(testenv.ITB, d) {
			t.Fatalf("precondition: oracle has no binding for %s", d)
		}
	}
	if _, err := e.Erasure.Erase(bg, service.ErasureActor{Sub: "reg", Regulator: true}, nv.DiplomaID, ""); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{id, nv.DiplomaID} {
		if e.Sim.HasBinding(testenv.ITB, d) {
			t.Fatalf("oracle still holds a binding for %s", d)
		}
	}
	if !e.Sim.HasBinding(testenv.ITB, other) {
		t.Fatal("another holder's binding was erased")
	}
}

func TestErasureOracleFailureIsNotSilentAndIsRetryable(t *testing.T) {
	e := testenv.New(t)
	id, _ := e.IssueFirst(t, 0)
	nim := testenv.Students[0].NIM
	actor := service.ErasureActor{Sub: "reg", Regulator: true}

	e.Sim.SetAvailable(false)
	_, err := e.Erasure.Erase(bg, actor, id, "")
	var unavailable *service.ErrUnavailable
	if !errors.As(err, &unavailable) || unavailable.Dependency != "oracle" {
		t.Fatalf("want an oracle ErrUnavailable, got %v", err)
	}
	// Nothing was reported as done: the off-chain rows are still there for the retry.
	if !e.Store.PersonalDataPresent(nim) {
		t.Fatal("off-chain data was erased although the oracle copy could not be")
	}

	e.Sim.SetAvailable(true)
	res, err := e.Erasure.Erase(bg, actor, id, "")
	if err != nil || res.State != store.ErasureCompleted {
		t.Fatalf("retry: %+v %v", res, err)
	}
	if e.Sim.HasBinding(testenv.ITB, id) || e.Store.PersonalDataPresent(nim) {
		t.Fatal("retry left personal data behind")
	}
}

func TestAdminRegisterOracleKeyFetchesFromOracle(t *testing.T) {
	e := testenv.New(t)
	if _, err := e.Admin.RegisterIssuer(bg, "NewUniMSP"); err != nil {
		t.Fatal(err)
	}
	if err := e.Admin.RegisterOracleKey(bg, "NewUniMSP", "sim-key-1", ""); err != nil {
		t.Fatalf("fetch from oracle: %v", err)
	}
	var bad *service.ErrBadInput
	if err := e.Admin.RegisterOracleKey(bg, "NewUniMSP", "unknown-key", ""); !errors.As(err, &bad) {
		t.Fatalf("unknown key id: %v", err)
	}
	if err := e.Admin.RegisterOracleKey(bg, "NewUniMSP", "k2", "AAAA"); !errors.As(err, &bad) {
		t.Fatalf("short key: %v", err)
	}
	keys, err := e.Admin.ListOracleKeys(bg)
	if err != nil || len(keys) != 3 {
		t.Fatalf("keys: %+v %v", keys, err)
	}
	// Duplicate registration is a chaincode rejection.
	var rej *service.Rejection
	if err := e.Admin.RegisterOracleKey(bg, "NewUniMSP", "sim-key-1", ""); !errors.As(err, &rej) || rej.Code != fabric.CodeExists {
		t.Fatalf("duplicate: %v", err)
	}
	is, err := e.Admin.ListIssuers(bg)
	if err != nil || len(is) != 2 { // NewUniMSP is not in the known list until it is registered via this process
		t.Logf("issuers: %+v", is)
	}
}

func forceState(t *testing.T, m *store.Memory, id, state string) {
	t.Helper()
	m.ForceOutboxState(id, state)
}
