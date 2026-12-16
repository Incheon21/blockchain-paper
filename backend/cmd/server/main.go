// Command server runs the diploma verification backend.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/api"
	"github.com/Incheon21/blockchain-paper/backend/internal/auth"
	"github.com/Incheon21/blockchain-paper/backend/internal/config"
	"github.com/Incheon21/blockchain-paper/backend/internal/devauth"
	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/service"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// healthURL turns a listen address such as ":8080" into the local /healthz URL.
func healthURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://127.0.0.1:8080/healthz"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}

// healthcheck does one GET against /healthz (which pings the database). The
// runtime image is distroless, so the container healthcheck runs
// `/usr/local/bin/backend -healthcheck`.
func healthcheck(url string) error {
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %d", resp.StatusCode)
	}
	return nil
}

func listenAddrFromEnv() string {
	if v := os.Getenv("LISTEN_ADDR"); v != "" {
		return v
	}
	if v := os.Getenv("PORT"); v != "" {
		return ":" + v
	}
	return ":8080"
}

// checkEmptyDBForMock refuses a database that already holds data when the ledger
// is the in-memory fake (empty after every restart). Without this a restart would
// leave PostgreSQL listing diplomas that the ledger has never heard of.
func checkEmptyDBForMock(ctx context.Context, st store.Store, issuers []string) error {
	var diplomas int
	for _, msp := range issuers {
		recs, err := st.ListByIssuer(ctx, msp, 1, 0)
		if err != nil {
			return fmt.Errorf("check database: %w", err)
		}
		diplomas += len(recs)
	}
	_, audits, err := st.AuditHead(ctx)
	if err != nil {
		return fmt.Errorf("check database: %w", err)
	}
	if diplomas > 0 || audits > 0 {
		return fmt.Errorf("refusing to start: FABRIC_MOCK=1 keeps the ledger in memory (empty after a restart) but the database already holds data from an earlier run (diplomas found: %v, audit entries: %d); reset both together, for the demo stack: make demo-reset && make demo", diplomas > 0, audits)
	}
	return nil
}

