// Package config loads backend settings from environment variables. Names
// follow contracts/identities.md. No secret has a built-in default.
package config

import (
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime setting of the backend.
type Config struct {
	ListenAddr   string
	FrontendURL  string
	CORSOrigins  []string
	DatabaseURL  string
	OIDCIssuer   string
	OIDCJWKSURL  string
	OIDCAudience string
	// DevAuth (DEV_AUTH=1) mounts /dev/jwks, /dev/users and /dev/token and signs tokens locally
	// instead of using Keycloak. Native demo only; Validate requires FABRIC_MOCK=1.
	DevAuth bool
	// DevAuthRealLedger lets DEV_AUTH run in front of a REAL Fabric ledger on one machine (video demo,
	// local development). It needs the exact acknowledgement string in DEV_AUTH_REAL_LEDGER and a
	// loopback-only LISTEN_ADDR (127.0.0.1 or localhost), so the passwordless login cannot be reached
	// from the network.
	DevAuthRealLedger bool

	OracleURL    string
	OracleAPIKey string
	OracleMock   bool

	FabricMock      bool
	FabricCryptoDir string
	FabricChannel   string
	FabricChaincode string
	// FabricPeers maps MSP ID (for example ITBMSP) to host:port.
	FabricPeers map[string]string
	// FabricTLSNames maps MSP ID to the TLS server name override.
	FabricTLSNames map[string]string
	// FabricDomains maps MSP ID to the org domain used in the crypto layout.
	FabricDomains map[string]string
	// ReaderMSP is the org whose reader identity serves public verification.
	ReaderMSP string

	AuditSalt      string
	AnchorInterval time.Duration

	RateLimitPerMinute int
	MaxBodyBytes       int64
	ReconcileInterval  time.Duration
	StuckAfter         time.Duration
	ChallengeTTL       time.Duration
	OracleTimeout      time.Duration
	AllowMemoryStore   bool
	// MockRequireEmptyDB makes the backend refuse to start when FABRIC_MOCK=1 and the
	// database already holds diplomas or audit entries: the fake ledger is empty after a
	// restart, so such a database would silently disagree with it. Set by the demo stack.
	MockRequireEmptyDB bool
	// KnownIssuers lists issuer MSPs the admin views ask the ledger about.
	KnownIssuers []string
	// TrustProxy makes the rate limiter trust X-Forwarded-For.
	TrustProxy bool
}

// knownOrgs lists organizations from contracts/identities.md. Extra orgs can be
// added by setting FABRIC_PEER_ENDPOINT_<ORG> and FABRIC_ORG_<ORG>_MSP.
var knownOrgs = []struct{ Key, MSP, Domain string }{
	{"ITB", "ITBMSP", "itb.local"},
	{"REGULATOR", "RegulatorMSP", "regulator.local"},
	{"UNIVB", "UnivBMSP", "univb.local"},
}

// Load reads the environment. getenv and environ are injectable for tests.
func Load(getenv func(string) string, environ func() []string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if environ == nil {
		environ = os.Environ
	}
	str := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	c := &Config{
		ListenAddr:         str("LISTEN_ADDR", ":"+str("PORT", "8080")),
		FrontendURL:        strings.TrimRight(str("FRONTEND_URL", "http://localhost:5173"), "/"),
		DatabaseURL:        str("DATABASE_URL", ""),
		OIDCIssuer:         str("OIDC_ISSUER", ""),
		OIDCJWKSURL:        str("OIDC_JWKS_URL", ""),
		OIDCAudience:       str("OIDC_AUDIENCE", "backend"),
		OracleURL:          strings.TrimRight(str("ORACLE_URL", "http://localhost:8090"), "/"),
		OracleAPIKey:       str("ORACLE_API_KEY", ""),
		OracleMock:         str("ORACLE_MOCK", "") == "1",
		FabricMock:         str("FABRIC_MOCK", "") == "1",
		FabricCryptoDir:    str("FABRIC_CRYPTO_DIR", "network/organizations"),
		FabricChannel:      str("FABRIC_CHANNEL", "diplomas"),
		FabricChaincode:    str("FABRIC_CHAINCODE", "diploma-registry"),
		ReaderMSP:          str("FABRIC_READER_MSP", "ITBMSP"),
		AuditSalt:          str("AUDIT_SALT", ""),
		FabricPeers:        map[string]string{},
		FabricTLSNames:     map[string]string{},
		FabricDomains:      map[string]string{},
		AllowMemoryStore:   str("ALLOW_MEMORY_STORE", "") == "1",
		MockRequireEmptyDB: str("MOCK_REQUIRE_EMPTY_DB", "") == "1",
	}
	c.DevAuth = str("DEV_AUTH", "") == "1"
	c.DevAuthRealLedger = str("DEV_AUTH_REAL_LEDGER", "") == DevAuthRealLedgerAck
	if c.DevAuth {
		// Defaults that only exist under DEV_AUTH: the local issuer and its own JWKS endpoint.
		if c.OIDCIssuer == "" {
			c.OIDCIssuer = "http://localhost:8080/dev"
		}
		if c.OIDCJWKSURL == "" {
			c.OIDCJWKSURL = "http://" + loopbackHostPort(c.ListenAddr) + "/dev/jwks"
		}
	}
	c.CORSOrigins = splitList(str("CORS_ORIGINS", "http://localhost:5173"))
	var err error
	dur := func(k, def string) time.Duration {
		d, e := time.ParseDuration(str(k, def))
		if e != nil && err == nil {
			err = fmt.Errorf("%s: %w", k, e)
		}
		return d
	}
	num := func(k string, def int) int {
		n, e := strconv.Atoi(str(k, strconv.Itoa(def)))
		if e != nil && err == nil {
			err = fmt.Errorf("%s: %w", k, e)
		}
		return n
	}
	c.AnchorInterval = dur("AUDIT_ANCHOR_INTERVAL", "10m")
	c.ReconcileInterval = dur("RECONCILE_INTERVAL", "30s")
	c.StuckAfter = dur("OUTBOX_STUCK_AFTER", "2m")
	c.ChallengeTTL = dur("CHALLENGE_TTL", "2m")
	c.OracleTimeout = dur("ORACLE_TIMEOUT", "10s")
	c.RateLimitPerMinute = num("RATE_LIMIT_PER_MINUTE", 60)
	c.MaxBodyBytes = int64(num("MAX_BODY_BYTES", 1<<20))
	if err != nil {
		return nil, err
	}
	c.TrustProxy = str("TRUST_PROXY", "") == "1"
	const prefix = "FABRIC_PEER_ENDPOINT_"
	for _, kv := range environ() {
		name, ep, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, prefix) || strings.TrimSpace(ep) == "" {
			continue
		}
		msp, domain := resolveOrg(strings.TrimPrefix(name, prefix))
		c.FabricPeers[msp] = strings.TrimSpace(ep)
		c.FabricDomains[msp] = domain
		c.FabricTLSNames[msp] = str("FABRIC_TLS_NAME_"+strings.ToUpper(strings.TrimSuffix(strings.ToUpper(msp), "MSP")), "peer0."+domain)
	}
	c.KnownIssuers = splitList(str("KNOWN_ISSUER_MSPS", ""))
	if len(c.KnownIssuers) == 0 {
		for msp := range c.FabricPeers {
			if msp != "RegulatorMSP" {
				c.KnownIssuers = append(c.KnownIssuers, msp)
			}
		}
		if len(c.KnownIssuers) == 0 {
			c.KnownIssuers = []string{"ITBMSP", "UnivBMSP"}
		}
		sort.Strings(c.KnownIssuers)
	}
	return c, nil
}

