// package testenv ngerakit semua service di atas ledger palsu, oracle simulasi, sama store memori.
// buat tes doang.
package testenv

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/service"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// jam yang dimajuin manual
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type Env struct {
	Clock    *Clock
	Ledger   *fabric.Mock
	Sim      *oracle.Sim
	Oracle   oracle.Client
	Store    *store.Memory // nil kalo dibikin lewat NewWithStore
	DB       store.Store
	Verify   *service.Verification
	Issuance *service.Issuance
	Shares   *service.Shares
	Erasure  *service.Erasure
	Admin    *service.Admin
}

// lulusan yang dikenal siakad simulasi
var Students = []model.Claims{
	{Name: "Mahasiswa Uji Satu", NIM: "13521001", Program: "Teknik Informatika", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/000001"},
	{Name: "Mahasiswa Uji Dua", NIM: "13521002", Program: "Teknik Informatika", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/000002"},
	{Name: "Mahasiswa Uji Tiga", NIM: "13521003", Program: "Sistem dan Teknologi Informasi", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/000003"},
}

const ITB = "ITBMSP"

// langsung daftarin ITBMSP, UnivBMSP, sama kunci oracle
func New(t testing.TB) *Env { return NewWithStore(t, nil) }

// pake store lain (misalnya postgres). Env.Store jadi nil, pake Env.DB
func NewWithStore(t testing.TB, db store.Store) *Env {
	t.Helper()
	ctx := context.Background()
	clk := &Clock{t: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)}
	e := &Env{Clock: clk, Ledger: fabric.NewMock(), Sim: oracle.NewSim("sim-key-1")}
	if db == nil {
		e.Store = store.NewMemory()
		e.Store.Now = clk.Now
		db = e.Store
	}
	e.DB = db
	e.Ledger.Clock, e.Sim.Now = clk.Now, clk.Now
	e.Oracle = e.Sim
	for _, s := range Students {
		e.Sim.AddStudent(s)
	}
	for _, msp := range []string{ITB, "UnivBMSP"} {
		if _, err := e.Ledger.RegisterIssuer(ctx, msp); err != nil {
			t.Fatal(err)
		}
		if err := e.Ledger.RegisterOracleKey(ctx, msp, "sim-key-1", e.Sim.PublicKey()); err != nil {
			t.Fatal(err)
		}
	}
	e.Verify = &service.Verification{
		Ledger: e.Ledger, Oracle: e.Oracle, Store: db, Challenges: attestation.NewChallengeBook(2 * time.Minute),
		Policy: attestation.DefaultPolicy, Now: clk.Now, Salt: []byte("test-salt"),
	}
	e.Verify.Challenges.Now = clk.Now
	e.Issuance = &service.Issuance{Ledger: e.Ledger, Oracle: e.Oracle, Store: db, FrontendURL: "http://localhost:5173", Now: clk.Now}
	e.Shares = &service.Shares{Store: db, Verifier: e.Verify, Now: clk.Now}
	e.Erasure = &service.Erasure{Ledger: e.Ledger, Oracle: e.Oracle, Store: db}
	e.Admin = service.NewAdmin(e.Ledger, e.Oracle, db, []string{ITB, "UnivBMSP"})
	return e
}

func Registrar() service.Caller { return service.Caller{Sub: "sub-registrar", MSP: ITB} }

// terbitin ijazah buat Students[i], balikin id sama digest-nya
func (e *Env) IssueFirst(t testing.TB, i int) (id, digest string) {
	t.Helper()
	v, err := e.Issuance.Issue(context.Background(), Registrar(), Students[i], false)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	return v.DiplomaID, v.DocumentHash
}
