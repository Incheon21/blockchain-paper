// Command oracle runs the diploma academic-status oracle.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Incheon21/blockchain-paper/oracle/config"
	"github.com/Incheon21/blockchain-paper/oracle/keys"
	"github.com/Incheon21/blockchain-paper/oracle/service"
	"github.com/Incheon21/blockchain-paper/oracle/siakad"
	"github.com/Incheon21/blockchain-paper/oracle/store"
)

func fatal(log *slog.Logger, msg string, err error) {
	log.Error(msg, "err", err)
	os.Exit(1)
}

// healthURL turns a listen address such as ":8090" into the local /healthz URL.
func healthURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://127.0.0.1:8090/healthz"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}

// healthcheck does one GET against /healthz. The distroless image has no shell,
// wget or curl, so the container healthcheck runs `/oracle -healthcheck`.
func healthcheck(url string) error {
	c := &http.Client{Timeout: 3 * time.Second}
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

func main() {
	hc := flag.Bool("healthcheck", false, "probe GET /healthz on ORACLE_ADDR and exit 0 (healthy) or 1")
	flag.Parse()
	if *hc {
		addr := os.Getenv("ORACLE_ADDR")
		if addr == "" {
			addr = ":8090"
		}
		if err := healthcheck(healthURL(addr)); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.FromEnv(os.Environ())
	if err != nil {
		fatal(log, "bad configuration", err)
	}
	priv, created, err := keys.Load(cfg.KeySeedB64, cfg.KeyFile)
	if err != nil {
		fatal(log, "signing key", err)
	}
	pub := base64.StdEncoding.EncodeToString([]byte(priv.Public().(ed25519.PublicKey)))
	if created {
		log.Warn("generated a new dev signing key", "file", cfg.KeyFile)
	}
	log.Info("oracle signing key", "keyId", cfg.KeyID, "publicKey", pub)

	st, err := store.Open(cfg.StoreFile, cfg.HolderKey)
	if err != nil {
		fatal(log, "store", err)
	}

	opt := service.Options{
		APIKey: cfg.APIKey, HolderKey: cfg.HolderKey, ClaimsKey: cfg.ClaimsKey,
		KeyID: cfg.KeyID, PrivateKey: priv, Issuers: cfg.Issuers, Store: st,
		TTL: cfg.TTL, MaxBodyBytes: cfg.MaxBodyBytes, Logger: log,
		Siakad: map[string]siakad.Client{},
	}
	if cfg.SiakadURL != "" {
		opt.Default = siakad.NewREST(cfg.SiakadURL, cfg.SiakadAPIKey, cfg.SiakadTimeout)
	}
	// SIAKAD_URL_<MSP> env names are upper-cased; match them to issuers.
	for _, iss := range cfg.Issuers {
		if u, ok := cfg.SiakadPerMSP[strings.ToUpper(iss)]; ok {
			opt.Siakad[iss] = siakad.NewREST(u, cfg.SiakadAPIKey, cfg.SiakadTimeout)
		}
	}
	srv, err := service.New(opt)
	if err != nil {
		fatal(log, "service", err)
	}

	hs := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		log.Info("oracle listening", "addr", cfg.Addr, "attestationTTL", cfg.TTL.String())
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fatal(log, "server failed", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = hs.Shutdown(ctx)
}
