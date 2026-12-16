// Command siakad-mock runs the synthetic SIAKAD server.
package main

import (
	"context"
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

	"github.com/Incheon21/blockchain-paper/siakad-mock/mockserver"
)

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// healthURL turns a listen address such as ":8091" into the local /healthz URL.
func healthURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://127.0.0.1:8091/healthz"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}

// healthcheck does one GET against /healthz. The distroless image has no shell,
// wget or curl, so the container healthcheck runs `/siakad-mock -healthcheck`.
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

// demoPanelEnabled is the gate for GET /demo: only the literal value "1" enables it.
func demoPanelEnabled(v string) bool { return v == "1" }

func main() {
	hc := flag.Bool("healthcheck", false, "probe GET /healthz on SIAKAD_ADDR and exit 0 (healthy) or 1")
	flag.Parse()
	if *hc {
		if err := healthcheck(healthURL(getenv("SIAKAD_ADDR", ":8091"))); err != nil {
			fmt.Fprintln(os.Stderr, "unhealthy:", err)
			os.Exit(1)
		}
		return
	}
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
		DemoPanel:   demoPanelEnabled(os.Getenv("SIAKAD_DEMO_PANEL")),
		DemoOrigins: splitList(os.Getenv("SIAKAD_DEMO_CORS_ORIGINS")),
		Logger:      log,
	})
	if err != nil {
		log.Error("init failed", "err", err)
		os.Exit(1)
	}
	if demoPanelEnabled(os.Getenv("SIAKAD_DEMO_PANEL")) {
		log.Warn("SIAKAD_DEMO_PANEL=1: GET /demo serves the API key to anyone; demo stacks only")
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

// splitList splits a comma separated list and drops empty items.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
