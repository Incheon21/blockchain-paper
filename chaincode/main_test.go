package main

import (
	"encoding/json"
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

// TestCollectionsConfig checks the private data collection definitions: members,
// member-only access, and the collection-level endorsement policy that requires
// the issuer's own peer and the Regulator's peer.
func TestCollectionsConfig(t *testing.T) {
	raw, err := os.ReadFile("collections_config.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg []struct {
		Name              string `json:"name"`
		Policy            string `json:"policy"`
		BlockToLive       uint64 `json:"blockToLive"`
		MemberOnlyRead    bool   `json:"memberOnlyRead"`
		MemberOnlyWrite   bool   `json:"memberOnlyWrite"`
		EndorsementPolicy *struct {
			SignaturePolicy string `json:"signaturePolicy"`
			ChannelConfig   string `json:"channelConfigPolicy"`
		} `json:"endorsementPolicy"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"holders_ITBMSP":   {"OR('ITBMSP.member', 'RegulatorMSP.member')", "AND('ITBMSP.peer', 'RegulatorMSP.peer')"},
		"holders_UnivBMSP": {"OR('UnivBMSP.member', 'RegulatorMSP.member')", "AND('UnivBMSP.peer', 'RegulatorMSP.peer')"},
	}
	if len(cfg) != len(want) {
		t.Fatalf("expected %d collections, got %d", len(want), len(cfg))
	}
	for _, c := range cfg {
		w, ok := want[c.Name]
		if !ok {
			t.Fatalf("unexpected collection %q", c.Name)
		}
		if c.Policy != w[0] {
			t.Errorf("%s members: %q", c.Name, c.Policy)
		}
		if c.EndorsementPolicy == nil || c.EndorsementPolicy.SignaturePolicy != w[1] || c.EndorsementPolicy.ChannelConfig != "" {
			t.Errorf("%s endorsementPolicy: %+v", c.Name, c.EndorsementPolicy)
		}
		if !c.MemberOnlyRead || !c.MemberOnlyWrite || c.BlockToLive != 0 {
			t.Errorf("%s access settings: %+v", c.Name, c)
		}
	}
}
