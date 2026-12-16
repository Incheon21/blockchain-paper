package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthURL(t *testing.T) {
	for in, want := range map[string]string{
		":8091":          "http://127.0.0.1:8091/healthz",
		"0.0.0.0:9000":   "http://127.0.0.1:9000/healthz",
		"127.0.0.1:8091": "http://127.0.0.1:8091/healthz",
		"garbage":        "http://127.0.0.1:8091/healthz",
	} {
		if got := healthURL(in); got != want {
			t.Errorf("healthURL(%q) = %q, want %q", in, got, want)
		}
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

func TestDemoPanelGate(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "": false, "0": false, "true": false, "yes": false, " 1": false} {
		if got := demoPanelEnabled(v); got != want {
			t.Errorf("demoPanelEnabled(%q) = %v, want %v", v, got, want)
		}
	}
}
