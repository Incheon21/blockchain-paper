package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

// Config holds everything the seed needs. Zero values are not usable; main fills them.
type Config struct {
	Backend     string // http://backend:8080
	Keycloak    string // http://keycloak:8180
	TokenHost   string // Host header for the token request ("" = none)
	Realm       string
	ClientID    string
	Siakad      string
	SiakadKey   string
	OutDir      string
	FrontendURL string
	Wait        time.Duration
	// DevAuth logs in through the backend's POST /dev/token (backend started with DEV_AUTH=1, native
	// demo) instead of the Keycloak token endpoint. The Docker demo leaves it false.
	DevAuth bool
}

func (c Config) authWait() string {
	if c.DevAuth {
		return ""
	}
	return " dan Keycloak"
}

// resetHint is the command that clears a stale demo, per demo flavour.
func (c Config) resetHint() string {
	if c.DevAuth {
		return "make demo-native-reset"
	}
	return "make demo-reset && make demo"
}

// Logf is the logging callback (log.Printf in main, t.Logf in tests).
type Logf func(format string, args ...any)

// DEV ONLY credentials of infra/keycloak/realm-ijazah.json (the demo realm keeps them).
const (
	issuerMSP      = "ITBMSP"
	registrarUser  = "itb-registrar1"
	registrarPass  = "DevOnly-itb-registrar1-2026"
	adminUser      = "itb-admin1"
	adminPass      = "DevOnly-itb-admin1-2026"
	unknownDiploma = "tidak-ada-0000"
)

// Students used for the seed (SIAKAD mock, ITB).
const (
	nimActive     = "13520001" // Budi Santoso: stays ACTIVE
	nimRevoked    = "13520002" // Siti Rahmawati: issued, then revoked
	nimSuperseded = "13518005" // Rizky Pratama: issued, then replaced
)

// File names of the sample folder.
const (
	fileValid      = "01-ijazah-asli-budi.pdf"
	fileRevoked    = "02-ijazah-dicabut-siti.pdf"
	fileSuperseded = "03-ijazah-lama-diganti-rizky.pdf"
	fileReplacer   = "04-ijazah-pengganti-rizky.pdf"
	fileTampered   = "05-ijazah-DIEDIT.pdf"
	fileReadme     = "README.txt"
)

// StaleError means the backend and the sample folder disagree; only a reset helps.
type StaleError struct{ Msg string }

func (e *StaleError) Error() string { return e.Msg }

func exitCode(err error) int {
	var s *StaleError
	if errors.As(err, &s) {
		return 3
	}
	return 1
}

// HTTPError is a non-2xx answer.
type HTTPError struct {
	Method, Path string
	Status       int
	Body         string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d %s", e.Method, e.Path, e.Status, e.Body)
}

type client struct {
	http *http.Client
}

func newClient() *client { return &client{http: &http.Client{Timeout: 5 * time.Minute}} }

// do sends a request and decodes a JSON answer into out (nil: ignore body).
func (c *client) do(ctx context.Context, method, rawURL, token string, body, out any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		s := strings.TrimSpace(string(raw))
		if len(s) > 400 {
			s = s[:400]
		}
		u, _ := url.Parse(rawURL)
		return raw, &HTTPError{Method: method, Path: u.Path, Status: resp.StatusCode, Body: s}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return raw, fmt.Errorf("%s %s: bad JSON: %w", method, rawURL, err)
		}
	}
	return raw, nil
}

