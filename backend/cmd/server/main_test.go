package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

func TestHealthURL(t *testing.T) {
	for in, want := range map[string]string{
		":8080":          "http://127.0.0.1:8080/healthz",
		"0.0.0.0:9000":   "http://127.0.0.1:9000/healthz",
		"127.0.0.1:8080": "http://127.0.0.1:8080/healthz",
		"garbage":        "http://127.0.0.1:8080/healthz",
	} {
		if got := healthURL(in); got != want {
			t.Errorf("healthURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListenAddrFromEnv(t *testing.T) {
	t.Setenv("LISTEN_ADDR", "")
	t.Setenv("PORT", "")
	if got := listenAddrFromEnv(); got != ":8080" {
		t.Fatal(got)
	}
	t.Setenv("PORT", "9999")
	if got := listenAddrFromEnv(); got != ":9999" {
		t.Fatal(got)
	}
	t.Setenv("LISTEN_ADDR", ":7000")
	if got := listenAddrFromEnv(); got != ":7000" {
		t.Fatal(got)
	}
}

func TestHealthcheck(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer ok.Close()
	if err := healthcheck(ok.URL); err != nil {
		t.Fatalf("healthy server: %v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer bad.Close()
	if err := healthcheck(bad.URL); err == nil {
		t.Fatal("503 must be unhealthy")
	}
	bad.Close()
	if err := healthcheck(bad.URL); err == nil {
		t.Fatal("closed server must be unhealthy")
	}
}

func TestCheckEmptyDBForMock(t *testing.T) {
	ctx := context.Background()
	issuers := []string{"ITBMSP", "UnivBMSP"}

	st := store.NewMemory()
	if err := checkEmptyDBForMock(ctx, st, issuers); err != nil {
		t.Fatalf("empty database must pass: %v", err)
	}

	// An audit entry alone (a verification before the restart) is enough to refuse.
	if _, err := st.AppendAudit(ctx, "anonymous", "d1", "ITBMSP", "VALID", time.Now()); err != nil {
		t.Fatal(err)
	}
	err := checkEmptyDBForMock(ctx, st, issuers)
	if err == nil || !strings.Contains(err.Error(), "make demo-reset") {
		t.Fatalf("audit entries must be refused with a reset hint, got %v", err)
	}

	// So is a stored diploma.
	st2 := store.NewMemory()
	err = st2.CreateDraft(ctx, store.DraftInput{
		DiplomaID: "d2", IssuerMSP: "ITBMSP", Version: 1, Operation: store.OpIssue, DocumentHash: strings.Repeat("a", 64),
		PDF: []byte("%PDF"), Challenge: strings.Repeat("c", 64),
		Claims: model.Claims{Name: "A B", NIM: "123", Program: "P", GraduationDate: "2024-01-01", CertificateNumber: "C/1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := checkEmptyDBForMock(ctx, st2, issuers); err == nil {
		t.Fatal("a database holding a diploma must be refused")
	}
}

func TestRunRefusesDevAuthWithoutFabricMock(t *testing.T) {
	for k, v := range map[string]string{"DEV_AUTH": "1", "FABRIC_MOCK": "", "DATABASE_URL": "postgres://x/y", "ORACLE_API_KEY": "k", "ORACLE_MOCK": "", "LISTEN_ADDR": "127.0.0.1:0"} {
		t.Setenv(k, v)
	}
	t.Setenv("FABRIC_PEER_ENDPOINT_ITB", "localhost:7051")
	err := run(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "DEV_AUTH=1") || !strings.Contains(err.Error(), "FABRIC_MOCK=1") {
		t.Fatalf("run must refuse to start, got %v", err)
	}
}
