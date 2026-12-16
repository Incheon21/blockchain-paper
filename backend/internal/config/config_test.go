package config

import "testing"

func env(m map[string]string) (func(string) string, func() []string) {
	var list []string
	for k, v := range m {
		list = append(list, k+"="+v)
	}
	return func(k string) string { return m[k] }, func() []string { return list }
}

func TestDefaultsAndPeers(t *testing.T) {
	g, e := env(map[string]string{
		"OIDC_ISSUER": "http://localhost:8180/realms/ijazah", "ORACLE_API_KEY": "k", "DATABASE_URL": "postgres://x", "PORT": "9999",
		"FABRIC_PEER_ENDPOINT_ITBMSP": "peer0.itb.local:7051", "FABRIC_PEER_ENDPOINT_REGULATORMSP": "peer0.regulator.local:8051",
		"FABRIC_PEER_ENDPOINT_UNIVB": "localhost:9051",
	})
	c, err := Load(g, e)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":9999" || c.FabricChannel != "diplomas" || c.FabricChaincode != "diploma-registry" || c.OIDCAudience != "backend" {
		t.Fatalf("%+v", c)
	}
	if c.FabricPeers["ITBMSP"] != "peer0.itb.local:7051" || c.FabricPeers["RegulatorMSP"] == "" || c.FabricPeers["UnivBMSP"] != "localhost:9051" {
		t.Fatalf("peers: %+v", c.FabricPeers)
	}
	if c.FabricDomains["UnivBMSP"] != "univb.local" || c.FabricTLSNames["UnivBMSP"] != "peer0.univb.local" {
		t.Fatalf("domains: %+v %+v", c.FabricDomains, c.FabricTLSNames)
	}
	if len(c.KnownIssuers) != 2 || c.KnownIssuers[0] != "ITBMSP" || c.KnownIssuers[1] != "UnivBMSP" {
		t.Fatalf("issuers: %v", c.KnownIssuers)
	}
	if len(c.CORSOrigins) != 1 || c.CORSOrigins[0] != "http://localhost:5173" {
		t.Fatalf("cors: %v", c.CORSOrigins)
	}
}

