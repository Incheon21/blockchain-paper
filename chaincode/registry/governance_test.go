package registry

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func TestRegisterReadAndToggleIssuer(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx(RegulatorMSP, RoleGovernanceAdmin)
	issuer, err := e.c.RegisterIssuer(ctx, "NewUniMSP")
	if err != nil {
		t.Fatal(err)
	}
	if issuer.MSPID != "NewUniMSP" || !issuer.Enabled || issuer.RegisteredAt != "2026-12-01T10:00:00Z" {
		t.Fatalf("unexpected issuer: %+v", issuer)
	}
	if evs := events(ctx); len(evs) != 1 || evs[0].name != "IssuerChanged" || string(evs[0].payload) != `{"mspId":"NewUniMSP","enabled":true}` {
		t.Fatalf("events: %+v", evs)
	}
	ctx = e.ctx(RegulatorMSP, RoleGovernanceAdmin)
	if _, err := e.c.SetIssuerEnabled(ctx, "NewUniMSP", false); err != nil {
		t.Fatal(err)
	}
	if evs := events(ctx); len(evs) != 1 || string(evs[0].payload) != `{"mspId":"NewUniMSP","enabled":false}` {
		t.Fatalf("events: %+v", evs)
	}
	read, err := e.c.ReadIssuer(e.ctx(itb, "reader"), "NewUniMSP")
	if err != nil || read.Enabled {
		t.Fatalf("read: %+v, %v", read, err)
	}
	_, err = e.c.ReadIssuer(e.ctx(itb, "reader"), "NoSuchMSP")
	wantCode(t, err, CodeIssuerUnknown)
	_, err = e.c.RegisterIssuer(e.ctx(RegulatorMSP, RoleGovernanceAdmin), "NewUniMSP")
	wantCode(t, err, CodeExists)
}

func TestGovernanceRejections(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	b64 := base64.StdEncoding.EncodeToString(pub)
	calls := map[string]func(e *env, msp, role string) error{
		"RegisterIssuer":   func(e *env, m, r string) error { _, err := e.c.RegisterIssuer(e.ctx(m, r), "X"); return err },
		"SetIssuerEnabled": func(e *env, m, r string) error { _, err := e.c.SetIssuerEnabled(e.ctx(m, r), itb, false); return err },
		"RegisterOracleKey": func(e *env, m, r string) error {
			_, err := e.c.RegisterOracleKey(e.ctx(m, r), itb, "k2", b64)
			return err
		},
		"RevokeOracleKey": func(e *env, m, r string) error {
			_, err := e.c.RevokeOracleKey(e.ctx(m, r), itb, oracleKeyID)
			return err
		},
		"AnchorAuditLog": func(e *env, m, r string) error {
			_, err := e.c.AnchorAuditLog(e.ctx(m, r), digestOf("a"), 1)
			return err
		},
	}
	for name, call := range calls {
		for _, who := range []struct{ msp, role string }{
			{itb, RoleGovernanceAdmin}, // right role, wrong organization
			{RegulatorMSP, RoleRegistrar},
			{RegulatorMSP, RoleIssuerAdmin},
			{RegulatorMSP, ""},
			{univB, RoleIssuerAdmin},
		} {
			e := newEnv(t)
			before := e.snapshot()
			err := call(e, who.msp, who.role)
			if CodeOf(err) != CodeUnauthorized {
				t.Errorf("%s as %s/%s: %v", name, who.msp, who.role, err)
			}
			if !sameState(before, e.snapshot()) {
				t.Errorf("%s as %s/%s wrote state", name, who.msp, who.role)
			}
		}
	}
}

func TestOracleKeyRegistry(t *testing.T) {
	e := newEnv(t)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	b64 := base64.StdEncoding.EncodeToString(pub)
	ctx := e.ctx(RegulatorMSP, RoleGovernanceAdmin)
	k, err := e.c.RegisterOracleKey(ctx, itb, "key-2", b64)
	if err != nil {
		t.Fatal(err)
	}
	if k.IssuerMSP != itb || k.KeyID != "key-2" || k.PublicKey != b64 || k.RevokedAt != "" || k.RegisteredAt != "2026-12-01T10:00:00Z" {
		t.Fatalf("unexpected key: %+v", k)
	}
	if evs := events(ctx); len(evs) != 1 || evs[0].name != "OracleKeyChanged" ||
		string(evs[0].payload) != `{"issuerMSP":"ITBMSP","keyId":"key-2","revoked":false}` {
		t.Fatalf("events: %+v", evs)
	}
	// Same key ID again, even for the same key: refused.
	_, err = e.c.RegisterOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, "key-2", b64)
	wantCode(t, err, CodeExists)
	// The same key ID for another issuer is a different registry entry.
	if _, err := e.c.RegisterOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), univB, "key-2", b64); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time1h)
	ctx = e.ctx(RegulatorMSP, RoleGovernanceAdmin)
	revoked, err := e.c.RevokeOracleKey(ctx, itb, "key-2")
	if err != nil || revoked.RevokedAt != "2026-12-01T11:00:00Z" {
		t.Fatalf("revoke: %+v, %v", revoked, err)
	}
	if evs := events(ctx); string(evs[0].payload) != `{"issuerMSP":"ITBMSP","keyId":"key-2","revoked":true}` {
		t.Fatalf("events: %+v", evs)
	}
	_, err = e.c.RevokeOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, "key-2")
	wantCode(t, err, CodeInvalidState)
	_, err = e.c.RevokeOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, "nope")
	wantCode(t, err, CodeNotFound)
	keys, err := e.c.ReadOracleKeys(e.ctx(itb, "reader"), itb)
	if err != nil || len(keys) != 2 || keys[0].KeyID != "key-2" || keys[1].KeyID != oracleKeyID || keys[0].RevokedAt == "" {
		t.Fatalf("keys: %+v, %v", keys, err)
	}
	empty, err := e.c.ReadOracleKeys(e.ctx(itb, "reader"), "NobodyMSP")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty list: %+v, %v", empty, err)
	}
}

func TestOracleKeyRegistrationArguments(t *testing.T) {
	e := newEnv(t)
	short := base64.StdEncoding.EncodeToString([]byte("short"))
	long := base64.StdEncoding.EncodeToString(make([]byte, 33))
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	for _, tc := range []struct {
		name, issuer, keyID, key, code string
	}{
		{"unknown issuer", "GhostMSP", "k", base64.StdEncoding.EncodeToString(pub), CodeIssuerUnknown},
		{"not base64", itb, "k", "***", CodeBadArgument},
		{"short key", itb, "k", short, CodeBadArgument},
		{"long key", itb, "k", long, CodeBadArgument},
		{"empty key", itb, "k", "", CodeBadArgument},
		{"bad key id", itb, "bad id", base64.StdEncoding.EncodeToString(pub), CodeBadArgument},
		{"url-safe base64 with padding differences", itb, "k", strings.TrimRight(base64.StdEncoding.EncodeToString(pub), "="), CodeBadArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := e.snapshot()
			_, err := e.c.RegisterOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), tc.issuer, tc.keyID, tc.key)
			wantCode(t, err, tc.code)
			if !sameState(before, e.snapshot()) {
				t.Fatal("rejected registration wrote state")
			}
		})
	}
}