// login does the password grant of the demo-only client and returns the access token.
func (c *client) login(ctx context.Context, cfg Config, user, pass string) (string, error) {
	if cfg.DevAuth {
		return c.devLogin(ctx, cfg, user)
	}
	form := url.Values{"grant_type": {"password"}, "client_id": {cfg.ClientID}, "username": {user}, "password": {pass}}
	u := strings.TrimRight(cfg.Keycloak, "/") + "/realms/" + cfg.Realm + "/protocol/openid-connect/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cfg.TokenHost != "" {
		// The backend only accepts tokens whose issuer is the public URL
		// (http://localhost:8180/realms/ijazah); Keycloak derives it from the Host header.
		req.Host = cfg.TokenHost
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", &HTTPError{Method: "POST", Path: "token", Status: resp.StatusCode, Body: truncate(string(raw), 300)}
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &tok); err != nil || tok.AccessToken == "" {
		return "", errors.New("token endpoint returned no access_token")
	}
	return tok.AccessToken, nil
}

// devLogin asks the backend's DEV_AUTH endpoint for a token of a demo persona (no password).
func (c *client) devLogin(ctx context.Context, cfg Config, user string) (string, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if _, err := c.do(ctx, http.MethodPost, strings.TrimRight(cfg.Backend, "/")+"/dev/token", "", map[string]string{"user": user}, &tok); err != nil {
		return "", err
	}
	if tok.AccessToken == "" {
		return "", errors.New("/dev/token returned no access_token")
	}
	return tok.AccessToken, nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

// waitReady polls the backend health endpoint and a login until both work.
func (c *client) waitReady(ctx context.Context, cfg Config, logf Logf) (string, error) {
	deadline := time.Now().Add(cfg.Wait)
	var last error
	for {
		if _, err := c.do(ctx, http.MethodGet, strings.TrimRight(cfg.Backend, "/")+"/healthz", "", nil, nil); err != nil {
			last = fmt.Errorf("backend: %w", err)
		} else if tok, err := c.login(ctx, cfg, registrarUser, registrarPass); err != nil {
			last = fmt.Errorf("keycloak login: %w", err)
			if cfg.DevAuth {
				last = fmt.Errorf("dev login: %w", err)
			}
			var he *HTTPError
			if cfg.DevAuth && errors.As(err, &he) && he.Status != http.StatusServiceUnavailable {
				return "", fmt.Errorf("%w (was the backend started with DEV_AUTH=1 and FABRIC_MOCK=1?)", err)
			}
			// 400/401 with valid grant parameters is a wrong password or a missing demo client:
			// waiting will not fix it.
			if errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusBadRequest) {
				return "", fmt.Errorf("%w (is Keycloak running with infra/keycloak/realm-ijazah.demo.json and client %q?)", err, cfg.ClientID)
			}
		} else {
			return tok, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("not ready after %s: %w", cfg.Wait, last)
		}
		logf("menunggu backend%s siap: %v", cfg.authWait(), last)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// ---- API shapes ----

type diplomaView struct {
	DiplomaID    string `json:"diplomaId"`
	IssuerMSP    string `json:"issuerMSP"`
	Version      int    `json:"version"`
	Status       string `json:"status"`
	DocumentHash string `json:"documentHash"`
}

type verifyResult struct {
	Verdict string `json:"verdict"`
	Checks  struct {
		ReplacedBy *string `json:"replacedBy"`
	} `json:"checks"`
}

type siakadRecord struct {
	NIM               string  `json:"nim"`
	Name              string  `json:"name"`
	Program           string  `json:"program"`
	Status            string  `json:"status"`
	GraduationDate    *string `json:"graduationDate"`
	CertificateNumber *string `json:"certificateNumber"`
}

func (c *client) siakadClaims(ctx context.Context, cfg Config, nim string) (model.Claims, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.Siakad, "/")+"/students/"+url.PathEscape(nim)+"/graduation", nil)
	if err != nil {
		return model.Claims{}, err
	}
	req.Header.Set("X-API-Key", cfg.SiakadKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return model.Claims{}, fmt.Errorf("siakad: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return model.Claims{}, fmt.Errorf("siakad: student %s: HTTP %d", nim, resp.StatusCode)
	}
	var r siakadRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return model.Claims{}, err
	}
	if r.Status != "GRADUATED" || r.GraduationDate == nil || r.CertificateNumber == nil {
		return model.Claims{}, fmt.Errorf("siakad: student %s is %s, not GRADUATED; open the SIAKAD panel and restore the seed (or run %s)", nim, r.Status, cfg.resetHint())
	}
	return model.Claims{Name: r.Name, NIM: r.NIM, Program: r.Program, GraduationDate: *r.GraduationDate, CertificateNumber: *r.CertificateNumber}, nil
}

