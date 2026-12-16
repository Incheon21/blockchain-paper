// Package siakad is the oracle's adapter to an institution's academic system.
// The contract is contracts/siakad.openapi.yaml; Client is the interface a
// different institution would implement.
package siakad

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Status values of the SIAKAD contract.
const (
	StatusGraduated = "GRADUATED"
	StatusActive    = "ACTIVE_STUDENT"
	StatusWithdrawn = "WITHDRAWN"
)

// Record is a SIAKAD graduation record. GraduationDate and CertificateNumber
// are empty when the student has not graduated.
type Record struct {
	NIM               string
	Name              string
	Program           string
	Status            string
	GraduationDate    string
	CertificateNumber string
}

var (
	// ErrNotFound means SIAKAD has no such student.
	ErrNotFound = errors.New("siakad: student not found")
	// ErrUnavailable means SIAKAD could not give a trustworthy answer
	// (unreachable, timeout, 5xx, auth failure, malformed response).
	ErrUnavailable = errors.New("siakad: unavailable")
)

// Client looks up a student's graduation record.
type Client interface {
	Lookup(ctx context.Context, nim string) (Record, error)
}

// REST implements Client against the SIAKAD REST contract.
type REST struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// NewREST builds a REST client with a bounded timeout and no redirects
// (the API key must not follow a redirect to another host).
func NewREST(baseURL, apiKey string, timeout time.Duration) *REST {
	return &REST{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		HTTP: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

const maxResponse = 64 << 10

type wire struct {
	NIM               string  `json:"nim"`
	Name              string  `json:"name"`
	Program           string  `json:"program"`
	Status            string  `json:"status"`
	GraduationDate    *string `json:"graduationDate"`
	CertificateNumber *string `json:"certificateNumber"`
}

// Lookup implements Client. Errors never contain the NIM or URL.
func (c *REST) Lookup(ctx context.Context, nim string) (Record, error) {
	// url.PathEscape leaves "." and ".." alone, which a server or proxy would
	// resolve to another path, and an empty NIM is no student.
	if nim == "" || nim == "." || nim == ".." {
		return Record{}, ErrNotFound
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.BaseURL+"/students/"+url.PathEscape(nim)+"/graduation", nil)
	if err != nil {
		return Record{}, ErrUnavailable
	}
	req.Header.Set("X-API-Key", c.APIKey)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Record{}, fmt.Errorf("%w: request failed", ErrUnavailable)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		return Record{}, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		return Record{}, fmt.Errorf("%w: http %d", ErrUnavailable, resp.StatusCode)
	}
	var w wire
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&w); err != nil {
		return Record{}, fmt.Errorf("%w: malformed response", ErrUnavailable)
	}
	switch w.Status {
	case StatusGraduated, StatusActive, StatusWithdrawn:
	default:
		return Record{}, fmt.Errorf("%w: unknown status", ErrUnavailable)
	}
	rec := Record{NIM: w.NIM, Name: w.Name, Program: w.Program, Status: w.Status}
	if w.GraduationDate != nil {
		rec.GraduationDate = *w.GraduationDate
	}
	if w.CertificateNumber != nil {
		rec.CertificateNumber = *w.CertificateNumber
	}
	return rec, nil
}