func TestValidateRejectsUnsafe(t *testing.T) {
	for name, m := range map[string]map[string]string{
		"no issuer":         {"ORACLE_API_KEY": "k", "DATABASE_URL": "x", "FABRIC_MOCK": "1"},
		"no database":       {"OIDC_ISSUER": "i", "ORACLE_API_KEY": "k", "FABRIC_PEER_ENDPOINT_ITB": "a:1"},
		"no peers":          {"OIDC_ISSUER": "i", "ORACLE_API_KEY": "k", "DATABASE_URL": "x"},
		"no oracle api key": {"OIDC_ISSUER": "i", "DATABASE_URL": "x", "FABRIC_MOCK": "1"},
	} {
		g, e := env(m)
		c, err := Load(g, e)
		if err != nil {
			t.Fatal(err)
		}
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	g, e := env(map[string]string{"OIDC_ISSUER": "i", "ORACLE_MOCK": "1", "FABRIC_MOCK": "1"})
	c, _ := Load(g, e)
	if err := c.Validate(); err != nil {
		t.Fatalf("full mock mode must validate: %v", err)
	}
	g, e = env(map[string]string{"AUDIT_ANCHOR_INTERVAL": "nonsense"})
	if _, err := Load(g, e); err == nil {
		t.Fatal("bad duration accepted")
	}
}

func TestMockRequireEmptyDB(t *testing.T) {
	g, e := env(map[string]string{"OIDC_ISSUER": "http://x", "FABRIC_MOCK": "1", "ORACLE_API_KEY": "k", "MOCK_REQUIRE_EMPTY_DB": "1"})
	c, err := Load(g, e)
	if err != nil || !c.MockRequireEmptyDB || !c.FabricMock {
		t.Fatalf("%v %+v", err, c)
	}
	g, e = env(map[string]string{"OIDC_ISSUER": "http://x", "FABRIC_MOCK": "1", "ORACLE_API_KEY": "k"})
	if c, _ = Load(g, e); c.MockRequireEmptyDB {
		t.Fatal("must default to off")
	}
}

func TestDevAuthRequiresFabricMock(t *testing.T) {
	g, e := env(map[string]string{"DEV_AUTH": "1", "ORACLE_API_KEY": "k", "DATABASE_URL": "postgres://x", "FABRIC_PEER_ENDPOINT_ITB": "a:1"})
	c, err := Load(g, e)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err == nil {
		t.Fatal("DEV_AUTH=1 without FABRIC_MOCK=1 must be refused, even with a database and peers configured")
	}
	g, e = env(map[string]string{"DEV_AUTH": "1", "FABRIC_MOCK": "1", "ORACLE_API_KEY": "k"})
	c, _ = Load(g, e)
	if err := c.Validate(); err != nil || !c.DevAuth {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestDevAuthDefaultsAndOff(t *testing.T) {
	g, e := env(map[string]string{"DEV_AUTH": "1", "FABRIC_MOCK": "1", "ORACLE_API_KEY": "k", "LISTEN_ADDR": "127.0.0.1:9090"})
	c, _ := Load(g, e)
	if c.OIDCIssuer != "http://localhost:8080/dev" || c.OIDCJWKSURL != "http://127.0.0.1:9090/dev/jwks" || c.OIDCAudience != "backend" {
		t.Fatalf("defaults: %q %q %q", c.OIDCIssuer, c.OIDCJWKSURL, c.OIDCAudience)
	}
	g, e = env(map[string]string{"DEV_AUTH": "1", "FABRIC_MOCK": "1", "OIDC_ISSUER": "http://x/dev", "OIDC_JWKS_URL": "http://y/j", "PORT": "7000"})
	if c, _ = Load(g, e); c.OIDCIssuer != "http://x/dev" || c.OIDCJWKSURL != "http://y/j" {
		t.Fatalf("explicit values must win: %q %q", c.OIDCIssuer, c.OIDCJWKSURL)
	}
	g, e = env(map[string]string{"DEV_AUTH": "1", "FABRIC_MOCK": "1", "PORT": "7000"})
	if c, _ = Load(g, e); c.OIDCJWKSURL != "http://127.0.0.1:7000/dev/jwks" {
		t.Fatalf("jwks default follows the port: %q", c.OIDCJWKSURL)
	}
	// Without DEV_AUTH nothing changes: no defaults, issuer still required, flag off (also for odd values).
	for _, v := range []string{"", "0", "true", "yes"} {
		g, e = env(map[string]string{"DEV_AUTH": v, "FABRIC_MOCK": "1", "ORACLE_API_KEY": "k"})
		c, _ = Load(g, e)
		if c.DevAuth || c.OIDCIssuer != "" || c.OIDCJWKSURL != "" || c.Validate() == nil {
			t.Fatalf("DEV_AUTH=%q leaked defaults: %+v", v, c)
		}
	}
}

func TestDevAuthRealLedgerNeedsExplicitAckAndLoopback(t *testing.T) {
	base := map[string]string{"DEV_AUTH": "1", "ORACLE_API_KEY": "k", "ALLOW_MEMORY_STORE": "1", "FABRIC_PEER_ENDPOINT_ITB": "a:1"}
	with := func(extra map[string]string) error {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		g, e := env(m)
		c, err := Load(g, e)
		if err != nil {
			t.Fatal(err)
		}
		return c.Validate()
	}
	ack := DevAuthRealLedgerAck
	if err := with(map[string]string{"DEV_AUTH_REAL_LEDGER": ack, "LISTEN_ADDR": "127.0.0.1:8080"}); err != nil {
		t.Fatalf("acknowledged loopback run must be allowed: %v", err)
	}
	if err := with(map[string]string{"DEV_AUTH_REAL_LEDGER": ack, "LISTEN_ADDR": "localhost:8080"}); err != nil {
		t.Fatalf("localhost must count as loopback: %v", err)
	}
	for name, extra := range map[string]map[string]string{
		"no ack":              {"LISTEN_ADDR": "127.0.0.1:8080"},
		"wrong ack":           {"DEV_AUTH_REAL_LEDGER": "1", "LISTEN_ADDR": "127.0.0.1:8080"},
		"all interfaces":      {"DEV_AUTH_REAL_LEDGER": ack, "LISTEN_ADDR": ":8080"},
		"wildcard v4":         {"DEV_AUTH_REAL_LEDGER": ack, "LISTEN_ADDR": "0.0.0.0:8080"},
		"lan address":         {"DEV_AUTH_REAL_LEDGER": ack, "LISTEN_ADDR": "192.168.1.10:8080"},
		"ack without DEVAUTH": {"DEV_AUTH": "", "DEV_AUTH_REAL_LEDGER": ack, "LISTEN_ADDR": "127.0.0.1:8080"},
	} {
		err := with(extra)
		if name == "ack without DEVAUTH" {
			// Without DEV_AUTH the override does nothing, and an OIDC issuer is required as before.
			if err == nil {
				t.Fatalf("%s: OIDC_ISSUER is still required without DEV_AUTH", name)
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s must be refused", name)
		}
	}
}

func TestIsLoopbackListen(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080": true, "[::1]:8080": true, "localhost:1": true,
		":8080": false, "0.0.0.0:8080": false, "[::]:8080": false, "10.0.0.5:8080": false, "8080": false, "": false,
	} {
		if got := IsLoopbackListen(addr); got != want {
			t.Errorf("IsLoopbackListen(%q) = %v, want %v", addr, got, want)
		}
	}
}
