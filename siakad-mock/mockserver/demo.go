package mockserver

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// demoHTML is a single self-contained page (inline CSS and JS, no external
// assets) so it works offline. The placeholder is replaced by the JSON-encoded
// API key at request time.
//
//go:embed demo.html
var demoHTML string

const demoKeyPlaceholder = `"__SIAKAD_API_KEY_JSON__"`

// demoPage serves the control panel. DEMO ONLY: it hands the API key to every
// visitor, which is only acceptable on a throwaway local demo stack.
func (s *Server) demoPage(w http.ResponseWriter, _ *http.Request) {
	key, _ := json.Marshal(s.cfg.APIKey) // json.Marshal escapes <, > and & as \u00XX
	page := strings.Replace(demoHTML, demoKeyPlaceholder, string(key), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	_, _ = w.Write([]byte(page))
}

// demoStudent is one row of the panel. Institution and the restore values are
// not part of the SIAKAD contract; they exist only for the demo panel.
type demoStudent struct {
	NIM               string  `json:"nim"`
	Name              string  `json:"name"`
	Institution       string  `json:"institution"`
	Program           string  `json:"program"`
	Status            string  `json:"status"`
	GraduationDate    *string `json:"graduationDate"`
	CertificateNumber *string `json:"certificateNumber"`
	// RestoreGraduationDate and RestoreCertificateNumber are what the panel sends
	// when it flips the student to GRADUATED: the seed values when the seed has
	// them, otherwise made-up demo values.
	RestoreGraduationDate    string `json:"restoreGraduationDate"`
	RestoreCertificateNumber string `json:"restoreCertificateNumber"`
	// Diplomas are the sample diplomas the demo seed issued for this student (empty before the seed ran).
	Diplomas []DemoRef `json:"diplomas"`
}

// DemoRef points the panel at one sample diploma on the ledger. Pushed by the demo seed with PUT /demo/refs.
type DemoRef struct {
	File      string `json:"file"`
	Expect    string `json:"expect"`
	IssuerMSP string `json:"issuerMSP"`
	DiplomaID string `json:"diplomaId"`
	URL       string `json:"url"`
}

const maxDemoRefs = 200

// putDemoRefs replaces the sample references shown by the panel. DEMO ONLY, same API key as the rest.
func (s *Server) putDemoRefs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Refs map[string][]DemoRef `json:"refs"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	n := 0
	for _, list := range in.Refs {
		n += len(list)
		for _, d := range list {
			if len(d.File) > 200 || len(d.Expect) > 32 || len(d.IssuerMSP) > 128 || len(d.DiplomaID) > 128 || len(d.URL) > 500 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "field too long"})
				return
			}
		}
	}
	if n > maxDemoRefs {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many references"})
		return
	}
	s.mu.Lock()
	s.refs = in.Refs
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) demoStudents(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	out := make([]demoStudent, 0, len(s.students))
	for nim, st := range s.students {
		d := demoStudent{
			NIM: st.NIM, Name: st.Name, Institution: st.Institution, Program: st.Program, Status: st.Status,
			GraduationDate: st.GraduationDate, CertificateNumber: st.CertificateNumber,
			Diplomas:                 append([]DemoRef{}, s.refs[nim]...),
			RestoreGraduationDate:    time.Now().UTC().Format("2006-01-02"),
			RestoreCertificateNumber: strings.TrimSuffix(st.Institution, "MSP") + "/DEMO/" + nim,
		}
		if sd, ok := s.seed[nim]; ok {
			if sd.GraduationDate != nil {
				d.RestoreGraduationDate = *sd.GraduationDate
			}
			if sd.CertificateNumber != nil {
				d.RestoreCertificateNumber = *sd.CertificateNumber
			}
		}
		out = append(out, d)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].NIM < out[j].NIM })
	writeJSON(w, http.StatusOK, map[string]any{"students": out})
}

// demoCORS lets the configured demo origins (and only those) read the student list from a browser.
func (s *Server) demoCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		for _, o := range s.cfg.DemoOrigins {
			if origin != "" && origin == o {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Headers", "X-API-Key, Content-Type")
				w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
				w.Header().Set("Vary", "Origin")
				break
			}
		}
		next(w, r)
	}
}

var institutionPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,32}MSP$`)

// addDemoStudent adds or replaces one student from the demo panel, so anyone can be put into SIAKAD and then
// issued a diploma through the normal application flow. In memory only, like every other panel change.
func (s *Server) addDemoStudent(w http.ResponseWriter, r *http.Request) {
	var in Student
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
	if err := dec.Decode(&in); err != nil {
		bad("invalid JSON body")
		return
	}
	in.Name, in.Program = strings.TrimSpace(in.Name), strings.TrimSpace(in.Program)
	switch {
	case !nimPattern.MatchString(in.NIM):
		bad("nim must be 1-32 characters of letters, digits, '.', '_' or '-'")
		return
	case !institutionPattern.MatchString(in.Institution):
		bad("institution must look like ITBMSP or UnivBMSP")
		return
	case in.Name == "" || len(in.Name) > 120 || in.Program == "" || len(in.Program) > 120:
		bad("name and program are required (at most 120 characters)")
		return
	case !validStatus(in.Status):
		bad("status must be GRADUATED, ACTIVE_STUDENT or WITHDRAWN")
		return
	}
	if in.Status == StatusGraduated {
		if in.GraduationDate == nil || in.CertificateNumber == nil || strings.TrimSpace(*in.CertificateNumber) == "" {
			bad("GRADUATED needs graduationDate and certificateNumber")
			return
		}
		if _, err := time.Parse("2006-01-02", *in.GraduationDate); err != nil {
			bad("graduationDate must be YYYY-MM-DD")
			return
		}
		c := strings.TrimSpace(*in.CertificateNumber)
		in.CertificateNumber = &c
	} else {
		in.GraduationDate, in.CertificateNumber = nil, nil
	}
	in.Note = "Added from the demo panel."
	s.mu.Lock()
	if in.CertificateNumber != nil {
		for nim, o := range s.students {
			if nim != in.NIM && o.Institution == in.Institution && o.CertificateNumber != nil && *o.CertificateNumber == *in.CertificateNumber {
				s.mu.Unlock()
				writeJSON(w, http.StatusConflict, map[string]string{"error": "certificate number already used by " + o.Name + " (" + nim + ")"})
				return
			}
		}
	}
	s.students[in.NIM] = in
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"nim": in.NIM, "status": in.Status})
}