// resolveOrg maps the suffix of FABRIC_PEER_ENDPOINT_<X> (ITB, ITBMSP,
// REGULATORMSP, ...) to an MSP ID and an org domain.
func resolveOrg(suffix string) (msp, domain string) {
	key := strings.TrimSuffix(strings.ToUpper(suffix), "MSP")
	for _, o := range knownOrgs {
		if o.Key == key {
			return o.MSP, o.Domain
		}
	}
	return key + "MSP", strings.ToLower(key) + ".local"
}

// Validate rejects unsafe or incomplete configuration.
func (c *Config) Validate() error {
	if c.DevAuth && !c.FabricMock {
		if !c.DevAuthRealLedger {
			return fmt.Errorf("DEV_AUTH=1 is allowed only together with FABRIC_MOCK=1: it issues tokens without passwords and must never sit in front of a real ledger (local single-machine demos can opt in with DEV_AUTH_REAL_LEDGER=%s and a loopback LISTEN_ADDR)", DevAuthRealLedgerAck)
		}
		if !IsLoopbackListen(c.ListenAddr) {
			return fmt.Errorf("DEV_AUTH with a real ledger requires LISTEN_ADDR bound to loopback (for example 127.0.0.1:8080), got %q", c.ListenAddr)
		}
	}
	if c.OIDCIssuer == "" {
		return fmt.Errorf("OIDC_ISSUER is required")
	}
	if c.DatabaseURL == "" && !(c.AllowMemoryStore || c.FabricMock) {
		return fmt.Errorf("DATABASE_URL is required (in-memory store only with FABRIC_MOCK=1 or ALLOW_MEMORY_STORE=1)")
	}
	if !c.FabricMock && len(c.FabricPeers) == 0 {
		return fmt.Errorf("set FABRIC_PEER_ENDPOINT_<ORG> or FABRIC_MOCK=1")
	}
	if !c.OracleMock && c.OracleAPIKey == "" {
		return fmt.Errorf("ORACLE_API_KEY is required unless ORACLE_MOCK=1")
	}
	return nil
}

// loopbackHostPort turns a listen address (":8080", "0.0.0.0:8080", "127.0.0.1:9") into a host:port
// this process can dial on the local machine.
// DevAuthRealLedgerAck is the exact value DEV_AUTH_REAL_LEDGER must carry to run the passwordless
// login in front of a real ledger. It is deliberately long so it is never set by accident.
const DevAuthRealLedgerAck = "I_UNDERSTAND_THERE_ARE_NO_PASSWORDS"

// IsLoopbackListen reports whether a listen address is explicitly bound to the loopback interface.
// An empty host (":8080") or a wildcard binds every interface and does not qualify.
func IsLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil || host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func loopbackHostPort(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "127.0.0.1:8080"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