func (c *client) verify(ctx context.Context, cfg Config, id, digest string) (verifyResult, error) {
	var v verifyResult
	_, err := c.do(ctx, http.MethodPost, strings.TrimRight(cfg.Backend, "/")+"/api/v1/verify", "",
		map[string]string{"issuerMSP": issuerMSP, "diplomaId": id, "documentDigest": digest}, &v)
	return v, err
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// sample is one file of the output folder with the verdict a tester should see.
type sample struct {
	File      string
	NIM       string // the student this sample belongs to (for the SIAKAD demo panel)
	DiplomaID string // the ID to enter when verifying this file
	Expect    string
	Note      string
	PDF       []byte
}

// Run executes the whole seed. It is safe to call again: when the backend already
// holds diplomas it only checks consistency and changes nothing.
func Run(ctx context.Context, cfg Config, logf Logf) error {
	c := newClient()
	regTok, err := c.waitReady(ctx, cfg, logf)
	if err != nil {
		return err
	}
	api := strings.TrimRight(cfg.Backend, "/") + "/api/v1"

	var existing []diplomaView
	if _, err := c.do(ctx, http.MethodGet, api+"/diplomas", regTok, nil, &existing); err != nil {
		return fmt.Errorf("list diplomas: %w", err)
	}
	if len(existing) > 0 {
		return c.alreadySeeded(ctx, cfg, regTok, existing, logf)
	}

	admTok, err := c.login(ctx, cfg, adminUser, adminPass)
	if err != nil {
		return fmt.Errorf("login %s: %w", adminUser, err)
	}

	logf("membaca data mahasiswa dari SIAKAD mock ...")
	budi, err := c.siakadClaims(ctx, cfg, nimActive)
	if err != nil {
		return err
	}
	siti, err := c.siakadClaims(ctx, cfg, nimRevoked)
	if err != nil {
		return err
	}
	rizky, err := c.siakadClaims(ctx, cfg, nimSuperseded)
	if err != nil {
		return err
	}

	issue := func(cl model.Claims) (diplomaView, error) {
		var v diplomaView
		_, err := c.do(ctx, http.MethodPost, api+"/diplomas", regTok, map[string]any{"claims": cl}, &v)
		if err != nil {
			return v, fmt.Errorf("terbitkan ijazah %s: %w", cl.NIM, err)
		}
		logf("diterbitkan: NIM %s -> %s (%s)", cl.NIM, v.DiplomaID, v.Status)
		return v, nil
	}
	a, err := issue(budi)
	if err != nil {
		return err
	}
	b, err := issue(siti)
	if err != nil {
		return err
	}
	cOld, err := issue(rizky)
	if err != nil {
		return err
	}

	// The admin token is fetched here, not earlier, so its 5 minute lifetime starts now.
	if admTok, err = c.login(ctx, cfg, adminUser, adminPass); err != nil {
		return fmt.Errorf("login %s: %w", adminUser, err)
	}
	if _, err := c.do(ctx, http.MethodPost, api+"/diplomas/"+b.DiplomaID+"/revoke", admTok, map[string]string{"reasonCode": "ADMIN_ERROR"}, nil); err != nil {
		return fmt.Errorf("cabut ijazah %s: %w", b.DiplomaID, err)
	}
	logf("dicabut: %s", b.DiplomaID)
	var cNew diplomaView
	if _, err := c.do(ctx, http.MethodPost, api+"/diplomas/"+cOld.DiplomaID+"/replace", admTok,
		map[string]any{"claims": rizky, "reasonCode": "DOCUMENT_REISSUED"}, &cNew); err != nil {
		return fmt.Errorf("ganti ijazah %s: %w", cOld.DiplomaID, err)
	}
	logf("diganti: %s -> %s (versi %d)", cOld.DiplomaID, cNew.DiplomaID, cNew.Version)

	pdf := func(id string) ([]byte, error) {
		raw, err := c.do(ctx, http.MethodGet, api+"/diplomas/"+id+"/pdf", regTok, nil, nil)
		if err != nil {
			return nil, fmt.Errorf("unduh PDF %s: %w", id, err)
		}
		return raw, nil
	}
	pa, err := pdf(a.DiplomaID)
	if err != nil {
		return err
	}
	pb, err := pdf(b.DiplomaID)
	if err != nil {
		return err
	}
	pc, err := pdf(cOld.DiplomaID)
	if err != nil {
		return err
	}
	pd, err := pdf(cNew.DiplomaID)
	if err != nil {
		return err
	}
	// The ledger hash is the digest of the stored PDF; if they differ the demo files would lie.
	for _, x := range []struct {
		v diplomaView
		p []byte
	}{{a, pa}, {b, pb}, {cOld, pc}, {cNew, pd}} {
		if sha256Hex(x.p) != x.v.DocumentHash {
			return fmt.Errorf("PDF %s does not match the recorded hash", x.v.DiplomaID)
		}
	}
	tampered := tamperPDF(pa, budi)

	samples := []sample{
		{File: fileValid, NIM: budi.NIM, DiplomaID: a.DiplomaID, Expect: "VALID", Note: "ijazah asli, masih berlaku"},
		{File: fileRevoked, NIM: siti.NIM, DiplomaID: b.DiplomaID, Expect: "REVOKED", Note: "ijazah ini sudah dicabut oleh admin institusi"},
		{File: fileSuperseded, NIM: rizky.NIM, DiplomaID: cOld.DiplomaID, Expect: "SUPERSEDED", Note: "versi lama; sudah diganti oleh ijazah pengganti (file 04, ID " + cNew.DiplomaID + ")"},
		{File: fileReplacer, NIM: rizky.NIM, DiplomaID: cNew.DiplomaID, Expect: "VALID", Note: "ijazah pengganti versi 2 dari file 03"},
		{File: fileTampered, NIM: budi.NIM, DiplomaID: a.DiplomaID, Expect: "INVALID", Note: "salinan file 01 yang diedit satu karakter; hash berbeda dari yang tercatat"},
	}
	files := map[string][]byte{fileValid: pa, fileRevoked: pb, fileSuperseded: pc, fileReplacer: pd, fileTampered: tampered}

	// Self-check through the public API before declaring the demo ready.
	logf("memeriksa hasil verifikasi setiap contoh ...")
	var problems []string
	for _, s := range samples {
		v, err := c.verify(ctx, cfg, s.DiplomaID, sha256Hex(files[s.File]))
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("%s: %v", s.File, err))
		case v.Verdict != s.Expect:
			problems = append(problems, fmt.Sprintf("%s: diharapkan %s, didapat %s", s.File, s.Expect, v.Verdict))
		case s.Expect == "SUPERSEDED" && (v.Checks.ReplacedBy == nil || *v.Checks.ReplacedBy != cNew.DiplomaID):
			problems = append(problems, fmt.Sprintf("%s: replacedBy salah", s.File))
		default:
			logf("  %-36s -> %s", s.File, v.Verdict)
		}
	}
	if v, err := c.verify(ctx, cfg, unknownDiploma, sha256Hex([]byte("x"))); err != nil || v.Verdict != "NOT_FOUND" {
		problems = append(problems, fmt.Sprintf("ID tidak dikenal: diharapkan NOT_FOUND, didapat %v / %v", v.Verdict, err))
	} else {
		logf("  %-36s -> %s", "(ID tidak dikenal)", v.Verdict)
	}
	if len(problems) > 0 {
		return fmt.Errorf("pemeriksaan mandiri gagal:\n  %s", strings.Join(problems, "\n  "))
	}

	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return fmt.Errorf("buat folder %s: %w", cfg.OutDir, err)
	}
	for name, data := range files {
		if err := writeFile(filepath.Join(cfg.OutDir, name), data); err != nil {
			return err
		}
	}
	if err := writeFile(filepath.Join(cfg.OutDir, fileReadme), []byte(renderReadme(cfg.FrontendURL, samples, cfg.DevAuth))); err != nil {
		return err
	}
	c.pushPanelRefs(ctx, cfg, samples, logf)
	logf("selesai: %d berkas contoh ditulis ke %s", len(files)+1, cfg.OutDir)
	return nil
}

