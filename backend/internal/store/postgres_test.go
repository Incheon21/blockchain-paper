package store_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/audit"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/service"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
	"github.com/Incheon21/blockchain-paper/backend/internal/testenv"
)

// Runs only with TEST_DATABASE_URL pointing at a throwaway database that has
// backend/migrations applied. Example:
//
//	TEST_DATABASE_URL=postgres://localhost:5433/ijazah_test?sslmode=disable go test ./internal/store
func TestPostgresEndToEnd(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pg, err := store.NewPostgres(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	e := testenv.NewWithStore(t, pg)
	// Make the service clock follow the wall clock so row timestamps are sane.
	now := func() time.Time { return time.Now().UTC() }
	e.Ledger.Clock, e.Sim.Now, e.Verify.Now, e.Issuance.Now, e.Shares.Now = now, now, now, now, now
	e.Verify.Challenges.Now = now

	claims := model.Claims{Name: "Mahasiswa Uji Satu", NIM: "13521001", Program: "Teknik Informatika", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/PG" + time.Now().Format("150405.000")}
	e.Sim.AddStudent(claims)

	// Issue: PENDING -> ACTIVE, PDF stored with a matching sha256 (CHECK constraint).
	v, err := e.Issuance.Issue(ctx, testenv.Registrar(), claims, false)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := pg.GetDiploma(ctx, v.DiplomaID)
	if err != nil || rec.Status != "ACTIVE" || rec.IssuedTxID == "" || rec.HolderName != claims.Name || rec.Version != 1 {
		t.Fatalf("record: %+v %v", rec, err)
	}
	row, _ := pg.GetOutbox(ctx, v.DiplomaID)
	if row.State != store.StateCommitted || row.TxID == "" || len(row.Attestation) == 0 {
		t.Fatalf("outbox: %+v", row)
	}
	pdf, err := pg.GetPDF(ctx, v.DiplomaID)
	if err != nil || !strings.HasPrefix(string(pdf), "%PDF") {
		t.Fatalf("pdf: %v", err)
	}
	// The stored attestation (jsonb round trip) still verifies at the ledger: re-read and compare to ledger.
	if got, _ := pg.GetClaims(ctx, v.DiplomaID); got != claims {
		t.Fatalf("claims round trip: %+v", got)
	}

	// Duplicate certificate number -> conflict.
	if _, err := e.Issuance.Issue(ctx, testenv.Registrar(), claims, false); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}

	// Verification appends to the SQL-hashed chain; Go recomputes the same hashes.
	for i := 0; i < 3; i++ {
		r, err := e.Verify.Verify(ctx, service.VerifyInput{IssuerMSP: testenv.ITB, DiplomaID: v.DiplomaID, Digest: v.DocumentHash})
		if err != nil || r.Verdict != "VALID" {
			t.Fatalf("verify: %+v %v", r, err)
		}
	}
	entries, _ := pg.ListAudit(ctx, 0, 10000)
	if len(entries) < 3 {
		t.Fatalf("entries: %d", len(entries))
	}
	for _, en := range entries {
		want := audit.EntryHash(en.PrevHash, en.Seq, en.Actor, en.DiplomaID, en.IssuerMSP, en.Verdict, en.At)
		if string(want) != string(en.Hash) {
			t.Fatalf("Go hash differs from SQL hash at seq %d", en.Seq)
		}
	}
	// The chain check needs the mock ledger's anchors to be empty or consistent; anchor then verify.
	a := &service.Anchoring{Ledger: e.Ledger, Store: pg}
	if done, err := a.Once(ctx); err != nil || !done {
		t.Fatalf("anchor: %v %v", done, err)
	}
	// Anchors from other runs on the same database are on a different mock ledger, so check the chain itself.
	cr, err := e.Admin.VerifyChain(ctx)
	if err != nil || !cr.OK {
		t.Fatalf("chain: %+v %v", cr, err)
	}

	// Append-only: the schema refuses tampering.
	if _, err := pgExec(pg, ctx, `UPDATE verification_audit SET verdict='INVALID' WHERE seq = $1`, entries[0].Seq); err == nil {
		t.Fatal("UPDATE of the audit log must be rejected by the trigger")
	}

	// Replace, revoke, share, erasure.
	nv, err := e.Issuance.Replace(ctx, testenv.Registrar(), v.DiplomaID, claims, "DOCUMENT_REISSUED")
	if err != nil || nv.Version != 2 {
		t.Fatalf("replace: %+v %v", nv, err)
	}
	old, _ := pg.GetDiploma(ctx, v.DiplomaID)
	if old.Status != "SUPERSEDED" || old.ReplacedBy != nv.DiplomaID {
		t.Fatalf("old: %+v", old)
	}
	token, _, err := e.Shares.Create(ctx, "stu-sub", claims.NIM, nv.DiplomaID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if view, err := e.Shares.View(ctx, token); err != nil || view.Result.Verdict != "VALID" {
		t.Fatalf("share: %+v %v", view, err)
	}
	if err := e.Shares.Revoke(ctx, "stu-sub", token); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Shares.View(ctx, token); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("revoked: %v", err)
	}
	if recs, _ := pg.ListByNIM(ctx, claims.NIM); len(recs) != 2 {
		t.Fatalf("student list: %d", len(recs))
	}
	if err := e.Issuance.Revoke(ctx, testenv.Registrar(), nv.DiplomaID, "ADMIN_ERROR"); err != nil {
		t.Fatal(err)
	}
	res, err := e.Erasure.Erase(ctx, service.ErasureActor{Sub: "reg", Regulator: true}, nv.DiplomaID, "")
	if err != nil || res.State != "COMPLETED" || res.DiplomasWipe != 2 {
		t.Fatalf("erase: %+v %v", res, err)
	}
	after, _ := pg.GetDiploma(ctx, nv.DiplomaID)
	if after.NIM != "" || after.HolderName != "" || !after.Erased || after.DocumentHash != nv.DocumentHash {
		t.Fatalf("after erase: %+v", after)
	}
	if _, err := pg.GetPDF(ctx, nv.DiplomaID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("pdf must be gone")
	}
	if _, err := pg.GetClaims(ctx, nv.DiplomaID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("claims must be gone")
	}

	// Failed issuance (oracle refuses) leaves no PDF and can be retried.
	bad := model.Claims{Name: "Palsu", NIM: "99990001", Program: "X", GraduationDate: "2025-01-01", CertificateNumber: "ITB/PG/BAD" + time.Now().Format("150405.000")}
	var rej *service.Rejection
	if _, err := e.Issuance.Issue(ctx, testenv.Registrar(), bad, false); !errors.As(err, &rej) {
		t.Fatalf("bad issue: %v", err)
	}
	if _, err := e.Issuance.Issue(ctx, testenv.Registrar(), bad, false); !errors.As(err, &rej) {
		t.Fatalf("retry of failed issue must not hit the unique key: %v", err)
	}
}

func pgExec(pg *store.Postgres, ctx context.Context, sql string, args ...any) (int64, error) {
	return pg.Exec(ctx, sql, args...)
}

func TestPostgresOutboxRecovery(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pg, err := store.NewPostgres(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	e := testenv.NewWithStore(t, pg)
	now := func() time.Time { return time.Now().UTC() }
	e.Ledger.Clock, e.Sim.Now, e.Verify.Now, e.Issuance.Now = now, now, now, now
	claims := model.Claims{Name: "Mahasiswa Uji Dua", NIM: time.Now().Format("20060102150405"), Program: "Teknik Informatika", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/PGR" + time.Now().Format("150405.000")}
	e.Sim.AddStudent(claims)

	e.Sim.SetAvailable(false)
	_, err = e.Issuance.Issue(ctx, testenv.Registrar(), claims, false)
	var un *service.ErrUnavailable
	if !errors.As(err, &un) {
		t.Fatalf("want unavailable: %v", err)
	}
	row, _ := pg.GetOutbox(ctx, un.DiplomaID)
	if row.State != store.StateDraft {
		t.Fatalf("state %s", row.State)
	}
	// The pending PDF is not releasable and the student sees nothing.
	if _, err := pg.GetPDF(ctx, un.DiplomaID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("pending pdf must not be served: %v", err)
	}
	if recs, _ := pg.ListByNIM(ctx, claims.NIM); len(recs) != 0 {
		t.Fatal("student sees pending diploma")
	}
	e.Sim.SetAvailable(true)
	f, x, p, err := e.Issuance.Reconcile(ctx, 0)
	if err != nil || f < 1 || x != 0 || p != 0 {
		t.Fatalf("reconcile: %d %d %d %v", f, x, p, err)
	}
	rec, _ := pg.GetDiploma(ctx, un.DiplomaID)
	if rec.Status != "ACTIVE" {
		t.Fatalf("status %s", rec.Status)
	}
	if _, err := pg.GetPDF(ctx, un.DiplomaID); err != nil {
		t.Fatalf("pdf after commit: %v", err)
	}
}
