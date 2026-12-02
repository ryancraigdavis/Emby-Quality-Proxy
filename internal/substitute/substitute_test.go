package substitute

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
  - name: am9pro-kodi
    match: {device_id: "kodi-am9"}
    av1: true
  - name: trusted-box
    match: {device_id: "anything-goes"}
    av1: true
    max_bit_depth: 0
`

const transcodeURL = "/videos/16/master.m3u8?PlaySessionId=emby1&api_key=secret-token&VideoCodec=h264"

// fakeEmby serves PlaybackInfo for a library of items and counts what it is asked.
type fakeEmby struct {
	codec         string
	bitDepth      string
	noTranscode   bool
	infoStatus    int
	infoCalls     int
	fileCalls     int
	lastInfoQuery string
	lastInfoBody  string
	lastInfoRange string
}

func (f *fakeEmby) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/PlaybackInfo") {
		f.fileCalls++
		w.WriteHeader(http.StatusPartialContent)
		io.WriteString(w, "file-bytes")
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.infoCalls++
	f.lastInfoQuery, f.lastInfoBody, f.lastInfoRange = r.URL.RawQuery, string(body), r.Header.Get("Range")
	if f.infoStatus != 0 {
		w.WriteHeader(f.infoStatus)
		return
	}
	io.WriteString(w, f.answer())
}

func (f *fakeEmby) answer() string {
	source := `{"Id":"mediasource_16","MediaStreams":[{"Type":"Video","Codec":"` + f.codec + `","BitDepth":` + f.bitDepth + `}]`
	if !f.noTranscode {
		source += `,"TranscodingUrl":"` + transcodeURL + `"`
	}
	return `{"MediaSources":[` + source + `}],"PlaySessionId":"emby1"}`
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
	return &Handler{Policy: policy.New(cfg), Enforce: enforce, Logger: slog.New(slog.NewJSONHandler(logs, nil)), Now: time.Now}
}

func fileRequest(method, device, session string) *http.Request {
	r := httptest.NewRequest(method, "/emby/videos/16/stream?DeviceId="+device+
		"&MediaSourceId=mediasource_16&PlaySessionId="+session+"&api_key=secret-token&static=true", nil)
	r.Header.Set("Range", "bytes=5818652138-")
	return r
}

func serve(h *Handler, emby *fakeEmby, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.Middleware(emby).ServeHTTP(w, r)
	return w
}

func TestDecisions(t *testing.T) {
	cases := []struct {
		name          string
		device        string
		emby          fakeEmby
		method        string
		wantStatus    int
		wantInfoCalls int
	}{
		{"av1-is-redirected-to-the-transcode", "kodi-am6", fakeEmby{codec: "av1", bitDepth: "10"}, http.MethodGet, http.StatusFound, 1},
		{"head-request-is-redirected-too", "kodi-am6", fakeEmby{codec: "av1", bitDepth: "8"}, http.MethodHead, http.StatusFound, 1},
		{"12-bit-is-redirected", "kodi-am6", fakeEmby{codec: "hevc", bitDepth: "12"}, http.MethodGet, http.StatusFound, 1},
		{"ordinary-file-is-sent", "kodi-am6", fakeEmby{codec: "hevc", bitDepth: "10"}, http.MethodGet, http.StatusPartialContent, 1},
		{"allow-listed-box-gets-av1", "kodi-am9", fakeEmby{codec: "av1", bitDepth: "10"}, http.MethodGet, http.StatusPartialContent, 1},
		{"allow-listed-box-still-limited-to-10-bit", "kodi-am9", fakeEmby{codec: "av1", bitDepth: "12"}, http.MethodGet, http.StatusFound, 1},
		{"unrestricted-box-is-never-checked", "anything-goes", fakeEmby{codec: "av1", bitDepth: "12"}, http.MethodGet, http.StatusPartialContent, 0},
		{"no-transcode-on-offer-sends-the-file", "kodi-am6", fakeEmby{codec: "av1", bitDepth: "10", noTranscode: true}, http.MethodGet, http.StatusPartialContent, 1},
		{"emby-error-sends-the-file", "kodi-am6", fakeEmby{codec: "av1", bitDepth: "10", infoStatus: 500}, http.MethodGet, http.StatusPartialContent, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			emby := tc.emby
			w := serve(newHandler(t, true, io.Discard), &emby, fileRequest(tc.method, tc.device, "s1"))
			if w.Code != tc.wantStatus || emby.infoCalls != tc.wantInfoCalls {
				t.Errorf("status %d with %d PlaybackInfo calls, want %d with %d", w.Code, emby.infoCalls, tc.wantStatus, tc.wantInfoCalls)
			}
			if redirected := w.Code == http.StatusFound; redirected != (emby.fileCalls == 0) {
				t.Errorf("status %d but the file was fetched %d times", w.Code, emby.fileCalls)
			}
		})
	}
}

func TestRedirectAndPlaybackInfoCall(t *testing.T) {
	var logs bytes.Buffer
	emby := &fakeEmby{codec: "av1", bitDepth: "10"}
	w := serve(newHandler(t, true, &logs), emby, fileRequest(http.MethodGet, "kodi-am6", "s1"))
	if got := w.Header().Get("Location"); got != "/emby"+transcodeURL {
		t.Errorf("Location = %q", got)
	}
	for _, want := range []string{"api_key=secret-token", "DeviceId=kodi-am6", "MediaSourceId=mediasource_16", "IsPlayback=true"} {
		if !strings.Contains(emby.lastInfoQuery, want) {
			t.Errorf("PlaybackInfo query %q lacks %q", emby.lastInfoQuery, want)
		}
	}
	if !strings.Contains(emby.lastInfoBody, `"VideoCodec":"h264"`) || emby.lastInfoRange != "" {
		t.Errorf("PlaybackInfo body %q range %q", emby.lastInfoBody, emby.lastInfoRange)
	}
	if strings.Contains(logs.String(), "secret-token") || !strings.Contains(logs.String(), `"blocked_for":"av1"`) {
		t.Errorf("log leaks the token or lacks the reason: %s", logs.String())
	}
}

func TestRedirectKeepsThePlayersPathStyle(t *testing.T) {
	emby := &fakeEmby{codec: "av1", bitDepth: "10"}
	r := httptest.NewRequest(http.MethodGet, "/Videos/16/original.mkv?api_key=secret-token", nil)
	w := serve(newHandler(t, true, io.Discard), emby, r)
	if got := w.Header().Get("Location"); w.Code != http.StatusFound || got != transcodeURL {
		t.Errorf("status %d Location %q, want 302 without the /emby prefix", w.Code, got)
	}
}

func TestVerdictIsRememberedPerPlay(t *testing.T) {
	h := newHandler(t, true, io.Discard)
	emby := &fakeEmby{codec: "av1", bitDepth: "10"}
	first := serve(h, emby, fileRequest(http.MethodGet, "kodi-am6", "s1"))
	second := serve(h, emby, fileRequest(http.MethodGet, "kodi-am6", "s1"))
	if emby.infoCalls != 1 || first.Header().Get("Location") != second.Header().Get("Location") {
		t.Errorf("%d PlaybackInfo calls for one play, want 1 and the same redirect", emby.infoCalls)
	}
	serve(h, emby, fileRequest(http.MethodGet, "kodi-am6", "s2"))
	serve(h, emby, fileRequest(http.MethodGet, "other-box", "s1"))
	if emby.infoCalls != 3 {
		t.Errorf("%d PlaybackInfo calls, want a fresh one per play and per box (3)", emby.infoCalls)
	}
}

func TestVerdictExpires(t *testing.T) {
	h := newHandler(t, true, io.Discard)
	now := time.Now()
	h.Now = func() time.Time { return now }
	emby := &fakeEmby{codec: "hevc", bitDepth: "10"}
	serve(h, emby, fileRequest(http.MethodGet, "kodi-am6", "s1"))
	now = now.Add(allowedTTL + time.Second)
	serve(h, emby, fileRequest(http.MethodGet, "kodi-am6", "s1"))
	if emby.infoCalls != 2 {
		t.Errorf("%d PlaybackInfo calls, want 2 after the verdict expired", emby.infoCalls)
	}
}

func TestFailedCheckIsNotRemembered(t *testing.T) {
	h := newHandler(t, true, io.Discard)
	emby := &fakeEmby{codec: "av1", bitDepth: "10", infoStatus: 500}
	serve(h, emby, fileRequest(http.MethodGet, "kodi-am6", "s1"))
	emby.infoStatus = 0
	if w := serve(h, emby, fileRequest(http.MethodGet, "kodi-am6", "s1")); w.Code != http.StatusFound {
		t.Errorf("status %d after Emby recovered, want 302", w.Code)
	}
}

func TestObserveSendsTheFileAndLogs(t *testing.T) {
	var logs bytes.Buffer
	emby := &fakeEmby{codec: "av1", bitDepth: "10"}
	w := serve(newHandler(t, false, &logs), emby, fileRequest(http.MethodGet, "kodi-am6", "s1"))
	if w.Code != http.StatusPartialContent || emby.fileCalls != 1 {
		t.Errorf("status %d file calls %d, want the file sent", w.Code, emby.fileCalls)
	}
	if !strings.Contains(logs.String(), `"blocked_for":"av1"`) || !strings.Contains(logs.String(), `"substituted":false`) {
		t.Errorf("would-be substitution not logged: %s", logs.String())
	}
}

func TestOtherRequestsAreNotTouched(t *testing.T) {
	cases := []struct {
		name   string
		method string
		target string
	}{
		{"transcode-playlist", http.MethodGet, "/emby/videos/16/master.m3u8?api_key=t"},
		{"segment", http.MethodGet, "/emby/videos/16/hls1/main/0.ts?api_key=t"},
		{"non-static-stream", http.MethodGet, "/emby/videos/16/stream.ts?VideoCodec=h264&api_key=t"},
		{"image", http.MethodGet, "/emby/Items/16/Images/Primary"},
		{"post-to-file-path", http.MethodPost, "/emby/videos/16/stream?static=true&api_key=t"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			emby := &fakeEmby{codec: "av1", bitDepth: "10"}
			w := serve(newHandler(t, true, io.Discard), emby, httptest.NewRequest(tc.method, tc.target, nil))
			if emby.infoCalls != 0 || emby.fileCalls != 1 || w.Code != http.StatusPartialContent {
				t.Errorf("info calls %d, forwarded %d, status %d; want it passed straight through", emby.infoCalls, emby.fileCalls, w.Code)
			}
		})
	}
}