// alreadySeeded handles a re-run: it must not fail the stack, but it must not
// stay silent about an inconsistent state either.
func (c *client) alreadySeeded(ctx context.Context, cfg Config, regTok string, existing []diplomaView, logf Logf) error {
	api := strings.TrimRight(cfg.Backend, "/") + "/api/v1"
	for _, d := range existing {
		if d.Status != "ACTIVE" {
			continue
		}
		raw, err := c.do(ctx, http.MethodGet, api+"/diplomas/"+d.DiplomaID+"/pdf", regTok, nil, nil)
		if err != nil {
			return fmt.Errorf("unduh PDF %s: %w", d.DiplomaID, err)
		}
		v, err := c.verify(ctx, cfg, d.DiplomaID, sha256Hex(raw))
		if err != nil {
			return fmt.Errorf("verifikasi %s: %w", d.DiplomaID, err)
		}
		if v.Verdict == "NOT_FOUND" {
			return &StaleError{Msg: "database berisi ijazah yang tidak dikenal oleh ledger (ledger simulasi kosong setelah backend restart). Jalankan: " + cfg.resetHint()}
		}
		break
	}
	if _, err := os.Stat(filepath.Join(cfg.OutDir, fileReadme)); err != nil {
		return &StaleError{Msg: "backend sudah berisi data tetapi " + cfg.OutDir + "/" + fileReadme + " tidak ada. Jalankan: " + cfg.resetHint()}
	}
	logf("data demo sudah ada (%d ijazah); tidak ada yang diubah. Berkas contoh ada di %s", len(existing), cfg.OutDir)
	return nil
}

