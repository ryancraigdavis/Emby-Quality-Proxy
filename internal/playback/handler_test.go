package playback

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"emby-policy-proxy/internal/config"
	"emby-policy-proxy/internal/policy"
)

const rules = `version: 1
emby:
  url: http://emby:8096
defaults:
  av1: false
  max_bit_depth: 10
players:
  - name: am9pro
    match: {device_name: "/am9/i"}
    av1: true
    max_bit_depth: 0
`

const claimsEverything = `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"Video","VideoCodec":"h264,hevc,av1"}]}}`

// fakeEmby answers like Emby: it offers direct play unless the profile it received rules it out.
type fakeEmby struct {
	gotBody     string
	gotLength   int64
	gotEncoding string
	respond     string
	status      int
}

func (f *fakeEmby) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.gotBody, f.gotLength, f.gotEncoding = string(body), r.ContentLength, r.Header.Get("Accept-Encoding")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(f.respond)))
	if f.status != 0 {
		w.WriteHeader(f.status)
	}
	io.WriteString(w, f.respond)
}

func newHandler(t *testing.T, enforce bool, logs io.Writer) *Handler {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{Policy: policy.New(cfg), Enforce: enforce, MaxBody: 1 << 20,
		Logger: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
}

func playbackInfo(body, device string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/emby/Items/14/PlaybackInfo?UserId=u1", strings.NewReader(body))
	r.Header.Set("X-Emby-Authorization", `MediaBrowser Client="Emby for Android TV", Device="`+device+`", DeviceId="d1", Token="secret-token"`)
	r.Header.Set("Accept-Encoding", "gzip")
	return r
}

func TestEnforceEditsRequestAndResponse(t *testing.T) {
	var logs bytes.Buffer
	emby := &fakeEmby{respond: response(source("m1", "av1", 10, true, hls))}
	w := httptest.NewRecorder()
	newHandler(t, true, &logs).Middleware(emby).ServeHTTP(w, playbackInfo(claimsEverything, "BRAVIA 4K"))

	sent := decode(t, emby.gotBody)
	direct := sent["DeviceProfile"].(map[string]any)["DirectPlayProfiles"].([]any)[0].(map[string]any)
	if direct["VideoCodec"] != "h264,hevc" {
		t.Errorf("Emby received VideoCodec %q, want av1 removed", direct["VideoCodec"])
	}
	if emby.gotLength != int64(len(emby.gotBody)) || emby.gotEncoding != "" {
		t.Errorf("Content-Length %d for %d bytes, Accept-Encoding %q", emby.gotLength, len(emby.gotBody), emby.gotEncoding)
	}
	got := decode(t, w.Body.String())
	src := got["MediaSources"].([]any)[0].(map[string]any)
	if src["SupportsDirectPlay"] != false || got["PlaySessionId"] != "p1" {
		t.Errorf("player received %s", w.Body.String())
	}
	if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Errorf("Content-Length %q for %d bytes", w.Header().Get("Content-Length"), w.Body.Len())
	}
	if !strings.Contains(logs.String(), `"player":"default"`) || strings.Contains(logs.String(), "secret-token") {
		t.Errorf("log line wrong or leaks the token: %s", logs.String())
	}
}

func TestObserveChangesNothingButLogs(t *testing.T) {
	var logs bytes.Buffer
	respond := response(source("m1", "av1", 10, true, hls))
	emby := &fakeEmby{respond: respond}
	w := httptest.NewRecorder()
	newHandler(t, false, &logs).Middleware(emby).ServeHTTP(w, playbackInfo(claimsEverything, "BRAVIA 4K"))
	if emby.gotBody != claimsEverything || w.Body.String() != respond {
		t.Errorf("observe mode altered traffic: sent %q, returned %q", emby.gotBody, w.Body.String())
	}
	if !strings.Contains(logs.String(), "removed av1 from DirectPlayProfiles") || !strings.Contains(logs.String(), `"enforced":false`) {
		t.Errorf("would-be changes not logged: %s", logs.String())
	}
}

