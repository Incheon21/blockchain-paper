package main

import (
	"os"
	"path/filepath"
	"testing"
)

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestTLSFromEnv(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	key, cert, ca := write("k", "KEY"), write("c", "CERT"), write("ca", "CA")

	if p, err := tlsFromEnv(envMap(map[string]string{"CHAINCODE_TLS_DISABLED": "true"})); err != nil || !p.Disabled {
		t.Fatalf("disabled: %+v, %v", p, err)
	}
	if _, err := tlsFromEnv(envMap(nil)); err == nil {
		t.Fatal("TLS must not silently turn off when nothing is configured")
	}
	if _, err := tlsFromEnv(envMap(map[string]string{"CHAINCODE_TLS_KEY_FILE": key})); err == nil {
		t.Fatal("accepted a key without a certificate")
	}
	p, err := tlsFromEnv(envMap(map[string]string{
		"CHAINCODE_TLS_KEY_FILE": key, "CHAINCODE_TLS_CERT_FILE": cert, "CHAINCODE_CLIENT_CA_CERT_FILE": ca}))
	if err != nil || p.Disabled || string(p.Key) != "KEY" || string(p.Cert) != "CERT" || string(p.ClientCACerts) != "CA" {
		t.Fatalf("mtls: %+v, %v", p, err)
	}
	if _, err := tlsFromEnv(envMap(map[string]string{"CHAINCODE_TLS_KEY_FILE": key, "CHAINCODE_TLS_CERT_FILE": filepath.Join(dir, "missing")})); err == nil {
		t.Fatal("accepted a missing file")
	}
}
