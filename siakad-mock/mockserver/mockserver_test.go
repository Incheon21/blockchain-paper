package mockserver

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testKey = "test-key"

func newSeeded(t *testing.T, inst string, logBuf *bytes.Buffer) *httptest.Server {
	t.Helper()
	cfg := Config{APIKey: testKey, SeedPath: "../data/students.json", Institution: inst}
	if logBuf != nil {
		cfg.Logger = slog.New(slog.NewTextHandler(logBuf, nil))
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func do(t *testing.T, method, url, key, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func TestSeedScenarios(t *testing.T) {
	ts := newSeeded(t, "", nil)
	tests := []struct {
		nim, status string
		code        int
		hasGrad     bool
	}{
		{"13520001", StatusGraduated, 200, true},
		{"13521003", StatusActive, 200, false},
		{"13519004", StatusWithdrawn, 200, false},
		{"13518005", StatusGraduated, 200, true},
		{"22010001", StatusGraduated, 200, true},
		{"99999999", "", 404, false},
	}
	for _, tc := range tests {
		code, m := do(t, "GET", ts.URL+"/students/"+tc.nim+"/graduation", testKey, "")
		if code != tc.code {
			t.Fatalf("%s: code %d", tc.nim, code)
		}
		if code != 200 {
			continue
		}
		if m["status"] != tc.status {
			t.Errorf("%s: status %v", tc.nim, m["status"])
		}
		if (m["graduationDate"] != nil) != tc.hasGrad || (m["certificateNumber"] != nil) != tc.hasGrad {
			t.Errorf("%s: graduation fields %v", tc.nim, m)
		}
		if _, leaked := m["institution"]; leaked {
			t.Errorf("institution leaked")
		}
		if _, leaked := m["note"]; leaked {
			t.Errorf("note leaked")
		}
	}
}

func TestAuth(t *testing.T) {
	ts := newSeeded(t, "", nil)
	for _, key := range []string{"", "wrong", testKey + "x"} {
		if code, _ := do(t, "GET", ts.URL+"/students/13520001/graduation", key, ""); code != 401 {
			t.Errorf("key %q: %d", key, code)
		}
		if code, _ := do(t, "PUT", ts.URL+"/admin/students/13520001/status", key, `{"status":"WITHDRAWN"}`); code != 401 {
			t.Errorf("admin key %q: %d", key, code)
		}
	}
	if code, _ := do(t, "GET", ts.URL+"/healthz", "", ""); code != 200 {
		t.Errorf("healthz: %d", code)
	}
}

func TestInstitutionFilter(t *testing.T) {
	ts := newSeeded(t, "UnivBMSP", nil)
	if code, _ := do(t, "GET", ts.URL+"/students/13520001/graduation", testKey, ""); code != 404 {
		t.Errorf("ITB student visible on UnivB instance: %d", code)
	}
	if code, _ := do(t, "GET", ts.URL+"/students/22010001/graduation", testKey, ""); code != 200 {
		t.Errorf("UnivB student missing: %d", code)
	}
}

func TestAdminFlipAndReload(t *testing.T) {
	ts := newSeeded(t, "", nil)
	code, m := do(t, "PUT", ts.URL+"/admin/students/13521003/status", testKey,
		`{"status":"GRADUATED","graduationDate":"2026-12-01","certificateNumber":"ITB/2026/IJZ/000900"}`)
	if code != 200 || m["status"] != StatusGraduated {
		t.Fatalf("flip: %d %v", code, m)
	}
	_, m = do(t, "GET", ts.URL+"/students/13521003/graduation", testKey, "")
	if m["status"] != StatusGraduated || m["certificateNumber"] != "ITB/2026/IJZ/000900" {
		t.Fatalf("not persisted: %v", m)
	}
	// Graduated student withdrawn after the fact (degree annulled).
	code, m = do(t, "PUT", ts.URL+"/admin/students/13520001/status", testKey, `{"status":"WITHDRAWN"}`)
	if code != 200 || m["graduationDate"] != nil {
		t.Fatalf("withdraw: %d %v", code, m)
	}
	// Bad input.
	for _, body := range []string{`{"status":"NOPE"}`, `{"status":"GRADUATED"}`, `{"status":"ACTIVE_STUDENT","x":1}`, `nonsense`,
		`{"status":"GRADUATED","graduationDate":"yesterday","certificateNumber":"c"}`} {
		if code, _ := do(t, "PUT", ts.URL+"/admin/students/13519004/status", testKey, body); code != 400 {
			t.Errorf("body %s: %d", body, code)
		}
	}
	if code, _ := do(t, "PUT", ts.URL+"/admin/students/00000000/status", testKey, `{"status":"WITHDRAWN"}`); code != 404 {
		t.Errorf("unknown nim: %d", code)
	}
	if code, _ := do(t, "POST", ts.URL+"/admin/reload", testKey, ""); code != 200 {
		t.Fatalf("reload: %d", code)
	}
	_, m = do(t, "GET", ts.URL+"/students/13520001/graduation", testKey, "")
	if m["status"] != StatusGraduated {
		t.Fatalf("reload did not restore: %v", m)
	}
}

func TestNoPIIInLogs(t *testing.T) {
	var buf bytes.Buffer
	ts := newSeeded(t, "", &buf)
	do(t, "GET", ts.URL+"/students/13520001/graduation", testKey, "")
	do(t, "GET", ts.URL+"/students/99999999/graduation", testKey, "")
	do(t, "PUT", ts.URL+"/admin/students/13520001/status", testKey, `{"status":"WITHDRAWN"}`)
	out := buf.String()
	if out == "" {
		t.Fatal("expected log output")
	}
	for _, bad := range []string{"13520001", "99999999", "Budi"} {
		if strings.Contains(out, bad) {
			t.Errorf("log contains %q:\n%s", bad, out)
		}
	}
}

func TestSeedValidation(t *testing.T) {
	if _, err := NewFromStudents("", nil); err == nil {
		t.Error("empty key accepted")
	}
	bad := [][]Student{
		{{NIM: "bad nim!", Status: StatusActive}},
		{{NIM: "1", Status: "X"}},
		{{NIM: "1", Status: StatusActive}, {NIM: "1", Status: StatusActive}},
	}
	for i, l := range bad {
		if _, err := NewFromStudents("k", l); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}
