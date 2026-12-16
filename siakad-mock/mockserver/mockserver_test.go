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

func newDemo(t *testing.T, panel bool) *httptest.Server {
	t.Helper()
	s, err := New(Config{APIKey: testKey, SeedPath: "../data/students.json", DemoPanel: panel})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestDemoPanelOffByDefault(t *testing.T) {
	ts := newDemo(t, false)
	for _, p := range []string{"/demo", "/demo/students"} {
		if code, _ := do(t, "GET", ts.URL+p, testKey, ""); code != 404 {
			t.Fatalf("%s must not exist when the panel is disabled, got %d", p, code)
		}
	}
}

func TestDemoPanelPage(t *testing.T) {
	ts := newDemo(t, true)
	resp, err := http.Get(ts.URL + "/demo")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	page := b.String()
	if !strings.Contains(page, `var KEY = "`+testKey+`";`) {
		t.Fatal("API key not injected")
	}
	if strings.Contains(page, "__SIAKAD_API_KEY_JSON__") {
		t.Fatal("placeholder left in page")
	}
	for _, bad := range []string{"http://", "https://", "<script src", "<link ", "@import"} {
		if strings.Contains(page, bad) {
			t.Fatalf("page must be self-contained, found %q", bad)
		}
	}
	for _, want := range []string{"/demo/students", "/admin/students/", "/admin/reload"} {
		if !strings.Contains(page, want) {
			t.Fatalf("page does not use %s", want)
		}
	}
}

func TestDemoPanelKeyIsEscaped(t *testing.T) {
	s, err := New(Config{APIKey: `k"</script><x>`, SeedPath: "../data/students.json", DemoPanel: true})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/demo")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	if strings.Contains(b.String(), `k"</script>`) {
		t.Fatal("API key was not escaped for the script context")
	}
}

func TestDemoStudentsNeedsKeyAndFlipsRoundTrip(t *testing.T) {
	ts := newDemo(t, true)
	if code, _ := do(t, "GET", ts.URL+"/demo/students", "wrong", ""); code != 401 {
		t.Fatalf("list without key: %d", code)
	}
	list := func() map[string]map[string]any {
		_, m := do(t, "GET", ts.URL+"/demo/students", testKey, "")
		out := map[string]map[string]any{}
		for _, v := range m["students"].([]any) {
			r := v.(map[string]any)
			out[r["nim"].(string)] = r
		}
		return out
	}
	l := list()
	if len(l) < 9 || l["13520001"]["institution"] != "ITBMSP" || l["13520001"]["name"] != "Budi Santoso" {
		t.Fatalf("unexpected list: %v", l)
	}
	budi := l["13520001"]
	if budi["restoreCertificateNumber"] != "ITB/2024/IJZ/000101" || budi["restoreGraduationDate"] != "2024-07-20" {
		t.Fatalf("restore values must come from the seed: %v", budi)
	}
	// What the panel does: withdraw Budi, then restore him with the restore values.
	if code, _ := do(t, "PUT", ts.URL+"/admin/students/13520001/status", testKey, `{"status":"WITHDRAWN"}`); code != 200 {
		t.Fatalf("withdraw: %d", code)
	}
	if list()["13520001"]["status"] != "WITHDRAWN" {
		t.Fatal("panel list must show the new status")
	}
	body := `{"status":"GRADUATED","graduationDate":"` + budi["restoreGraduationDate"].(string) + `","certificateNumber":"` + budi["restoreCertificateNumber"].(string) + `"}`
	if code, m := do(t, "PUT", ts.URL+"/admin/students/13520001/status", testKey, body); code != 200 || m["status"] != "GRADUATED" {
		t.Fatalf("restore: %d %v", code, m)
	}
	// A student who never graduated gets made-up but valid restore values.
	andi := list()["13521003"]
	body = `{"status":"GRADUATED","graduationDate":"` + andi["restoreGraduationDate"].(string) + `","certificateNumber":"` + andi["restoreCertificateNumber"].(string) + `"}`
	if code, m := do(t, "PUT", ts.URL+"/admin/students/13521003/status", testKey, body); code != 200 || m["status"] != "GRADUATED" {
		t.Fatalf("late graduation with generated values: %d %v", code, m)
	}
	// Reset restores the seed.
	if code, _ := do(t, "POST", ts.URL+"/admin/reload", testKey, ""); code != 200 {
		t.Fatalf("reload: %d", code)
	}
	if list()["13521003"]["status"] != StatusActive {
		t.Fatal("reload must restore the seed")
	}
}

func TestDemoRefsShownPerStudentAndSurviveReload(t *testing.T) {
	ts := newDemo(t, true)
	body := `{"refs":{"13520001":[{"file":"01.pdf","expect":"VALID","issuerMSP":"ITBMSP","diplomaId":"abc123","url":"http://localhost:5173/v/ITBMSP/abc123"}]}}`
	if code, _ := do(t, "PUT", ts.URL+"/demo/refs", "wrong", body); code != 401 {
		t.Fatalf("refs without key: %d", code)
	}
	if code, _ := do(t, "PUT", ts.URL+"/demo/refs", testKey, `not json`); code != 400 {
		t.Fatalf("bad json: %d", code)
	}
	if code, _ := do(t, "PUT", ts.URL+"/demo/refs", testKey, body); code != 204 {
		t.Fatalf("set refs: %d", code)
	}
	if code, _ := do(t, "POST", ts.URL+"/admin/reload", testKey, ""); code != 200 {
		t.Fatalf("reload: %d", code)
	}
	_, m := do(t, "GET", ts.URL+"/demo/students", testKey, "")
	found, empty := false, false
	for _, v := range m["students"].([]any) {
		r := v.(map[string]any)
		d, _ := r["diplomas"].([]any)
		switch r["nim"] {
		case "13520001":
			found = len(d) == 1 && d[0].(map[string]any)["diplomaId"] == "abc123"
		case "13520002":
			empty = len(d) == 0
		}
	}
	if !found || !empty {
		t.Fatalf("diplomas not attached to the right student: %v", m)
	}
}

func TestDemoAddStudentAndCORS(t *testing.T) {
	s, err := New(Config{APIKey: testKey, SeedPath: "../data/students.json", DemoPanel: true, DemoOrigins: []string{"http://localhost:5173"}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	good := `{"institution":"ITBMSP","nim":"99990001","name":"Kenneth Poenadi","program":"Teknik Informatika","status":"GRADUATED","graduationDate":"2026-08-20","certificateNumber":"ITB/2026/IJZ/009001"}`
	if code, _ := do(t, "POST", ts.URL+"/demo/students", "wrong", good); code != 401 {
		t.Fatalf("add without key: %d", code)
	}
	if code, _ := do(t, "POST", ts.URL+"/demo/students", testKey, good); code != 200 {
		t.Fatalf("add: %d", code)
	}
	// the oracle's view of SIAKAD now knows the new graduate
	code, m := do(t, "GET", ts.URL+"/students/99990001/graduation", testKey, "")
	if code != 200 || m["status"] != "GRADUATED" || m["certificateNumber"] != "ITB/2026/IJZ/009001" {
		t.Fatalf("new student not served: %d %v", code, m)
	}
	for name, body := range map[string]string{
		"duplicate certificate":  `{"institution":"ITBMSP","nim":"99990002","name":"X","program":"Y","status":"GRADUATED","graduationDate":"2026-08-20","certificateNumber":"ITB/2026/IJZ/009001"}`,
		"graduated without cert": `{"institution":"ITBMSP","nim":"99990003","name":"X","program":"Y","status":"GRADUATED"}`,
		"bad institution":        `{"institution":"nope","nim":"99990004","name":"X","program":"Y","status":"ACTIVE_STUDENT"}`,
		"bad status":             `{"institution":"ITBMSP","nim":"99990005","name":"X","program":"Y","status":"???"}`,
		"unknown field":          `{"institution":"ITBMSP","nim":"99990006","name":"X","program":"Y","status":"ACTIVE_STUDENT","admin":true}`,
	} {
		if code, _ := do(t, "POST", ts.URL+"/demo/students", testKey, body); code != 400 && code != 409 {
			t.Errorf("%s: expected 400/409, got %d", name, code)
		}
	}
	req, _ := http.NewRequest("OPTIONS", ts.URL+"/demo/students", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("allowed origin not echoed: %v", resp.Header)
	}
	req2, _ := http.NewRequest("OPTIONS", ts.URL+"/demo/students", nil)
	req2.Header.Set("Origin", "http://evil.example")
	resp2, _ := http.DefaultClient.Do(req2)
	resp2.Body.Close()
	if resp2.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("other origins must not be allowed")
	}
}
