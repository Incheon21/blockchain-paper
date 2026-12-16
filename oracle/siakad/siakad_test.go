package siakad

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRESTLookup(t *testing.T) {
	var gotKey, gotPath string
	handler := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			gotKey, gotPath = r.Header.Get("X-API-Key"), r.URL.EscapedPath()
			w.WriteHeader(code)
			w.Write([]byte(body))
		}
	}
	tests := []struct {
		name    string
		h       http.HandlerFunc
		want    error
		wantRec Record
	}{
		{"graduated", handler(200, `{"nim":"13520001","name":"Budi","program":"TI","status":"GRADUATED","graduationDate":"2024-07-20","certificateNumber":"C1"}`), nil,
			Record{NIM: "13520001", Name: "Budi", Program: "TI", Status: StatusGraduated, GraduationDate: "2024-07-20", CertificateNumber: "C1"}},
		{"active with nulls", handler(200, `{"nim":"13520001","name":"Budi","program":"TI","status":"ACTIVE_STUDENT","graduationDate":null,"certificateNumber":null}`), nil,
			Record{NIM: "13520001", Name: "Budi", Program: "TI", Status: StatusActive}},
		{"withdrawn", handler(200, `{"nim":"13520001","name":"Budi","program":"TI","status":"WITHDRAWN"}`), nil,
			Record{NIM: "13520001", Name: "Budi", Program: "TI", Status: StatusWithdrawn}},
		{"not found", handler(404, `{"error":"x"}`), ErrNotFound, Record{}},
		{"server error", handler(500, `boom`), ErrUnavailable, Record{}},
		{"unauthorized from siakad", handler(401, `{}`), ErrUnavailable, Record{}},
		{"bad gateway", handler(502, ``), ErrUnavailable, Record{}},
		{"malformed json", handler(200, `{not json`), ErrUnavailable, Record{}},
		{"empty body", handler(200, ``), ErrUnavailable, Record{}},
		{"unknown status", handler(200, `{"nim":"1","name":"a","program":"b","status":"ALUMNUS"}`), ErrUnavailable, Record{}},
		{"redirect not followed", handler(302, ``), ErrUnavailable, Record{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(tc.h)
			defer ts.Close()
			c := NewREST(ts.URL+"/", "secret", time.Second)
			rec, err := c.Lookup(context.Background(), "13520001")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err=%v want %v", err, tc.want)
			}
			if err == nil && rec != tc.wantRec {
				t.Fatalf("rec=%+v", rec)
			}
			if gotKey != "secret" || gotPath != "/students/13520001/graduation" {
				t.Fatalf("key=%q path=%q", gotKey, gotPath)
			}
		})
	}
}

func TestRESTPathEscapesNIM(t *testing.T) {
	var gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		w.WriteHeader(404)
	}))
	defer ts.Close()
	c := NewREST(ts.URL, "k", time.Second)
	c.Lookup(context.Background(), "../admin/x?y=1")
	if strings.Contains(gotPath, "/admin/") || !strings.HasSuffix(gotPath, "/graduation") {
		t.Fatalf("path not escaped: %s", gotPath)
	}
}

func TestRESTTimeoutAndDown(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	if _, err := NewREST(slow.URL, "k", 100*time.Millisecond).Lookup(context.Background(), "1"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("timeout: %v", err)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	_, err := NewREST(url, "k", time.Second).Lookup(context.Background(), "SECRETNIM")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("down: %v", err)
	}
	if strings.Contains(err.Error(), "SECRETNIM") || strings.Contains(err.Error(), url) {
		t.Fatalf("error leaks NIM or URL: %v", err)
	}
}

func TestRESTNeverRequestsDotSegments(t *testing.T) {
	hits := 0
	var gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		gotPath = r.URL.EscapedPath()
		w.WriteHeader(404)
	}))
	defer ts.Close()
	c := NewREST(ts.URL, "k", time.Second)
	for _, nim := range []string{"", ".", ".."} {
		if _, err := c.Lookup(context.Background(), nim); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%q: %v", nim, err)
		}
	}
	if hits != 0 {
		t.Fatalf("%d requests sent for dot-segment NIMs", hits)
	}
	c.Lookup(context.Background(), "a/b")
	if gotPath != "/students/a%2Fb/graduation" {
		t.Fatalf("path %q", gotPath)
	}
}
