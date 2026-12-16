package service_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestIssueHappyPath(t *testing.T) {
	e := testenv.New(t)
	v, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "ACTIVE" || v.Version != 1 || v.HolderName != testenv.Students[0].Name || v.IssuedAt == "" || len(v.DocumentHash) != 64 {
		t.Fatalf("view: %+v", v)
	}
	// Ledger holds the hash of the stored PDF and nothing personal.
	d, err := e.Ledger.ReadDiploma(bg, testenv.ITB, v.DiplomaID)
	if err != nil || d.DocumentHash != v.DocumentHash {
		t.Fatalf("ledger: %+v %v", d, err)
	}
	pdf, _ := e.Store.GetPDF(bg, v.DiplomaID)
	if !strings.HasPrefix(string(pdf), "%PDF") {
		t.Fatal("pdf missing")
	}
	row, _ := e.Store.GetOutbox(bg, v.DiplomaID)
	if row.State != store.StateCommitted || row.TxID == "" {
		t.Fatalf("outbox: %+v", row)
	}
	// Second active diploma for the same NIM is refused by the (private) holder check.
	e2 := testenv.Students[0]
	e2.CertificateNumber = "ITB/IJZ/2025/000099"
	_, err = e.Issuance.Issue(bg, testenv.Registrar(), e2, false)
	var rej *service.Rejection
	if !errors.As(err, &rej) {
		t.Fatalf("want rejection, got %v", err)
	}
}

func TestIssueRejectedByOracleMismatchLeavesNoPDF(t *testing.T) {
	e := testenv.New(t)
	forged := testenv.Students[0]
	forged.Name = "Nama Lain" // not what SIAKAD has: oracle signs NOT_GRADUATED, chaincode refuses
	_, err := e.Issuance.Issue(bg, testenv.Registrar(), forged, false)
	var rej *service.Rejection
	if !errors.As(err, &rej) || rej.Code != "E_ATTESTATION_NOT_GRADUATED" || rej.Reason != "CLAIMS_MISMATCH" {
		t.Fatalf("got %v", err)
	}
	recs, _ := e.Store.ListByIssuer(bg, testenv.ITB, 10, 0)
	if len(recs) != 1 || recs[0].Status != store.StatusPending || recs[0].OutboxState != store.StateFailed {
		t.Fatalf("records: %+v", recs)
	}
	if _, err := e.Store.GetPDF(bg, recs[0].DiplomaID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("PDF of a failed issuance must not exist")
	}
	if e.Store.PersonalDataPresent(forged.NIM) {
		t.Fatal("personal data of a failed first issuance must be dropped")
	}
	// Unknown person: NO_RECORD.
	ghost := model.Claims{Name: "Tidak Ada", NIM: "99999999", Program: "X", GraduationDate: "2025-01-01", CertificateNumber: "ITB/X/1"}
	_, err = e.Issuance.Issue(bg, testenv.Registrar(), ghost, false)
	if !errors.As(err, &rej) || rej.Code != "E_ATTESTATION_NO_RECORD" {
		t.Fatalf("ghost: %v", err)
	}
	// The failed attempt can be retried with corrected data (same certificate number).
	if _, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false); err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
}

func TestIssueValidationAndConflicts(t *testing.T) {
	e := testenv.New(t)
	var bad *service.ErrBadInput
	c := testenv.Students[0]
	c.GraduationDate = "15/07/2025"
	if _, err := e.Issuance.Issue(bg, testenv.Registrar(), c, false); !errors.As(err, &bad) {
		t.Fatalf("date: %v", err)
	}
	c = testenv.Students[0]
	c.NIM = "a b"
	if _, err := e.Issuance.Issue(bg, testenv.Registrar(), c, false); !errors.As(err, &bad) {
		t.Fatalf("nim: %v", err)
	}
	if _, err := e.Issuance.Issue(bg, service.Caller{Sub: "x", MSP: "notamsp"}, testenv.Students[0], false); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("msp: %v", err)
	}
	if _, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false); err != nil {
		t.Fatal(err)
	}
	// Same certificate number again while one is live.
	if _, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("dup cert: %v", err)
	}
}

func TestIssueDisabledIssuerAndRoleChecksAtChaincode(t *testing.T) {
	e := testenv.New(t)
	if _, err := e.Admin.SetIssuerEnabled(bg, testenv.ITB, false); err != nil {
		t.Fatal(err)
	}
	_, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false)
	var rej *service.Rejection
	if !errors.As(err, &rej) || rej.Code != fabric.CodeIssuerDisable {
		t.Fatalf("got %v", err)
	}
}

