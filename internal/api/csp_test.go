package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReportOnlyPolicy(t *testing.T) {
	s, _, _ := newTestAPI(t)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/csp-report")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	w := call("GET", "/", "")
	if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("Content-Security-Policy-Report-Only") != browserPolicy {
		t.Fatal("missing policy")
	}
	if call("GET", "/api/system/csp-summary", "").Code != 401 {
		t.Fatal("summary must require admin")
	}
	for _, directive := range []string{"script-src", "fixture"} {
		if w := call("POST", "/api/system/csp-report", `{"csp-report":{"effective-directive":"`+directive+`","blocked-uri":"fixture"}}`); w.Code != 204 {
			t.Fatal(w.Code)
		}
	}
	if call("POST", "/api/system/csp-report", strings.Repeat("x", 16385)).Code != 413 {
		t.Fatal("report limit")
	}
	w = httptest.NewRecorder()
	s.csp.summary(w, nil)
	if got := strings.TrimSpace(w.Body.String()); got != `{"other":1,"script-src":1}` {
		t.Fatal(got)
	}
}
