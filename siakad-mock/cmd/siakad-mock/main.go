// Command siakad-mock runs the synthetic SIAKAD server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Incheon21/blockchain-paper/siakad-mock/mockserver"
)

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	key := os.Getenv("SIAKAD_API_KEY")
	if key == "" {
		log.Error("SIAKAD_API_KEY is required")
		os.Exit(1)
	}
	srv, err := mockserver.New(mockserver.Config{
		APIKey:      key,
		SeedPath:    getenv("SIAKAD_SEED_FILE", "data/students.json"),
		Institution: os.Getenv("SIAKAD_INSTITUTION"),
		Logger:      log,
	})
	if err != nil {
		log.Error("init failed", "err", err)
		os.Exit(1)
	}
	hs := &http.Server{
		Addr:              getenv("SIAKAD_ADDR", ":8091"),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		log.Info("siakad-mock listening", "addr", hs.Addr)
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = hs.Shutdown(ctx)
}
