// Command demoseed prepares the demo stack: it logs in through the Keycloak token
// endpoint with the demo-only client (direct access grants exist ONLY in the demo
// realm), then drives the real backend REST API to create a small set of diplomas
// in every lifecycle state, and writes the PDFs plus a README with the expected
// verdicts to a folder a human can pick files from.
//
// DEMO ONLY. The passwords below are the dev passwords of infra/keycloak/realm-ijazah.json.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"
)

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	c := Config{}
	flag.StringVar(&c.Backend, "backend", getenv("BACKEND_URL", "http://backend:8080"), "backend base URL (without /api/v1)")
	flag.StringVar(&c.Keycloak, "keycloak", getenv("KEYCLOAK_URL", "http://keycloak:8180"), "Keycloak base URL reachable from this container")
	flag.StringVar(&c.TokenHost, "token-host", getenv("KEYCLOAK_PUBLIC_HOST", "localhost:8180"), "Host header sent to Keycloak so the token issuer is the public one (empty: none)")
	flag.StringVar(&c.Realm, "realm", getenv("KEYCLOAK_REALM", "ijazah"), "Keycloak realm")
	flag.StringVar(&c.ClientID, "client", getenv("KEYCLOAK_DEMO_CLIENT", "demo-seed"), "demo-only Keycloak client with direct access grants")
	flag.StringVar(&c.Siakad, "siakad", getenv("SIAKAD_URL", "http://siakad-mock:8091"), "SIAKAD mock base URL")
	flag.StringVar(&c.SiakadKey, "siakad-key", os.Getenv("SIAKAD_API_KEY"), "SIAKAD API key")
	flag.StringVar(&c.OutDir, "out", getenv("DEMO_SAMPLES_DIR", "/samples"), "folder the sample PDFs and README.txt are written to")
	flag.StringVar(&c.FrontendURL, "frontend", getenv("FRONTEND_URL", "http://localhost:5173"), "public frontend URL printed in README.txt")
	flag.BoolVar(&c.DevAuth, "dev-auth", false, "native demo: get tokens from the backend's POST /dev/token (DEV_AUTH=1) instead of Keycloak")
	flag.DurationVar(&c.Wait, "wait", 4*time.Minute, "how long to wait for the backend and Keycloak")
	flag.Parse()

	log.SetFlags(0)
	log.SetPrefix("[demo-seed] ")
	ctx, cancel := context.WithTimeout(context.Background(), c.Wait+10*time.Minute)
	defer cancel()
	switch err := Run(ctx, c, log.Printf); {
	case err == nil:
	default:
		fmt.Fprintln(os.Stderr, "[demo-seed] GAGAL:", err)
		os.Exit(exitCode(err))
	}
}
