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

	// api key salah: 401 itu RejectedError tapi bukan hard error
	_, err = oracle.NewHTTPClient(srv.URL, "wrong", time.Second).Attest(ctx, req)
	var rej *oracle.RejectedError
	if !errors.As(err, &rej) || rej.Status != 401 || oracle.IsHardError(err) {
		t.Fatalf("401: %v", err)
	}
	// request ngaco: 400 itu hard
	req.Purpose = "BOGUS"
	if _, err = good.Attest(ctx, req); !oracle.IsHardError(err) {
		t.Fatalf("400: %v", err)
	}
	// oracle mati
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

func TestHTTPClientDeleteHolder(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := oracle.NewHTTPClient(srv.URL, "secret", time.Second)
	if err := c.DeleteHolder(context.Background(), "ITBMSP", "d-1"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != "DELETE" || gotPath != "/holders/ITBMSP/d-1" || gotAuth != "Bearer secret" {
		t.Fatalf("%s %s %q", gotMethod, gotPath, gotAuth)
	}
	// path di-escape, ga ditafsirin
	if err := c.DeleteHolder(context.Background(), "ITBMSP", "../x/y"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gotPath, "/x/") || !strings.HasPrefix(gotPath, "/holders/ITBMSP/") {
		t.Fatalf("path not escaped: %s", gotPath)
	}
}

func TestHTTPClientDeleteHolderErrorClasses(t *testing.T) {
	for status, wantUnavailable := range map[int]bool{400: false, 401: false, 500: true, 503: true} {
		s := status
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(s) }))
		err := oracle.NewHTTPClient(srv.URL, "k", time.Second).DeleteHolder(context.Background(), "ITBMSP", "d1")
		srv.Close()
		if err == nil || errors.Is(err, oracle.ErrUnavailable) != wantUnavailable {
			t.Errorf("%d: %v", s, err)
		}
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if err := oracle.NewHTTPClient(url, "k", time.Second).DeleteHolder(context.Background(), "ITBMSP", "d1"); !errors.Is(err, oracle.ErrUnavailable) {
		t.Fatalf("unreachable: %v", err)
	}
}

func TestSimDeleteHolder(t *testing.T) {
	sim := oracle.NewSim("k1")
	srv := httptest.NewServer(sim.Handler("secret"))
	defer srv.Close()
	c := oracle.NewHTTPClient(srv.URL, "secret", time.Second)
	if err := c.DeleteHolder(context.Background(), "ITBMSP", "never"); err != nil { // aman diulang
		t.Fatal(err)
	}
	if err := oracle.NewHTTPClient(srv.URL, "wrong", time.Second).DeleteHolder(context.Background(), "ITBMSP", "d1"); err == nil {
		t.Fatal("wrong key accepted")
	}
	sim.SetAvailable(false)
	if err := c.DeleteHolder(context.Background(), "ITBMSP", "d1"); !errors.Is(err, oracle.ErrUnavailable) {
		t.Fatalf("outage: %v", err)
	}
}