func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("tulis %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("tulis %s: %w", path, err)
	}
	return nil
}

// tamperPDF returns a copy of pdf that is still a structurally valid PDF but has a
// different SHA-256. The generated PDFs are uncompressed, so the printed
// certificate number appears in a content stream: its last character is changed
// in place (same length, so every xref offset stays valid). If the number cannot
// be found, a PDF comment is appended after %%EOF instead.
func tamperPDF(pdf []byte, cl model.Claims) []byte {
	out := append([]byte(nil), pdf...)
	if cert := []byte(cl.CertificateNumber); len(cert) > 0 {
		if i := bytes.LastIndex(out, cert); i >= 0 {
			p := i + len(cert) - 1
			switch ch := out[p]; {
			case ch >= '0' && ch < '9':
				out[p] = ch + 1
			case ch == '9':
				out[p] = '0'
			default:
				out[p] = 'X'
			}
			return out
		}
	}
	return append(out, []byte("\n% DIEDIT\n")...)
}

func renderReadme(frontendURL string, samples []sample, native bool) string {
	base := strings.TrimRight(frontendURL, "/")
	var b strings.Builder
	b.WriteString("BERKAS CONTOH DEMO - verifikasi ijazah\n")
	b.WriteString("=======================================\n\n")
	mk := map[bool][3]string{
		false: {"make demo", "make demo-reset && make demo", "make demo-oracle-stop"},
		true:  {"make demo-native", "make demo-native-reset", "make demo-native-oracle-stop"},
	}[native]
	startCmd, resetCmd, oracleStop := mk[0], mk[1], mk[2]
	oracleStart := strings.Replace(oracleStop, "-stop", "-start", 1)
	guide := "DEMO.md"
	if native {
		guide = "DEMO-NATIVE.md"
	}
	b.WriteString("Berkas ini dibuat otomatis oleh `" + startCmd + "` (demo-seed). Semua data fiktif.\n")
	b.WriteString("Cara memakai: buka " + base + "/verify, isi Penerbit = " + issuerMSP + " dan Nomor ijazah = ID di bawah (boleh ditulis dengan \"/\" atau \"-\"),\n")
	b.WriteString("pilih berkas PDF-nya, lalu tekan periksa. Atau buka langsung tautan QR di kolom 'Tautan'.\n")
	b.WriteString("Catatan: ID dan berkas dibuat ulang setiap `" + resetCmd + "`.\n\n")
	for _, s := range samples {
		fmt.Fprintf(&b, "%s\n  Hasil yang diharapkan : %s\n  Nomor ijazah / ID     : %s\n  Tautan                : %s/v/%s/%s\n  Keterangan            : %s\n\n",
			s.File, s.Expect, s.DiplomaID, base, issuerMSP, s.DiplomaID, s.Note)
	}
	fmt.Fprintf(&b, "(ID tidak dikenal)\n  Hasil yang diharapkan : NOT_FOUND\n  Nomor ijazah / ID     : %s\n  Berkas                : berkas PDF apa saja\n\n", unknownDiploma)
	b.WriteString("Hasil INCONCLUSIVE: hentikan oracle (" + oracleStop + "), periksa berkas 01 dengan ID-nya, lalu\n")
	b.WriteString("nyalakan lagi (" + oracleStart + "). Lihat " + guide + ".\n")
	b.WriteString("Hasil berubah setelah SIAKAD diubah: buka http://localhost:8091/demo, ubah status Budi Santoso (13520001)\n")
	b.WriteString("menjadi 'Mengundurkan diri', lalu periksa berkas 01 lagi (INVALID). Kembalikan ke 'Lulus' (VALID lagi).\n")
	return b.String()
}

