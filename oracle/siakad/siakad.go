// package siakad nyambungin oracle ke sistem akademik kampus, formatnya di
// contracts/siakad.openapi.yaml.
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

const (
	StatusGraduated = "GRADUATED"
	StatusActive    = "ACTIVE_STUDENT"
	StatusWithdrawn = "WITHDRAWN"
)

// tanggal lulus sama nomor ijazah kosong kalo belum lulus
type Record struct {
	NIM               string
	Name              string
	Program           string
	Status            string
	GraduationDate    string
	CertificateNumber string
}

var (
	// mahasiswanya ga ada
	ErrNotFound = errors.New("siakad: student not found")
	// siakad ga bisa dipercaya jawabannya (mati, timeout, 5xx, auth gagal, respon rusak)
	ErrUnavailable = errors.New("siakad: unavailable")
)

type Client interface {
	Lookup(ctx context.Context, nim string) (Record, error)
}

type REST struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// ga ngikutin redirect biar api key ga kebawa ke host lain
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

// error-nya ga pernah isi nim atau url
func (c *REST) Lookup(ctx context.Context, nim string) (Record, error) {
	// url.PathEscape ngebiarin "." sama "..", dan itu bisa nyasar ke path lain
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
