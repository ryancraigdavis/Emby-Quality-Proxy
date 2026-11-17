package identify

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const secret = "s3cr3t-token-value"

func TestFromRequest(t *testing.T) {
	want := Identity{
		Client: "Emby for Samsung", ClientVersion: "2.2.5", DeviceName: "Living Room TV",
		DeviceID: "dev-1", UserID: "user-1", TokenHash: hashToken(secret),
	}
	cases := []struct {
		name    string
		target  string
		headers map[string]string
	}{
		{
			name:   "x-emby-authorization-header",
			target: "/emby/Items/1/PlaybackInfo",
			headers: map[string]string{"X-Emby-Authorization": `MediaBrowser UserId="user-1", Client="Emby for Samsung", ` +
				`Device="Living Room TV", DeviceId="dev-1", Version="2.2.5", Token="` + secret + `"`},
		},
		{
			name:   "authorization-header-emby-scheme-url-encoded",
			target: "/emby/Items/1/PlaybackInfo",
			headers: map[string]string{"Authorization": `Emby UserId="user-1", Client="Emby%20for%20Samsung", ` +
				`Device="Living%20Room%20TV", DeviceId="dev-1", Version="2.2.5", Token="` + secret + `"`},
		},
		{
			name:   "individual-headers",
			target: "/emby/Items/1/PlaybackInfo?UserId=user-1",
			headers: map[string]string{
				"X-Emby-Client": "Emby for Samsung", "X-Emby-Client-Version": "2.2.5",
				"X-Emby-Device-Name": "Living Room TV", "X-Emby-Device-Id": "dev-1", "X-Emby-Token": secret,
			},
		},
		{
			name: "query-string",
			target: "/emby/Items/1/PlaybackInfo?UserId=user-1&X-Emby-Client=Emby%20for%20Samsung" +
				"&X-Emby-Client-Version=2.2.5&X-Emby-Device-Name=Living%20Room%20TV&X-Emby-Device-Id=dev-1&X-Emby-Token=" + secret,
		},
		{
			name: "query-string-lowercase-keys-and-api-key",
			target: "/Videos/1/stream.mkv?userid=user-1&x-emby-client=Emby%20for%20Samsung" +
				"&x-emby-client-version=2.2.5&x-emby-device-name=Living%20Room%20TV&deviceid=dev-1&api_key=" + secret,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tc.target, nil)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			if got := FromRequest(r); got != want {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestFromRequestWithoutToken(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/emby/System/Info/Public", nil)
	if got := FromRequest(r); got != (Identity{}) {
		t.Errorf("got %+v, want zero identity", got)
	}
}

func TestSanitize(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "Emby Web", "Emby Web"},
		{"control-characters-removed", "Emby\r\n\x00Web\x1b[31m", "EmbyWeb[31m"},
		{"trimmed", "  Emby Web  ", "Emby Web"},
		{"truncated", strings.Repeat("é", 300), strings.Repeat("é", maxFieldRunes)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Sanitize(tc.in); got != tc.want {
				t.Errorf("Sanitize(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRedactText(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"auth-header-quoted", `MediaBrowser Client="Emby Web", Token="` + secret + `"`},
		{"auth-header-bare", `MediaBrowser Client="Emby Web", Token=` + secret},
		{"stream-url-api-key", `"/videos/1/stream.mkv?api_key=` + secret + `&Static=true"`},
		{"stream-url-json-escaped-ampersand", `"/videos/1/master.m3u8?X-Emby-Token=` + secret + `&DeviceId=d"`},
		{"json-access-token", `{"AccessToken": "` + secret + `", "ServerId": "x"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactText(tc.in)
			if strings.Contains(got, secret) {
				t.Errorf("secret survived: %s", got)
			}
			if !strings.Contains(got, Redacted) {
				t.Errorf("no redaction marker: %s", got)
			}
		})
	}
}

func TestRedactTextKeepsOtherFields(t *testing.T) {
	in := `/videos/1/master.m3u8?PlaySessionId=abc&DeviceId=d&api_key=` + secret + `&VideoCodec=h264`
	want := `/videos/1/master.m3u8?PlaySessionId=abc&DeviceId=d&api_key=` + Redacted + `&VideoCodec=h264`
	if got := RedactText(in); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestRedactQuery(t *testing.T) {
	q := url.Values{"X-Emby-Token": {secret}, "API_KEY": {secret}, "UserId": {"u"}}
	got := RedactQuery(q)
	if strings.Contains(got.Encode(), secret) {
		t.Errorf("secret survived: %s", got.Encode())
	}
	if got.Get("UserId") != "u" {
		t.Errorf("UserId changed: %q", got.Get("UserId"))
	}
	if q.Get("X-Emby-Token") != secret {
		t.Error("input was mutated")
	}
}

func TestRedactHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("X-Emby-Token", secret)
	h.Set("Cookie", "session="+secret)
	h.Set("X-Emby-Authorization", `MediaBrowser Client="Emby Web", Token="`+secret+`"`)
	h.Set("User-Agent", "Emby/1.0")
	h.Set("X-Forwarded-For", "203.0.113.9")
	h.Set("X-Real-IP", "203.0.113.9")
	got := RedactHeaders(h)
	for name, values := range got {
		joined := strings.Join(values, " ")
		if strings.Contains(joined, secret) || strings.Contains(joined, "203.0.113.9") {
			t.Errorf("secret or client address survived in %s: %v", name, values)
		}
	}
	if got.Get("User-Agent") != "Emby/1.0" {
		t.Errorf("User-Agent changed: %q", got.Get("User-Agent"))
	}
	if !strings.Contains(got.Get("X-Emby-Authorization"), `Client="Emby Web"`) {
		t.Errorf("auth header lost non-secret fields: %q", got.Get("X-Emby-Authorization"))
	}
	if h.Get("X-Emby-Token") != secret {
		t.Error("input was mutated")
	}
}
