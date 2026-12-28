package api

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
)

// Keep the enforced policy in place while evaluating stricter resource rules.
// Inline style attributes are used for chart sizes and terminal colours.
const browserPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; frame-src 'none'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; report-uri /api/system/csp-report"

// Reports are untrusted telemetry. Count a fixed vocabulary only and never
// retain document URLs, blocked URLs, source samples or browser identifiers.
type cspMonitor struct {
	mu     sync.Mutex
	counts map[string]uint64
}

func (m *cspMonitor) receive(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/csp-report" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var body struct {
		Report struct {
			Directive string `json:"effective-directive"`
		} `json:"csp-report"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	if json.Unmarshal(data, &body) != nil || body.Report.Directive == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	key, _, _ := strings.Cut(body.Report.Directive, " ")
	switch key {
	case "default-src", "script-src", "script-src-elem", "script-src-attr", "style-src", "style-src-elem", "style-src-attr", "img-src", "font-src", "connect-src", "worker-src", "frame-src", "object-src", "base-uri", "form-action", "frame-ancestors":
	default:
		key = "other"
	}
	m.mu.Lock()
	if m.counts == nil {
		m.counts = make(map[string]uint64)
	}
	m.counts[key]++
	m.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
func (m *cspMonitor) summary(w http.ResponseWriter, _ *http.Request) {
	counts := map[string]uint64{}
	m.mu.Lock()
	for key, n := range m.counts {
		counts[key] = n
	}
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, counts)
}
