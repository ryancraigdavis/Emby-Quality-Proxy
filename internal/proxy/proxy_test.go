package proxy

import (
	"bufio"
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

var loopback = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}

func quietLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func newProxy(t *testing.T, upstream http.Handler, trusted []netip.Prefix) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	target, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	resolver := Resolver{Trusted: trusted}
	logger := quietLogger()
	handler := Chain(
		NewForwarder(Options{Upstream: target, Resolver: resolver, Logger: logger}),
		Recover(logger), AccessLog(logger, resolver, "test"),
	)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func TestClientIP(t *testing.T) {
	cases := []struct {
		name    string
		remote  string
		trusted []netip.Prefix
		headers map[string]string
		want    string
	}{
		{"untrusted-peer-ignores-spoofed-xff", "203.0.113.9:5000", nil,
			map[string]string{"X-Forwarded-For": "192.168.1.5", "X-Real-IP": "192.168.1.5"}, "203.0.113.9"},
		{"peer-outside-trusted-range-ignored", "203.0.113.9:5000", loopback,
			map[string]string{"X-Forwarded-For": "192.168.1.5"}, "203.0.113.9"},
		{"trusted-peer-uses-rightmost-xff", "127.0.0.1:5000", loopback,
			map[string]string{"X-Forwarded-For": "192.168.1.5, 198.51.100.7"}, "198.51.100.7"},
		{"trusted-peer-falls-back-to-real-ip", "127.0.0.1:5000", loopback,
			map[string]string{"X-Real-IP": "198.51.100.7"}, "198.51.100.7"},
		{"trusted-peer-garbage-headers-falls-back-to-peer", "127.0.0.1:5000", loopback,
			map[string]string{"X-Forwarded-For": "not-an-ip", "X-Real-IP": "nope"}, "127.0.0.1"},
		{"ipv4-mapped-peer-unmapped", "[::ffff:203.0.113.9]:5000", nil, nil, "203.0.113.9"},
		{"ipv6-forwarded", "127.0.0.1:5000", loopback,
			map[string]string{"X-Forwarded-For": "2001:db8::1"}, "2001:db8::1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remote
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			if got := (Resolver{Trusted: tc.trusted}).ClientIP(r).String(); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestForwardingHeaders(t *testing.T) {
	cases := []struct {
		name      string
		trusted   []netip.Prefix
		wantXFF   string
		wantProto string
	}{
		{"untrusted-peer-headers-overwritten", nil, "127.0.0.1", "http"},
		{"trusted-peer-headers-honoured", loopback, "198.51.100.7", "https"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var seen *http.Request
			srv := newProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Clone(r.Context()) }), tc.trusted)
			req, _ := http.NewRequest(http.MethodGet, srv.URL+"/emby/System/Info?X-Emby-Token=t", nil)
			req.Host = "emby.example.com"
			req.Header.Set("X-Forwarded-For", "192.168.1.5, 198.51.100.7")
			req.Header.Set("X-Real-IP", "192.168.1.5")
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("Forwarded", "for=192.168.1.5")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			got := map[string]string{
				"X-Forwarded-For": seen.Header.Get("X-Forwarded-For"), "X-Real-IP": seen.Header.Get("X-Real-IP"),
				"X-Forwarded-Proto": seen.Header.Get("X-Forwarded-Proto"), "X-Forwarded-Host": seen.Header.Get("X-Forwarded-Host"),
				"Forwarded": seen.Header.Get("Forwarded"), "Host": seen.Host, "URI": seen.RequestURI,
			}
			want := map[string]string{
				"X-Forwarded-For": tc.wantXFF, "X-Real-IP": tc.wantXFF, "X-Forwarded-Proto": tc.wantProto,
				"X-Forwarded-Host": "emby.example.com", "Forwarded": "", "Host": "emby.example.com",
				"URI": "/emby/System/Info?X-Emby-Token=t",
			}
			for k, w := range want {
				if got[k] != w {
					t.Errorf("%s = %q, want %q", k, got[k], w)
				}
			}
		})
	}
}

func TestRangeRequestsPassThrough(t *testing.T) {
	content := []byte("0123456789")
	srv := newProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "movie.mkv", time.Unix(0, 0), bytes.NewReader(content))
	}), nil)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/Videos/1/stream.mkv?static=true", nil)
	req.Header.Set("Range", "bytes=2-5")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(body) != "2345" {
		t.Errorf("status %d body %q, want 206 %q", resp.StatusCode, body, "2345")
	}
	if got := resp.Header.Get("Content-Range"); got != "bytes 2-5/10" {
		t.Errorf("Content-Range = %q", got)
	}
	if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Errorf("Accept-Ranges = %q", got)
	}
}

func TestStreamingIsNotBuffered(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	srv := newProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		<-release
		io.WriteString(w, "second")
	}), nil)
	t.Cleanup(unblock)
	resp, err := http.Get(srv.URL + "/Videos/1/stream.mkv")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	chunk := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, chunk); err != nil || string(chunk) != "first" {
		t.Fatalf("first chunk %q err %v; response was buffered", chunk, err)
	}
	unblock()
	rest, _ := io.ReadAll(resp.Body)
	if string(rest) != "second" {
		t.Errorf("rest = %q", rest)
	}
}

func TestWebSocketUpgradePassesThrough(t *testing.T) {
	srv := newProxy(t, http.HandlerFunc(echoAfterUpgrade), nil)
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(conn, "GET /embywebsocket?api_key=t HTTP/1.1\r\nHost: emby.example.com\r\n"+
		"Connection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}
	io.WriteString(conn, "ping")
	echo := make([]byte, 4)
	if _, err := io.ReadFull(reader, echo); err != nil || string(echo) != "ping" {
		t.Errorf("echo %q err %v", echo, err)
	}
}

func echoAfterUpgrade(w http.ResponseWriter, r *http.Request) {
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	rw.Flush()
	io.Copy(conn, rw)
}

func TestUpstreamDownReturns502(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	target, _ := url.Parse(dead.URL)
	dead.Close()
	logger := quietLogger()
	srv := httptest.NewServer(Chain(NewForwarder(Options{Upstream: target, Logger: logger}), Recover(logger)))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/emby/System/Ping")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", resp.StatusCode)
	}
}

func TestRecoverTurnsPanicInto502(t *testing.T) {
	boom := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })
	rec := httptest.NewRecorder()
	Chain(boom, Recover(quietLogger())).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
}
