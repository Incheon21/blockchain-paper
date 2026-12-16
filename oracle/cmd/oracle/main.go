// Command oracle runs the diploma academic-status oracle.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"log/slog"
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

func main() {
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
