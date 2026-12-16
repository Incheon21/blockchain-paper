package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/api"
	"github.com/Incheon21/blockchain-paper/backend/internal/auth"
	"github.com/Incheon21/blockchain-paper/backend/internal/config"
	"github.com/Incheon21/blockchain-paper/backend/internal/devauth"
	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/pdfgen"
	"github.com/Incheon21/blockchain-paper/backend/internal/testenv"
)

// The seed students as SIAKAD mock (siakad-mock/data/students.json) has them.
var seedStudents = []model.Claims{
	{Name: "Budi Santoso", NIM: "13520001", Program: "Teknik Informatika", GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000101"},
	{Name: "Siti Rahmawati", NIM: "13520002", Program: "Teknik Elektro", GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000102"},
	{Name: "Rizky Pratama", NIM: "13518005", Program: "Teknik Sipil", GraduationDate: "2023-03-18", CertificateNumber: "ITB/2023/IJZ/000055"},
}

const siakadKey = "test-siakad-key"

type stack struct {
	t        *testing.T
	env      *testenv.Env
	backend  *httptest.Server
	keycloak *httptest.Server
	siakad   *httptest.Server
	cfg      Config
	hosts    []string // Host header seen by the fake token endpoint
}

// newStack runs the REAL backend handlers over the fake ledger and simulated oracle, behind a
// fake Keycloak token endpoint and a fake SIAKAD. Only Keycloak, SIAKAD and the oracle process are faked.
func newStack(t *testing.T) *stack { return newStackAuth(t, false) }

// newStackAuth with dev=true wires the backend like DEV_AUTH=1: its own /dev/token and a REAL
// auth.Validator reading /dev/jwks; the fake Keycloak is then never called.
func newStackAuth(t *testing.T, dev bool) *stack {
	t.Helper()
	env := testenv.New(t)
	for _, s := range seedStudents {
		env.Sim.AddStudent(s)
	}
	idp := testenv.NewIDP(t)
	cfg := &config.Config{CORSOrigins: []string{"http://localhost:5173"}, RateLimitPerMinute: 600, MaxBodyBytes: 1 << 20}
	v := auth.NewValidator(idp.Issuer, idp.Audience, idp.JWKSURL())
	v.Now = env.Clock.Now
	srv := &api.Server{
		Cfg: cfg, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Tokens: v, Store: env.Store,
		Verification: env.Verify, Issuance: env.Issuance, Shares: env.Shares, Erasure: env.Erasure, Admin: env.Admin,
	}
	st := &stack{t: t, env: env}
	if dev {
		svc, err := devauth.New(idp.Issuer, idp.Audience)
		if err != nil {
			t.Fatal(err)
		}
		svc.Now = env.Clock.Now
		st.backend = httptest.NewUnstartedServer(nil)
		dv := auth.NewValidator(idp.Issuer, idp.Audience, "http://"+st.backend.Listener.Addr().String()+"/dev/jwks")
		dv.Now = env.Clock.Now
		srv.Tokens, srv.Dev = dv, svc
		st.backend.Config.Handler = srv.Handler()
		st.backend.Start()
	} else {
		st.backend = httptest.NewServer(srv.Handler())
	}
	t.Cleanup(st.backend.Close)

	st.keycloak = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st.hosts = append(st.hosts, r.Host)
		if r.URL.Path != "/realms/ijazah/protocol/openid-connect/token" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "password" || r.PostForm.Get("client_id") != "demo-seed" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var c testenv.Claims
		switch {
		case r.PostForm.Get("username") == registrarUser && r.PostForm.Get("password") == registrarPass:
			c = testenv.Claims{Sub: "kc-registrar", Roles: []string{"institution-registrar"}, MSP: "ITBMSP"}
		case r.PostForm.Get("username") == adminUser && r.PostForm.Get("password") == adminPass:
			c = testenv.Claims{Sub: "kc-admin", Roles: []string{"institution-admin"}, MSP: "ITBMSP"}
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": idp.Mint(t, env.Clock.Now(), c), "token_type": "Bearer"})
	}))
	t.Cleanup(st.keycloak.Close)

	st.siakad = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != siakadKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		nim := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/students/"), "/graduation")
		for _, s := range seedStudents {
			if s.NIM == nim {
				_ = json.NewEncoder(w).Encode(map[string]any{"nim": s.NIM, "name": s.Name, "program": s.Program, "status": "GRADUATED",
					"graduationDate": s.GraduationDate, "certificateNumber": s.CertificateNumber})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(st.siakad.Close)

	st.cfg = Config{
		Backend: st.backend.URL, Keycloak: st.keycloak.URL, TokenHost: "localhost:8180", Realm: "ijazah", ClientID: "demo-seed",
		DevAuth: dev, Siakad: st.siakad.URL, SiakadKey: siakadKey, OutDir: filepath.Join(t.TempDir(), "samples"), FrontendURL: "http://localhost:5173", Wait: 5 * time.Second,
	}
	return st
}

func (s *stack) run() error {
	return Run(context.Background(), s.cfg, s.t.Logf)
}

func readSample(t *testing.T, dir, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSeedAgainstRealBackendHandlers(t *testing.T) {
	st := newStack(t)
	if err := st.run(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, h := range st.hosts {
		if h != "localhost:8180" {
			t.Fatalf("token request must carry the public Host header, got %q", h)
		}
	}
	dir := st.cfg.OutDir
	for _, f := range []string{fileValid, fileRevoked, fileSuperseded, fileReplacer, fileTampered, fileReadme} {
		if b := readSample(t, dir, f); len(b) == 0 {
			t.Fatalf("%s is empty", f)
		}
	}
	// Lifecycle states in the registrar's own listing.
	recs, err := st.env.Store.ListByIssuer(context.Background(), "ITBMSP", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]int{}
	for _, r := range recs {
		statuses[r.Status]++
	}
	if len(recs) != 4 || statuses["ACTIVE"] != 2 || statuses["REVOKED"] != 1 || statuses["SUPERSEDED"] != 1 {
		t.Fatalf("expected 2 ACTIVE + 1 REVOKED + 1 SUPERSEDED, got %v", statuses)
	}
	// The files really are the issued PDFs, and the tampered copy is still a PDF with another hash.
	valid, tampered := readSample(t, dir, fileValid), readSample(t, dir, fileTampered)
	if !bytes.HasPrefix(tampered, []byte("%PDF-")) || !bytes.HasSuffix(tampered, []byte("%%EOF\n")) || len(tampered) != len(valid) || sha256Hex(valid) == sha256Hex(tampered) {
		t.Fatal("tampered copy must be a same-size PDF with a different hash")
	}
	// Independent verification of every file with its documented ID, straight from README.txt.
	readme := string(readSample(t, dir, fileReadme))
	for _, want := range []string{"VALID", "REVOKED", "SUPERSEDED", "INVALID", "NOT_FOUND", "INCONCLUSIVE", "/verify", "tidak-ada-0000"} {
		if !strings.Contains(readme, want) {
			t.Fatalf("README.txt lacks %q", want)
		}
	}
	c := newClient()
	check := func(file, wantVerdict string) {
		t.Helper()
		id := idFromReadme(t, readme, file)
		v, err := c.verify(context.Background(), st.cfg, id, sha256Hex(readSample(t, dir, file)))
		if err != nil || v.Verdict != wantVerdict {
			t.Fatalf("%s: %v %v", file, v.Verdict, err)
		}
	}
	check(fileValid, "VALID")
	check(fileRevoked, "REVOKED")
	check(fileSuperseded, "SUPERSEDED")
	check(fileReplacer, "VALID")
	check(fileTampered, "INVALID")

	// Second run: nothing changes and nothing fails.
	if err := st.run(); err != nil {
		t.Fatalf("re-run must be a no-op, got %v", err)
	}
	recs2, _ := st.env.Store.ListByIssuer(context.Background(), "ITBMSP", 100, 0)
	if len(recs2) != 4 {
		t.Fatalf("re-run created diplomas: %d", len(recs2))
	}
}

func idFromReadme(t *testing.T, readme, file string) string {
	t.Helper()
	i := strings.Index(readme, "\n"+file+"\n")
	if i < 0 {
		t.Fatalf("%s not in README", file)
	}
	block := readme[i:]
	const tag = "Nomor ijazah / ID     : "
	j := strings.Index(block, tag)
	if j < 0 {
		t.Fatalf("no ID for %s", file)
	}
	rest := block[j+len(tag):]
	return strings.TrimSpace(rest[:strings.Index(rest, "\n")])
}

func TestSeedDetectsLedgerThatForgotTheDatabase(t *testing.T) {
	st := newStack(t)
	if err := st.run(); err != nil {
		t.Fatal(err)
	}
	// Simulate a backend restart with FABRIC_MOCK=1: new empty ledger, same database.
	fresh := fabric.NewMock()
	fresh.Clock = st.env.Clock.Now
	ctx := context.Background()
	for _, msp := range []string{"ITBMSP", "UnivBMSP"} {
		if _, err := fresh.RegisterIssuer(ctx, msp); err != nil {
			t.Fatal(err)
		}
		if err := fresh.RegisterOracleKey(ctx, msp, "sim-key-1", st.env.Sim.PublicKey()); err != nil {
			t.Fatal(err)
		}
	}
	st.env.Verify.Ledger = fresh
	err := st.run()
	var se *StaleError
	if err == nil || !errorsAs(err, &se) || !strings.Contains(err.Error(), "make demo-reset") || exitCode(err) != 3 {
		t.Fatalf("want StaleError pointing at make demo-reset, got %v", err)
	}
}

func TestSeedDetectsMissingSamples(t *testing.T) {
	st := newStack(t)
	if err := st.run(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(st.cfg.OutDir, fileReadme)); err != nil {
		t.Fatal(err)
	}
	if err := st.run(); err == nil || exitCode(err) != 3 {
		t.Fatalf("want StaleError, got %v", err)
	}
}

func TestSeedWrongPasswordFailsFastWithHint(t *testing.T) {
	st := newStack(t)
	st.cfg.Wait = time.Hour // must not wait
	st.cfg.ClientID = "demo-seed"
	// Point at a Keycloak that rejects the credentials.
	rej := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer rej.Close()
	st.cfg.Keycloak = rej.URL
	start := time.Now()
	err := st.run()
	if err == nil || !strings.Contains(err.Error(), "realm-ijazah.demo.json") || time.Since(start) > 10*time.Second {
		t.Fatalf("want a fast failure naming the demo realm, got %v after %s", err, time.Since(start))
	}
}

func TestSeedRefusesWhenSiakadStudentNotGraduated(t *testing.T) {
	st := newStack(t)
	st.siakad.Close()
	st.siakad = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nim":"13520001","name":"Budi Santoso","program":"x","status":"WITHDRAWN","graduationDate":null,"certificateNumber":null}`))
	}))
	defer st.siakad.Close()
	st.cfg.Siakad = st.siakad.URL
	if err := st.run(); err == nil || !strings.Contains(err.Error(), "WITHDRAWN") {
		t.Fatalf("want SIAKAD state error, got %v", err)
	}
}

func TestTamperPDF(t *testing.T) {
	cl := seedStudents[0]
	pdf, digest, err := pdfgen.Render(pdfgen.Spec{IssuerMSP: "ITBMSP", DiplomaID: "abc123", Version: 1, Claims: cl, FrontendURL: "http://localhost:5173", IssuerLabel: "ITB", IssuedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	out := tamperPDF(pdf, cl)
	if sha256Hex(pdf) != digest || sha256Hex(out) == digest || len(out) != len(pdf) {
		t.Fatal("tampered copy must keep the size and change the hash")
	}
	diff := 0
	for i := range pdf {
		if pdf[i] != out[i] {
			diff++
		}
	}
	if diff != 1 {
		t.Fatalf("expected exactly one changed byte, got %d", diff)
	}
	// Fallback: no certificate number in the file.
	fb := tamperPDF([]byte("%PDF-1.3\n%%EOF\n"), cl)
	if !bytes.HasPrefix(fb, []byte("%PDF-")) || sha256Hex(fb) == sha256Hex([]byte("%PDF-1.3\n%%EOF\n")) {
		t.Fatal("fallback must change the hash and keep the header")
	}
	// A last digit of 9 wraps to 0 and a non-digit still changes.
	for _, cert := range []string{"X/9", "X/A"} {
		got := tamperPDF([]byte("(Nomor "+cert+")"), model.Claims{CertificateNumber: cert})
		if bytes.Equal(got, []byte("(Nomor "+cert+")")) {
			t.Fatalf("%s not changed", cert)
		}
	}
}

// The seed logs in with credentials and a client that must exist in the demo realm only.
func TestDemoRealmMatchesSeedAssumptions(t *testing.T) {
	read := func(name string) map[string]any {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "infra", "keycloak", name))
		if os.IsNotExist(err) {
			t.Skipf("%s not available (running outside the repository)", name)
		}
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	demo, prod := read("realm-ijazah.demo.json"), read("realm-ijazah.json")
	client := func(realm map[string]any, id string) map[string]any {
		for _, c := range realm["clients"].([]any) {
			if m := c.(map[string]any); m["clientId"] == id {
				return m
			}
		}
		return nil
	}
	dc := client(demo, "demo-seed")
	if dc == nil || dc["directAccessGrantsEnabled"] != true {
		t.Fatalf("demo realm needs client demo-seed with direct access grants: %v", dc)
	}
	if client(prod, "demo-seed") != nil {
		t.Fatal("the production-like realm must not contain the demo client")
	}
	if pc := client(prod, "frontend"); pc["directAccessGrantsEnabled"] == true {
		t.Fatal("production-like realm must keep direct grants off")
	}
	for user, pass := range map[string]string{registrarUser: registrarPass, adminUser: adminPass} {
		found := false
		for _, u := range demo["users"].([]any) {
			um := u.(map[string]any)
			if um["username"] != user {
				continue
			}
			found = true
			cred := um["credentials"].([]any)[0].(map[string]any)
			if cred["value"] != pass {
				t.Fatalf("password of %s differs between the seed and the demo realm", user)
			}
			if ra, _ := um["requiredActions"].([]any); len(ra) != 0 {
				t.Fatalf("%s must have no required actions in the demo realm", user)
			}
		}
		if !found {
			t.Fatalf("%s missing in the demo realm", user)
		}
	}
}

func errorsAs(err error, target **StaleError) bool {
	for err != nil {
		if s, ok := err.(*StaleError); ok {
			*target = s
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestSeedThroughDevAuth(t *testing.T) {
	st := newStackAuth(t, true)
	if err := st.run(); err != nil {
		t.Fatalf("seed with -dev-auth: %v", err)
	}
	if len(st.hosts) != 0 {
		t.Fatalf("Keycloak must not be contacted with -dev-auth, saw %v", st.hosts)
	}
	dir := st.cfg.OutDir
	for _, f := range []string{fileValid, fileRevoked, fileSuperseded, fileReplacer, fileTampered, fileReadme} {
		if len(readSample(t, dir, f)) == 0 {
			t.Fatalf("%s is empty", f)
		}
	}
	readme := string(readSample(t, dir, fileReadme))
	for _, want := range []string{"make demo-native", "make demo-native-oracle-stop", "make demo-native-oracle-start", "DEMO-NATIVE.md"} {
		if !strings.Contains(readme, want) {
			t.Fatalf("native README.txt lacks %q:\n%s", want, readme)
		}
	}
	if err := st.run(); err != nil {
		t.Fatalf("re-run must be a no-op: %v", err)
	}
}

func TestDockerReadmeIsUnchangedByNativeSupport(t *testing.T) {
	st := newStack(t)
	if err := st.run(); err != nil {
		t.Fatal(err)
	}
	readme := string(readSample(t, st.cfg.OutDir, fileReadme))
	for _, want := range []string{"`make demo` (demo-seed)", "make demo-reset && make demo", "make demo-oracle-stop", "make demo-oracle-start", "Lihat DEMO.md."} {
		if !strings.Contains(readme, want) {
			t.Fatalf("Docker README.txt lost %q", want)
		}
	}
	if strings.Contains(readme, "native") {
		t.Fatal("Docker README mentions native mode")
	}
}

func TestDevAuthSeedFailsFastWhenBackendLacksDevAuth(t *testing.T) {
	st := newStack(t) // backend without Dev routes
	st.cfg.DevAuth = true
	st.cfg.Wait = 30 * time.Second
	start := time.Now()
	err := st.run()
	if err == nil || !strings.Contains(err.Error(), "DEV_AUTH=1") {
		t.Fatalf("want a clear DEV_AUTH hint, got %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("must not wait out the full timeout")
	}
}