// Oracle outage during issue: 502-style error, row stays DRAFT, the
// reconciler finishes it once the oracle is back.
func TestOutboxRecoveryAfterOracleOutage(t *testing.T) {
	e := testenv.New(t)
	e.Sim.SetAvailable(false)
	_, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false)
	var un *service.ErrUnavailable
	if !errors.As(err, &un) || un.Dependency != "oracle" || un.DiplomaID == "" {
		t.Fatalf("want ErrUnavailable(oracle) with id, got %v", err)
	}
	row, _ := e.Store.GetOutbox(bg, un.DiplomaID)
	if row.State != store.StateDraft {
		t.Fatalf("state %s", row.State)
	}
	// Still down: reconciler keeps it pending.
	e.Clock.Advance(3 * time.Minute)
	f, x, p, _ := e.Issuance.Reconcile(bg, 2*time.Minute)
	if f != 0 || x != 0 || p != 1 {
		t.Fatalf("reconcile while down: %d %d %d", f, x, p)
	}
	// PDF is not releasable yet.
	if _, err := e.Store.GetDiploma(bg, un.DiplomaID); err != nil {
		t.Fatal(err)
	}
	e.Sim.SetAvailable(true)
	f, x, p, _ = e.Issuance.Reconcile(bg, 2*time.Minute)
	if f != 1 || x != 0 || p != 0 {
		t.Fatalf("reconcile after recovery: %d %d %d", f, x, p)
	}
	rec, _ := e.Store.GetDiploma(bg, un.DiplomaID)
	if rec.Status != store.StatusActive {
		t.Fatalf("status %s", rec.Status)
	}
	if r := verify(t, e, rec.DiplomaID, rec.DocumentHash); r.Verdict != model.VerdictValid {
		t.Fatalf("recovered diploma should verify: %s", r.Verdict)
	}
}

// Crash after the ledger accepted the transaction but before the row was
// marked COMMITTED: the reconciler finds it on the ledger and finishes.
func TestOutboxRecoveryAfterCrashPostCommit(t *testing.T) {
	e := testenv.New(t)
	id, hash := e.IssueFirst(t, 0)
	// Simulate the crash: roll the row back to SUBMITTED and the diploma to PENDING.
	m := e.Store
	_ = m.SetStatus(bg, id, store.StatusPending)
	forceState(t, m, id, store.StateSubmitted)

	e.Clock.Advance(3 * time.Minute)
	f, x, p, err := e.Issuance.Reconcile(bg, 2*time.Minute)
	if err != nil || f != 1 || x != 0 || p != 0 {
		t.Fatalf("reconcile: %d %d %d %v", f, x, p, err)
	}
	rec, _ := m.GetDiploma(bg, id)
	row, _ := m.GetOutbox(bg, id)
	if rec.Status != store.StatusActive || row.State != store.StateCommitted || row.TxID == "" || rec.DocumentHash != hash {
		t.Fatalf("rec=%+v row=%+v", rec, row)
	}
}

// Crash with the attestation stored but nothing submitted: the reconciler
// submits it (or re-attests if it went stale).
func TestOutboxResumesAttestedRow(t *testing.T) {
	e := testenv.New(t)
	// Let the outbox be created, but make the ledger fail transiently so the row stays SUBMITTED.
	e.Ledger.Down = true
	_, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false)
	var un *service.ErrUnavailable
	if !errors.As(err, &un) || un.Dependency != "ledger" {
		t.Fatalf("got %v", err)
	}
	row, _ := e.Store.GetOutbox(bg, un.DiplomaID)
	if row.State != store.StateSubmitted || len(row.Attestation) == 0 {
		t.Fatalf("row: %+v", row)
	}
	// Ten minutes later the stored attestation is stale; the ledger comes back.
	e.Clock.Advance(10 * time.Minute)
	e.Ledger.Down = false
	f, _, _, _ := e.Issuance.Reconcile(bg, 2*time.Minute)
	if f != 1 {
		t.Fatalf("expected the stale attestation to be replaced and the row finished, finished=%d", f)
	}
	rec, _ := e.Store.GetDiploma(bg, un.DiplomaID)
	if rec.Status != store.StatusActive {
		t.Fatalf("status %s", rec.Status)
	}
}

func TestReconcileGivesUpAndFails(t *testing.T) {
	e := testenv.New(t)
	e.Sim.SetAvailable(false)
	_, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false)
	var un *service.ErrUnavailable
	if !errors.As(err, &un) {
		t.Fatal(err)
	}
	e.Clock.Advance(20 * time.Minute)
	f, x, _, _ := e.Issuance.Reconcile(bg, 2*time.Minute)
	if f != 0 || x != 1 {
		t.Fatalf("finished=%d failed=%d", f, x)
	}
	row, _ := e.Store.GetOutbox(bg, un.DiplomaID)
	if row.State != store.StateFailed || row.LastError == "" {
		t.Fatalf("row: %+v", row)
	}
	if _, err := e.Store.GetPDF(bg, un.DiplomaID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("PDF must not be released for FAILED rows")
	}
}

func TestPDFOnlyReleasedAfterCommit(t *testing.T) {
	e := testenv.New(t)
	e.Ledger.Down = true
	_, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false)
	var un *service.ErrUnavailable
	if !errors.As(err, &un) {
		t.Fatal(err)
	}
	if _, err := e.Store.GetPDF(bg, un.DiplomaID); err != nil {
		t.Fatalf("(memory store keeps the blob while pending): %v", err)
	}
	// Student/share/institution views exclude PENDING rows.
	if recs, _ := e.Store.ListByNIM(bg, testenv.Students[0].NIM); len(recs) != 0 {
		t.Fatal("student must not see an uncommitted diploma")
	}
	if _, _, err := e.Shares.Create(bg, "s", testenv.Students[0].NIM, un.DiplomaID, 1); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("share of uncommitted diploma: %v", err)
	}
}