func TestPassesThroughUntouched(t *testing.T) {
	respond := response(source("m1", "av1", 12, true, hls))
	cases := []struct {
		name    string
		request *http.Request
	}{
		{"unrestricted-player", playbackInfo(claimsEverything, "Ugoos AM9 Pro")},
		{"not-playbackinfo", httptest.NewRequest(http.MethodPost, "/emby/Sessions/Playing", strings.NewReader(claimsEverything))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			emby := &fakeEmby{respond: respond}
			w := httptest.NewRecorder()
			newHandler(t, true, io.Discard).Middleware(emby).ServeHTTP(w, tc.request)
			if emby.gotBody != claimsEverything || w.Body.String() != respond {
				t.Errorf("traffic altered: sent %q, returned %q", emby.gotBody, w.Body.String())
			}
		})
	}
}

func TestEnforceLeavesUnusualTrafficIntact(t *testing.T) {
	blocked := response(source("m1", "av1", 10, true, ""))
	cases := []struct {
		name     string
		body     string
		respond  string
		status   int
		wantWarn bool
	}{
		{"request-is-not-json", "UserId=abc", response(source("m1", "h264", 8, true, "")), 0, false},
		{"empty-request-body", "", response(source("m1", "h264", 8, true, "")), 0, false},
		{"no-profile-and-blocked-media-is-reported", `{"UserId":"u1"}`, blocked, 0, true},
		{"response-is-not-json", claimsEverything, "<html>bad gateway</html>", 0, false},
		{"error-status-is-not-edited", claimsEverything, response(source("m1", "av1", 10, true, hls)), http.StatusInternalServerError, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			emby := &fakeEmby{respond: tc.respond, status: tc.status}
			w := httptest.NewRecorder()
			newHandler(t, true, &logs).Middleware(emby).ServeHTTP(w, playbackInfo(tc.body, "BRAVIA 4K"))
			if w.Body.String() != tc.respond {
				t.Errorf("response altered: %q", w.Body.String())
			}
			if tc.status != 0 && w.Code != tc.status {
				t.Errorf("status = %d, want %d", w.Code, tc.status)
			}
			if got := strings.Contains(logs.String(), `"level":"WARN"`); got != tc.wantWarn {
				t.Errorf("warning logged = %v, want %v: %s", got, tc.wantWarn, logs.String())
			}
		})
	}
}

func TestOversizedBodiesPassThrough(t *testing.T) {
	h := newHandler(t, true, io.Discard)
	h.MaxBody = 64
	bigRequest := `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"Video","VideoCodec":"h264,hevc,av1"}]},"Pad":"` + strings.Repeat("x", 100) + `"}`
	bigResponse := response(source("m1", "av1", 10, true, hls))

	t.Run("request-over-limit", func(t *testing.T) {
		emby := &fakeEmby{respond: "{}"}
		h.Middleware(emby).ServeHTTP(httptest.NewRecorder(), playbackInfo(bigRequest, "BRAVIA 4K"))
		if emby.gotBody != bigRequest {
			t.Errorf("upstream body altered or truncated: %d bytes, want %d", len(emby.gotBody), len(bigRequest))
		}
	})
	t.Run("response-over-limit", func(t *testing.T) {
		emby := &fakeEmby{respond: bigResponse}
		w := httptest.NewRecorder()
		h.Middleware(emby).ServeHTTP(w, playbackInfo(`{}`, "BRAVIA 4K"))
		if w.Body.String() != bigResponse || w.Code != http.StatusOK {
			t.Errorf("status %d body %d bytes, want the %d-byte response untouched", w.Code, w.Body.Len(), len(bigResponse))
		}
	})
}

func TestGetRequestIsVerifiedOnTheWayBack(t *testing.T) {
	emby := &fakeEmby{respond: response(source("m1", "hevc", 12, true, hls))}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/Items/12/PlaybackInfo?UserId=u1", nil)
	newHandler(t, true, io.Discard).Middleware(emby).ServeHTTP(w, r)
	src := decode(t, w.Body.String())["MediaSources"].([]any)[0].(map[string]any)
	if src["SupportsDirectPlay"] != false {
		t.Errorf("12-bit direct play not withdrawn: %s", w.Body.String())
	}
}