func main() {
	hc := flag.Bool("healthcheck", false, "probe GET /healthz on LISTEN_ADDR and exit 0 (healthy) or 1")
	flag.Parse()
	if *hc {
		if err := healthcheck(healthURL(listenAddrFromEnv())); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log)
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

var issuerLabels = map[string]string{
	"ITBMSP":   "Institut Teknologi Bandung (prototipe / prototype)",
	"UnivBMSP": "Universitas B (prototipe / prototype)",
}

func run(log *slog.Logger) error {
	cfg, err := config.Load(nil, nil)
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Storage.
	var st store.Store
	if cfg.DatabaseURL != "" {
		pg, err := store.NewPostgres(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		if err := waitFor(ctx, "database", pg.Ping); err != nil {
			return err
		}
		st = pg
	} else {
		log.Warn("DATABASE_URL empty: using the in-memory store (data is lost on restart); development only")
		st = store.NewMemory()
	}
	defer st.Close()
	if cfg.FabricMock && cfg.MockRequireEmptyDB {
		if err := checkEmptyDBForMock(ctx, st, cfg.KnownIssuers); err != nil {
			return err
		}
	}

	// Oracle.
	var orc oracle.Client
	var sim *oracle.Sim
	if cfg.OracleMock {
		sim = oracle.NewSim("sim-key-1")
		seedSim(sim)
		orc = sim
		log.Warn("ORACLE_MOCK=1: using the in-process simulated oracle with synthetic students")
	} else {
		orc = oracle.NewHTTPClient(cfg.OracleURL, cfg.OracleAPIKey, cfg.OracleTimeout)
	}

	// Ledger.
	var ledger fabric.Client
	if cfg.FabricMock {
		mock := fabric.NewMock()
		ledger = mock
		log.Warn("FABRIC_MOCK=1: using the in-memory fake ledger; nothing is written to Fabric")
		go bootstrapMock(ctx, log, mock, orc, cfg.KnownIssuers)
	} else {
		ledger = fabric.NewGateway(fabric.GatewayConfig{
			CryptoDir: cfg.FabricCryptoDir, Channel: cfg.FabricChannel, Chaincode: cfg.FabricChaincode,
			Peers: cfg.FabricPeers, TLSNames: cfg.FabricTLSNames, Domains: cfg.FabricDomains, ReaderMSP: cfg.ReaderMSP,
		})
	}
	defer ledger.Close()

	salt := []byte(cfg.AuditSalt)
	if len(salt) == 0 {
		salt = make([]byte, 32)
		_, _ = rand.Read(salt)
		log.Warn("AUDIT_SALT not set: audit actor pseudonyms change on every restart")
	}
	label := func(msp string) string {
		if l, ok := issuerLabels[msp]; ok {
			return l
		}
		return msp
	}
	ver := &service.Verification{
		Ledger: ledger, Oracle: orc, Store: st, Challenges: attestation.NewChallengeBook(cfg.ChallengeTTL),
		Policy: attestation.DefaultPolicy, OracleTimeout: cfg.OracleTimeout, Salt: salt, Log: log,
	}
	iss := &service.Issuance{Ledger: ledger, Oracle: orc, Store: st, FrontendURL: cfg.FrontendURL, IssuerLabel: label, OracleTimeout: cfg.OracleTimeout, Log: log}
	srv := &api.Server{
		Cfg: cfg, Log: log, Tokens: auth.NewValidator(cfg.OIDCIssuer, cfg.OIDCAudience, cfg.OIDCJWKSURL), Store: st,
		Verification: ver, Issuance: iss, Shares: &service.Shares{Store: st, Verifier: ver},
		Erasure: &service.Erasure{Ledger: ledger, Oracle: orc, Store: st, OracleTimeout: cfg.OracleTimeout}, Admin: service.NewAdmin(ledger, orc, st, cfg.KnownIssuers),
		TrustProxy: cfg.TrustProxy,
	}
	if cfg.DevAuth {
		dev, err := devauth.New(cfg.OIDCIssuer, cfg.OIDCAudience)
		if err != nil {
			return err
		}
		srv.Dev = dev
		fmt.Fprintln(os.Stderr, devauth.Warning(cfg.ListenAddr, cfg.OIDCIssuer, !cfg.FabricMock))
	}

	go reconcileLoop(ctx, log, iss, cfg)
	go anchorLoop(ctx, log, &service.Anchoring{Ledger: ledger, Store: st}, cfg.AnchorInterval)

	hs := &http.Server{
		Addr: cfg.ListenAddr, Handler: srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 4 * time.Minute, // issuance waits for the ledger commit
		IdleTimeout:  60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("listening", "addr", cfg.ListenAddr, "fabricMock", cfg.FabricMock, "oracleMock", cfg.OracleMock, "memoryStore", cfg.DatabaseURL == "")
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func waitFor(ctx context.Context, what string, ping func(context.Context) error) error {
	var err error
	for i := 0; i < 30; i++ {
		if err = ping(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return errors.New(what + " not reachable: " + err.Error())
}

// reconcileLoop finishes or fails outbox rows left behind by a crash. The
// first pass runs shortly after startup, before the normal stuck threshold.
func reconcileLoop(ctx context.Context, log *slog.Logger, iss *service.Issuance, cfg *config.Config) {
	pass := func(after time.Duration) {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		f, x, p, err := iss.Reconcile(rctx, after)
		if err != nil {
			log.Error("reconcile", "err", err)
		} else if f+x+p > 0 {
			log.Info("reconcile", "finished", f, "failed", x, "pending", p)
		}
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second):
	}
	pass(5 * time.Second)
	t := time.NewTicker(cfg.ReconcileInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pass(cfg.StuckAfter)
		}
	}
}

func anchorLoop(ctx context.Context, log *slog.Logger, a *service.Anchoring, every time.Duration) {
	if every <= 0 {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			actx, cancel := context.WithTimeout(ctx, time.Minute)
			done, err := a.Once(actx)
			cancel()
			switch {
			case err != nil:
				log.Warn("audit anchor failed", "err", err)
			case done:
				log.Info("audit log anchored")
			}
		}
	}
}

// bootstrapMock prepares the fake ledger the way the Regulator would on a real
// network: register issuers and the oracle's public key.
func bootstrapMock(ctx context.Context, log *slog.Logger, m *fabric.Mock, orc oracle.Client, issuers []string) {
	for _, msp := range issuers {
		if _, err := m.RegisterIssuer(ctx, msp); err != nil {
			log.Warn("mock bootstrap: register issuer", "msp", msp, "err", err)
		}
	}
	for i := 0; i < 30; i++ {
		keys, err := orc.Keys(ctx)
		if err == nil && len(keys) > 0 {
			for _, msp := range issuers {
				for _, k := range keys {
					if err := m.RegisterOracleKey(ctx, msp, k.KeyID, k.PublicKey); err != nil {
						log.Warn("mock bootstrap: register key", "msp", msp, "err", err)
					}
				}
			}
			log.Info("mock bootstrap done", "issuers", issuers, "oracleKeys", len(keys))
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
	log.Warn("mock bootstrap: oracle keys unavailable; register them via POST /admin/oracle-keys")
}

func seedSim(s *oracle.Sim) {
	for _, c := range []model.Claims{
		{Name: "Mahasiswa Uji Satu", NIM: "13521001", Program: "Teknik Informatika", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/000001"},
		{Name: "Mahasiswa Uji Dua", NIM: "13521002", Program: "Teknik Informatika", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/000002"},
		{Name: "Mahasiswa Uji Tiga", NIM: "13521003", Program: "Sistem dan Teknologi Informasi", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/000003"},
		{Name: "Alumni Uji Sepuluh", NIM: "13520010", Program: "Teknik Elektro", GraduationDate: "2021-10-02", CertificateNumber: "ITB/IJZ/2021/000010"},
		{Name: "Mahasiswa Uji B-Satu", NIM: "18221001", Program: "Manajemen", GraduationDate: "2025-08-20", CertificateNumber: "UNIVB/IJZ/2025/000001"},
	} {
		s.AddStudent(c)
	}
}