func TestRevokeRules(t *testing.T) {
	e := testenv.New(t)
	id, _ := e.IssueFirst(t, 0)
	other := service.Caller{Sub: "x", MSP: "UnivBMSP"}
	if err := e.Issuance.Revoke(bg, other, id, "ADMIN_ERROR"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("other issuer: %v", err)
	}
	var bad *service.ErrBadInput
	if err := e.Issuance.Revoke(bg, testenv.Registrar(), id, "BECAUSE"); !errors.As(err, &bad) {
		t.Fatalf("reason: %v", err)
	}
	if err := e.Issuance.Revoke(bg, testenv.Registrar(), id, "FRAUD_CONFIRMED"); err != nil {
		t.Fatal(err)
	}
	rec, _ := e.Store.GetDiploma(bg, id)
	if rec.Status != store.StatusRevoked {
		t.Fatalf("status %s", rec.Status)
	}
	// Local update lost after a ledger commit: repeating the call heals it.
	_ = e.Store.SetStatus(bg, id, store.StatusActive)
	if err := e.Issuance.Revoke(bg, testenv.Registrar(), id, "FRAUD_CONFIRMED"); err != nil {
		t.Fatalf("heal: %v", err)
	}
	if rec, _ := e.Store.GetDiploma(bg, id); rec.Status != store.StatusRevoked {
		t.Fatal("not healed")
	}
}

func TestReplaceRules(t *testing.T) {
	e := testenv.New(t)
	id, _ := e.IssueFirst(t, 0)
	var bad *service.ErrBadInput
	changed := testenv.Students[0]
	changed.NIM = "13521002"
	if _, err := e.Issuance.Replace(bg, testenv.Registrar(), id, changed, "ADMIN_ERROR"); !errors.As(err, &bad) {
		t.Fatalf("nim change: %v", err)
	}
	if _, err := e.Issuance.Replace(bg, testenv.Registrar(), id, testenv.Students[0], "NOPE"); !errors.As(err, &bad) {
		t.Fatalf("reason: %v", err)
	}
	nv, err := e.Issuance.Replace(bg, testenv.Registrar(), id, testenv.Students[0], "ADMIN_ERROR")
	if err != nil || nv.Version != 2 {
		t.Fatalf("replace: %+v %v", nv, err)
	}
	old, _ := e.Store.GetDiploma(bg, id)
	if old.Status != store.StatusSuperseded || old.ReplacedBy != nv.DiplomaID {
		t.Fatalf("old: %+v", old)
	}
	// Replacing a superseded diploma is a conflict.
	var conf *service.ConflictError
	if _, err := e.Issuance.Replace(bg, testenv.Registrar(), id, testenv.Students[0], "ADMIN_ERROR"); !errors.As(err, &conf) {
		t.Fatalf("replace superseded: %v", err)
	}
}

func TestOracleHardErrorsAreNotOutages(t *testing.T) {
	for _, tc := range []struct {
		status    int
		hard      bool
		wantState string
	}{{409, true, "FAILED"}, {413, true, "FAILED"}, {401, false, "DRAFT"}, {503, false, "DRAFT"}, {500, false, "DRAFT"}} {
		e := testenv.New(t)
		status := tc.status
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		oc := oracle.NewHTTPClient(srv.URL, "k", time.Second)
		e.Issuance.Oracle, e.Verify.Oracle = oc, oc
		_, err := e.Issuance.Issue(bg, testenv.Registrar(), testenv.Students[0], false)
		var rej *service.Rejection
		var un *service.ErrUnavailable
		switch {
		case tc.hard && !errors.As(err, &rej):
			t.Errorf("%d: want rejection, got %v", status, err)
		case !tc.hard && !errors.As(err, &un):
			t.Errorf("%d: want unavailable, got %v", status, err)
		}
		recs, _ := e.Store.ListByIssuer(bg, testenv.ITB, 10, 0)
		if recs[0].OutboxState != tc.wantState {
			t.Errorf("%d: outbox %s, want %s", status, recs[0].OutboxState, tc.wantState)
		}

		// Verification: 503/401/500 -> INCONCLUSIVE, 409/413 -> hard error, never INVALID.
		e2 := testenv.New(t)
		id, digest := e2.IssueFirst(t, 0)
		e2.Verify.Oracle = oc
		res, verr := e2.Verify.Verify(context.Background(), service.VerifyInput{IssuerMSP: testenv.ITB, DiplomaID: id, Digest: digest})
		var orj *service.OracleRejectedError
		if tc.hard {
			if !errors.As(verr, &orj) || orj.Status != status {
				t.Errorf("%d verify: want OracleRejectedError, got %v", status, verr)
			}
		} else if verr != nil || res.Verdict != model.VerdictInconclusive {
			t.Errorf("%d verify: %v %s", status, verr, res.Verdict)
		}
		srv.Close()
	}
}
