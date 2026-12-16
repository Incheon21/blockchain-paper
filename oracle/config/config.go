// Package config reads the oracle's configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the oracle's runtime configuration.
type Config struct {
	Addr         string
	APIKey       string
	HolderKey    []byte
	ClaimsKey    []byte
	KeyID        string
	KeySeedB64   string // optional, overrides KeyFile
	KeyFile      string
	StoreFile    string
	Issuers      []string // issuer MSPs the oracle signs for
	TTL          time.Duration
	MaxBodyBytes int64

	SiakadURL     string            // default endpoint
	SiakadAPIKey  string            // default key
	SiakadPerMSP  map[string]string // issuerMSP -> endpoint override
	SiakadTimeout time.Duration
}

const minSecret = 16

// FromEnv builds a Config from environ in os.Environ() form.
func FromEnv(environ []string) (Config, error) {
	env := make(map[string]string, len(environ))
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	getenv := func(k string) string { return env[k] }
	def := func(k, d string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return d
	}
	c := Config{
		Addr:          def("ORACLE_ADDR", ":8090"),
		APIKey:        getenv("ORACLE_API_KEY"),
		HolderKey:     []byte(getenv("ORACLE_HOLDER_KEY")),
		ClaimsKey:     []byte(getenv("ORACLE_CLAIMS_KEY")),
		KeyID:         def("ORACLE_KEY_ID", "oracle-key-1"),
		KeySeedB64:    getenv("ORACLE_ED25519_SEED"),
		SiakadURL:     getenv("SIAKAD_URL"),
		SiakadAPIKey:  getenv("SIAKAD_API_KEY"),
		SiakadPerMSP:  map[string]string{},
		TTL:           2 * time.Minute,
		MaxBodyBytes:  16 << 10,
		SiakadTimeout: 5 * time.Second,
	}
	for _, m := range strings.Split(def("ORACLE_ISSUERS", "ITBMSP,UnivBMSP"), ",") {
		if m = strings.TrimSpace(m); m != "" {
			c.Issuers = append(c.Issuers, m)
		}
	}
	// Dev state lives outside the repository by default.
	dataDir := getenv("ORACLE_DATA_DIR")
	if dataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return c, errors.New("config: set ORACLE_DATA_DIR")
		}
		dataDir = filepath.Join(base, "diploma-oracle")
	}
	c.KeyFile = def("ORACLE_KEY_FILE", filepath.Join(dataDir, "oracle-ed25519.key"))
	c.StoreFile = def("ORACLE_STORE_FILE", filepath.Join(dataDir, "diplomas.json"))

	var err error
	if v := getenv("ORACLE_ATTESTATION_TTL"); v != "" {
		if c.TTL, err = time.ParseDuration(v); err != nil || c.TTL <= 0 || c.TTL > 4*time.Minute {
			return c, errors.New("config: ORACLE_ATTESTATION_TTL must be a duration in (0, 4m] (chaincode MaxAge is 5m)")
		}
	}
	if v := getenv("SIAKAD_TIMEOUT"); v != "" {
		if c.SiakadTimeout, err = time.ParseDuration(v); err != nil || c.SiakadTimeout <= 0 {
			return c, errors.New("config: bad SIAKAD_TIMEOUT")
		}
	}
	if v := getenv("ORACLE_MAX_BODY_BYTES"); v != "" {
		if c.MaxBodyBytes, err = strconv.ParseInt(v, 10, 64); err != nil || c.MaxBodyBytes < 1024 {
			return c, errors.New("config: bad ORACLE_MAX_BODY_BYTES")
		}
	}
	for k, v := range env {
		if strings.HasPrefix(k, "SIAKAD_URL_") && v != "" {
			c.SiakadPerMSP[strings.ToUpper(strings.TrimPrefix(k, "SIAKAD_URL_"))] = v
		}
	}
	return c, c.validate()
}

func (c Config) validate() error {
	switch {
	case c.APIKey == "":
		return errors.New("config: ORACLE_API_KEY is required")
	case len(c.HolderKey) < minSecret:
		return fmt.Errorf("config: ORACLE_HOLDER_KEY must be at least %d bytes", minSecret)
	case len(c.ClaimsKey) < minSecret:
		return fmt.Errorf("config: ORACLE_CLAIMS_KEY must be at least %d bytes", minSecret)
	case string(c.HolderKey) == string(c.ClaimsKey):
		return errors.New("config: ORACLE_HOLDER_KEY and ORACLE_CLAIMS_KEY must differ")
	case c.SiakadURL == "" && len(c.SiakadPerMSP) == 0:
		return errors.New("config: SIAKAD_URL (or SIAKAD_URL_<MSP>) is required")
	case c.SiakadAPIKey == "":
		return errors.New("config: SIAKAD_API_KEY is required")
	}
	return nil
}
