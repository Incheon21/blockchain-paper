// package oracle itu client ke oracle akademik, plus versi simulasinya buat ORACLE_MOCK=1 sama tes.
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

// oracle atau siakad-nya ga bisa jawab, jangan pernah dianggap "belum lulus"
var ErrUnavailable = errors.New("oracle unavailable")

type RejectedError struct {
	Status int
	Msg    string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("oracle rejected request (%d): %s", e.Status, e.Msg)
}

// 4xx yang bukan gangguan sementara (409, 413, 400, 422). 401 ga termasuk soalnya itu api key kita
// yang salah, jadi dianggap oracle mati
func IsHardError(err error) bool {
	var rej *RejectedError
	return errors.As(err, &rej) && rej.Status != http.StatusUnauthorized
}

const (
	PurposeIssue  = "ISSUE"
	PurposeVerify = "VERIFY"
)

type Request struct {
	Purpose        string        `json:"purpose"`
	IssuerMSP      string        `json:"issuerMSP"`
	DiplomaID      string        `json:"diplomaId"`
	DocumentDigest string        `json:"documentDigest"`
	Challenge      string        `json:"challenge"`
	Claims         *model.Claims `json:"claims,omitempty"`
}

// Envelope harus dicek pake attestation.Verifier. AcademicStatus sama Reason ga ditandatangani,
// jangan dipercaya
type Response struct {
	Envelope       json.RawMessage `json:"envelope"`
	AcademicStatus string          `json:"academicStatus"`
	Reason         string          `json:"reason,omitempty"`
}

type Key struct {
	KeyID     string `json:"keyId"`
	PublicKey string `json:"publicKey"`
}

type Client interface {
	Attest(ctx context.Context, req Request) (*Response, error)
	Keys(ctx context.Context) ([]Key, error)
	// hapus binding yang disimpen oracle, aman diulang. endpoint ini belum ada di
	// contracts/oracle.openapi.yaml
	DeleteHolder(ctx context.Context, issuerMSP, diplomaID string) error
}

type HTTPClient struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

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

func (c *HTTPClient) DeleteHolder(ctx context.Context, issuerMSP, diplomaID string) error {
	return c.do(ctx, http.MethodDelete, "/holders/"+url.PathEscape(issuerMSP)+"/"+url.PathEscape(diplomaID), nil, true, nil)
}

func (c *HTTPClient) Keys(ctx context.Context) ([]Key, error) {
	var out []Key
	if err := c.do(ctx, http.MethodGet, "/keys", nil, false, &out); err != nil {
		return nil, err
	}
	return out, nil
}
