package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInitialAuthOrigin(t *testing.T) {
	s := new(Server)
	h := securityHeadersMiddleware(s.csrfOriginMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })))
	for _, path := range []string{"/api/auth/setup", "/api/auth/login"} {
		for origin, status := range map[string]int{"https://other.example.test": 403, "http://example.test": 204, "": 204} {
			req := httptest.NewRequest("POST", "http://example.test"+path, nil)
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != status || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s %s: %v", path, origin, rec.Code)
			}
		}
	}
}