// pushPanelRefs shows each sample diploma (file, expected verdict, ID, link) next to its student in the SIAKAD
// demo panel. Best effort: the panel only exists in the demo stacks, so a failure is a note, not an error.
func (c *client) pushPanelRefs(ctx context.Context, cfg Config, samples []sample, logf Logf) {
	type ref struct {
		File      string `json:"file"`
		Expect    string `json:"expect"`
		IssuerMSP string `json:"issuerMSP"`
		DiplomaID string `json:"diplomaId"`
		URL       string `json:"url"`
	}
	refs := map[string][]ref{}
	base := strings.TrimRight(cfg.FrontendURL, "/")
	for _, s := range samples {
		refs[s.NIM] = append(refs[s.NIM], ref{File: s.File, Expect: s.Expect, IssuerMSP: "ITBMSP", DiplomaID: s.DiplomaID,
			URL: base + "/v/ITBMSP/" + s.DiplomaID})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(cfg.Siakad, "/")+"/demo/refs", nil)
	if err != nil {
		return
	}
	body, _ := json.Marshal(map[string]any{"refs": refs})
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", cfg.SiakadKey)
	resp, err := c.http.Do(req)
	if err != nil {
		logf("catatan: panel SIAKAD tidak diperbarui (%v)", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		logf("catatan: panel SIAKAD tidak diperbarui (HTTP %d; panel demo mungkin tidak aktif)", resp.StatusCode)
		return
	}
	logf("panel SIAKAD (/demo) menampilkan ID tiap ijazah sample")
}
