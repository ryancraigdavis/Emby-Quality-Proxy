package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbe(t *testing.T) {
	srv := httptest.NewServer(Handler())
	defer srv.Close()
	cases := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"healthy", srv.URL + "/healthz", false},
		{"not-found", srv.URL + "/missing", true},
		{"unreachable", "http://127.0.0.1:1/healthz", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Probe(tc.url); (err != nil) != tc.wantErr {
				t.Errorf("Probe error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestHealthzRejectsPost(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}
