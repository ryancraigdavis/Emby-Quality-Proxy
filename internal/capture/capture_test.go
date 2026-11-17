package capture

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const secret = "s3cr3t-token-value"

const requestBody = `{"DeviceProfile":{"MaxStreamingBitrate":140000000}}`

const responseBody = `{"MediaSources":[{"Id":"m1","DirectStreamUrl":"/videos/1/stream.mkv?Static=true&api_key=` +
	secret + `"}],"PlaySessionId":"p1"}`

type upstream struct {
	gotBody     string
	gotEncoding string
	respond     string
	encoding    string
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.gotBody = string(body)
	u.gotEncoding = r.Header.Get("Accept-Encoding")
	if u.encoding != "" {
		w.Header().Set("Content-Encoding", u.encoding)
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, u.respond)
}

func newRecorder(t *testing.T, maxBody int64) *Recorder {
	t.Helper()
	return &Recorder{
		Dir: t.TempDir(), MaxBody: maxBody, Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) },
	}
}

func playbackInfoRequest() *http.Request {
	r := httptest.NewRequest(http.MethodPost,
		"/emby/Items/73084/PlaybackInfo?UserId=u1&X-Emby-Token="+secret, strings.NewReader(requestBody))
	r.Header.Set("X-Emby-Authorization", `MediaBrowser Client="Emby for Samsung", DeviceId="d1", Token="`+secret+`"`)
	r.Header.Set("Accept-Encoding", "gzip")
	return r
}

func savedFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func loadRecord(t *testing.T, path string) (Record, string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record Record
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	return record, string(raw)
}

func TestCapturesPlaybackInfoWithoutAlteringTraffic(t *testing.T) {
	rec := newRecorder(t, 1<<20)
	up := &upstream{respond: responseBody}
	w := httptest.NewRecorder()
	rec.Middleware(up).ServeHTTP(w, playbackInfoRequest())

	if up.gotBody != requestBody {
		t.Errorf("upstream body = %q, want original", up.gotBody)
	}
	if w.Body.String() != responseBody {
		t.Errorf("client body = %q, want original", w.Body.String())
	}
	if up.gotEncoding != "" {
		t.Errorf("Accept-Encoding reached upstream: %q", up.gotEncoding)
	}
	files := savedFiles(t, rec.Dir)
	if len(files) != 1 {
		t.Fatalf("saved %d files, want 1", len(files))
	}
	wantPath := filepath.Join(rec.Dir, "emby-for-samsung", "20261115T120000.000000000Z-73084.json")
	if files[0] != wantPath {
		t.Errorf("saved to %s, want %s", files[0], wantPath)
	}
	record, raw := loadRecord(t, files[0])
	if strings.Contains(raw, secret) {
		t.Errorf("token leaked into capture:\n%s", raw)
	}
	if record.Status != http.StatusOK || record.Identity.Client != "Emby for Samsung" || record.Identity.DeviceID != "d1" {
		t.Errorf("record metadata: status %d identity %+v", record.Status, record.Identity)
	}
	if string(record.RequestBody) == "" || !strings.Contains(string(record.RequestBody), "MaxStreamingBitrate") {
		t.Errorf("request body not embedded as JSON: %s", record.RequestBody)
	}
	if !strings.Contains(string(record.ResponseBody), `"PlaySessionId"`) {
		t.Errorf("response body not embedded as JSON: %s", record.ResponseBody)
	}
}

func TestOmitsBodies(t *testing.T) {
	cases := []struct {
		name     string
		maxBody  int64
		encoding string
		wantReq  string
		wantResp string
	}{
		{"over-limit", 16, "", "over capture limit", "over capture limit"},
		{"compressed-response", 1 << 20, "gzip", "MaxStreamingBitrate", "content-encoding gzip"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorder(t, tc.maxBody)
			up := &upstream{respond: responseBody, encoding: tc.encoding}
			w := httptest.NewRecorder()
			rec.Middleware(up).ServeHTTP(w, playbackInfoRequest())
			if up.gotBody != requestBody || w.Body.String() != responseBody {
				t.Errorf("traffic altered: upstream %q client %q", up.gotBody, w.Body.String())
			}
			record, _ := loadRecord(t, savedFiles(t, rec.Dir)[0])
			if !strings.Contains(string(record.RequestBody), tc.wantReq) {
				t.Errorf("request body = %s, want mention of %q", record.RequestBody, tc.wantReq)
			}
			if !strings.Contains(string(record.ResponseBody), tc.wantResp) {
				t.Errorf("response body = %s, want mention of %q", record.ResponseBody, tc.wantResp)
			}
		})
	}
}

func TestIgnoresOtherRequests(t *testing.T) {
	rec := newRecorder(t, 1<<20)
	up := &upstream{respond: "{}"}
	r := httptest.NewRequest(http.MethodGet, "/emby/Videos/1/stream.mkv?static=true", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	rec.Middleware(up).ServeHTTP(httptest.NewRecorder(), r)
	if up.gotEncoding != "gzip" {
		t.Errorf("Accept-Encoding = %q, want untouched", up.gotEncoding)
	}
	if files := savedFiles(t, rec.Dir); len(files) != 0 {
		t.Errorf("saved %d files, want 0", len(files))
	}
}

func TestSlug(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"client-name", "Emby for Samsung", "emby-for-samsung"},
		{"path-traversal", "../../etc/passwd", "etc-passwd"},
		{"empty", "", "unknown"},
		{"only-symbols", "///", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := slug(tc.in); got != tc.want {
				t.Errorf("slug(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
