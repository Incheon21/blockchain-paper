package config

import (
	"strings"
	"testing"
	"time"
)

func env(extra ...string) []string {
	base := []string{
		"ORACLE_API_KEY=oracle-key", "ORACLE_HOLDER_KEY=holder-key-0123456789", "ORACLE_CLAIMS_KEY=claims-key-0123456789",
		"SIAKAD_URL=http://localhost:8091", "SIAKAD_API_KEY=sk", "ORACLE_DATA_DIR=/var/lib/oracle-test",
	}
	return append(base, extra...)
}

func TestDefaults(t *testing.T) {
	c, err := FromEnv(env())
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":8090" || c.TTL != 2*time.Minute || c.KeyID != "oracle-key-1" || c.MaxBodyBytes != 16<<10 {
		t.Fatalf("%+v", c)
	}
	if c.KeyFile != "/var/lib/oracle-test/oracle-ed25519.key" || c.StoreFile != "/var/lib/oracle-test/diplomas.json" {
		t.Fatalf("paths %q %q", c.KeyFile, c.StoreFile)
	}
	if len(c.Issuers) != 2 {
		t.Fatalf("issuers %v", c.Issuers)
	}
}

func TestOverrides(t *testing.T) {
	c, err := FromEnv(env("ORACLE_ATTESTATION_TTL=90s", "ORACLE_ISSUERS=ITBMSP", "SIAKAD_URL_UNIVBMSP=http://b:1", "ORACLE_ADDR=:9000"))
	if err != nil {
		t.Fatal(err)
	}
	if c.TTL != 90*time.Second || c.Addr != ":9000" || c.SiakadPerMSP["UNIVBMSP"] != "http://b:1" || len(c.Issuers) != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestInvalid(t *testing.T) {
	tests := map[string][]string{
		"no api key":      {"ORACLE_API_KEY="},
		"short holder":    {"ORACLE_HOLDER_KEY=short"},
		"short claims":    {"ORACLE_CLAIMS_KEY=short"},
		"same keys":       {"ORACLE_CLAIMS_KEY=holder-key-0123456789"},
		"no siakad url":   {"SIAKAD_URL="},
		"no siakad key":   {"SIAKAD_API_KEY="},
		"ttl too long":    {"ORACLE_ATTESTATION_TTL=10m"},
		"ttl zero":        {"ORACLE_ATTESTATION_TTL=0s"},
		"ttl garbage":     {"ORACLE_ATTESTATION_TTL=soon"},
		"tiny body limit": {"ORACLE_MAX_BODY_BYTES=10"},
	}
	for name, over := range tests {
		t.Run(name, func(t *testing.T) {
			// Later entries win because the map is built in order.
			if _, err := FromEnv(env(over...)); err == nil {
				t.Fatal("accepted")
			} else if strings.Contains(err.Error(), "holder-key-0123456789") {
				t.Fatal("error leaks secret")
			}
		})
	}
}
