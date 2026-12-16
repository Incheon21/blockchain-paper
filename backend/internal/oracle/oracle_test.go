package oracle_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
)

func TestHTTPClientAgainstSim(t *testing.T) {
	sim := oracle.NewSim("k1")
	srv := httptest.NewServer(sim.Handler("secret"))
	defer srv.Close()
	ctx := context.Background()
	good := oracle.NewHTTPClient(srv.URL, "secret", time.Second)

	keys, err := good.Keys(ctx)
	if err != nil || len(keys) != 1 || keys[0].KeyID != "k1" || keys[0].PublicKey != sim.PublicKey() {
		t.Fatalf("keys: %+v %v", keys, err)
	}
	ch, _ := attestation.NewChallenge()
	req := oracle.Request{Purpose: "VERIFY", IssuerMSP: "ITBMSP", DiplomaID: "d1", DocumentDigest: strings.Repeat("a", 64), Challenge: ch}
	resp, err := good.Attest(ctx, req)
	if err != nil || len(resp.Envelope) == 0 || resp.AcademicStatus != "NO_RECORD" {
		t.Fatalf("attest: %+v %v", resp, err)
	}

	// Wrong API key: 401 is a RejectedError but not a "hard" error (operational).
	_, err = oracle.NewHTTPClient(srv.URL, "wrong", time.Second).Attest(ctx, req)
	var rej *oracle.RejectedError
	if !errors.As(err, &rej) || rej.Status != 401 || oracle.IsHardError(err) {
		t.Fatalf("401: %v", err)
	}
	// Malformed request: 400 is hard.
	req.Purpose = "BOGUS"
	if _, err = good.Attest(ctx, req); !oracle.IsHardError(err) {
		t.Fatalf("400: %v", err)
	}
	// Outage.
	sim.SetAvailable(false)
	req.Purpose = "VERIFY"
	if _, err = good.Attest(ctx, req); !errors.Is(err, oracle.ErrUnavailable) || oracle.IsHardError(err) {
		t.Fatalf("503: %v", err)
	}
	srv.Close()
	if _, err = good.Attest(ctx, req); !errors.Is(err, oracle.ErrUnavailable) {
		t.Fatalf("closed: %v", err)
	}
}

func TestHTTPClientStatusClasses(t *testing.T) {
	for status, hard := range map[int]bool{400: true, 401: false, 409: true, 413: true, 422: true, 500: false, 502: false, 503: false} {
		s := status
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(s) }))
		_, err := oracle.NewHTTPClient(srv.URL, "k", time.Second).Attest(context.Background(), oracle.Request{Purpose: "VERIFY"})
		srv.Close()
		if err == nil || oracle.IsHardError(err) != hard {
			t.Errorf("status %d: hard=%v err=%v", s, oracle.IsHardError(err), err)
		}
	}
}

func TestEmptyEnvelopeIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"academicStatus":"GRADUATED"}`)) }))
	defer srv.Close()
	if _, err := oracle.NewHTTPClient(srv.URL, "k", time.Second).Attest(context.Background(), oracle.Request{Purpose: "VERIFY"}); !errors.Is(err, oracle.ErrUnavailable) {
		t.Fatalf("%v", err)
	}
}
