// Package oracle is the backend's REST client for the academic oracle
// (contracts/oracle.openapi.yaml) plus an in-process simulation used by
// ORACLE_MOCK=1 and tests.
package oracle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

// ErrUnavailable means the oracle (or SIAKAD behind it) could not answer.
// Callers must never turn this into "not graduated".
var ErrUnavailable = errors.New("oracle unavailable")

// RejectedError is a 4xx from the oracle (bad request, bad API key).
type RejectedError struct {
	Status int
	Msg    string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("oracle rejected request (%d): %s", e.Status, e.Msg)
}

// IsHardError reports whether err is an oracle answer that must not be
// mistaken for an outage: any 4xx except 401 (409 diplomaId bound to another
// holder or issuer, 413 body too large, 400/422 malformed). A 401 means the
// backend's API key is wrong, which is operational, so it is treated like an
// outage (never a verdict about the holder).
func IsHardError(err error) bool {
	var rej *RejectedError
	return errors.As(err, &rej) && rej.Status != http.StatusUnauthorized
}

// Purposes.
const (
	PurposeIssue  = "ISSUE"
	PurposeVerify = "VERIFY"
)

// Request is the POST /attest body.
type Request struct {
	Purpose        string        `json:"purpose"`
	IssuerMSP      string        `json:"issuerMSP"`
	DiplomaID      string        `json:"diplomaId"`
	DocumentDigest string        `json:"documentDigest"`
	Challenge      string        `json:"challenge"`
	Claims         *model.Claims `json:"claims,omitempty"`
}

// Response is the POST /attest answer. Envelope holds the raw signed envelope
// JSON, to be checked by attestation.Verifier. AcademicStatus and Reason are
// unsigned hints and must not be trusted.
type Response struct {
	Envelope       json.RawMessage `json:"envelope"`
	AcademicStatus string          `json:"academicStatus"`
	Reason         string          `json:"reason,omitempty"`
}

// Key is one entry of GET /keys.
type Key struct {
	KeyID     string `json:"keyId"`
	PublicKey string `json:"publicKey"`
}

// Client talks to the oracle.
type Client interface {
	Attest(ctx context.Context, req Request) (*Response, error)
	Keys(ctx context.Context) ([]Key, error)
	// DeleteHolder erases the oracle's stored binding for (issuerMSP, diplomaID)
	// (DELETE /holders/{issuerMSP}/{diplomaId}). It is idempotent. This
	// endpoint is an extension that contracts/oracle.openapi.yaml does not
	// list yet.
	DeleteHolder(ctx context.Context, issuerMSP, diplomaID string) error
}

// HTTPClient is the REST implementation.
type HTTPClient struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// NewHTTPClient builds a client with a bounded timeout.
func NewHTTPClient(baseURL, apiKey string, timeout time.Duration) *HTTPClient {
	return &HTTPClient{BaseURL: strings.TrimRight(baseURL, "/"), APIKey: apiKey, HTTP: &http.Client{Timeout: timeout}}
}

func (c *HTTPClient) do(ctx context.Context, method, path string, body any, auth bool, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth && c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	switch {
	case resp.StatusCode == http.StatusOK && out != nil:
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%w: bad response: %v", ErrUnavailable, err)
		}
		return nil
	case resp.StatusCode == http.StatusNoContent || (resp.StatusCode == http.StatusOK && out == nil):
		return nil
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	default:
		return &RejectedError{Status: resp.StatusCode, Msg: truncate(string(data), 200)}
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Attest implements Client.
func (c *HTTPClient) Attest(ctx context.Context, req Request) (*Response, error) {
	var out Response
	if err := c.do(ctx, http.MethodPost, "/attest", req, true, &out); err != nil {
		return nil, err
	}
	if len(out.Envelope) == 0 {
		return nil, fmt.Errorf("%w: empty envelope", ErrUnavailable)
	}
	return &out, nil
}

// DeleteHolder implements Client.
func (c *HTTPClient) DeleteHolder(ctx context.Context, issuerMSP, diplomaID string) error {
	return c.do(ctx, http.MethodDelete, "/holders/"+url.PathEscape(issuerMSP)+"/"+url.PathEscape(diplomaID), nil, true, nil)
}

// Keys implements Client.
func (c *HTTPClient) Keys(ctx context.Context) ([]Key, error) {
	var out []Key
	if err := c.do(ctx, http.MethodGet, "/keys", nil, false, &out); err != nil {
		return nil, err
	}
	return out, nil
}
