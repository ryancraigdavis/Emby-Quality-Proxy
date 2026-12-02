package substitute

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// reportSink records the play report Emby would receive.
type reportSink struct {
	fakeEmby
	gotReport string
	gotLength int64
}

func (s *reportSink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(strings.ToLower(r.URL.Path), "/sessions/playing") {
		s.fakeEmby.ServeHTTP(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s.gotReport, s.gotLength = string(body), r.ContentLength
	w.WriteHeader(http.StatusNoContent)
}

const directReport = `{"ItemId":"16","MediaSourceId":"mediasource_16","PlaySessionId":"player-1","PlayMethod":"DirectPlay","PositionTicks":98765432109876543}`

func send(h *Handler, emby http.Handler, method, target, body, device string) {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if device != "" {
		r.Header.Set("X-Emby-Device-Id", device)
	}
	h.Middleware(emby).ServeHTTP(httptest.NewRecorder(), r)
}

// swapped sets up a handler where the box "kodi-am6" has been redirected for item 16.
func swapped(t *testing.T, logs io.Writer) (*Handler, *reportSink) {
	t.Helper()
	h := newHandler(t, true, logs)
	emby := &reportSink{fakeEmby: fakeEmby{codec: "av1", bitDepth: "10"}}
	serve(h, &emby.fakeEmby, fileRequest(http.MethodGet, "kodi-am6", "player-1"))
	return h, emby
}

func fetchSegment(h *Handler, emby http.Handler) {
	send(h, emby, http.MethodGet, "/emby/videos/16/hls1/main/0.ts?PlaySessionId=emby1", "", "")
}

func TestReportIsCorrectedOnceTheTranscodeIsPlaying(t *testing.T) {
	cases := []struct {
		name string
		path string
	}{
		{"start", "/emby/Sessions/Playing"},
		{"progress", "/emby/Sessions/Playing/Progress"},
		{"stopped-without-emby-prefix", "/Sessions/Playing/Stopped"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, emby := swapped(t, io.Discard)
			fetchSegment(h, emby)
			send(h, emby, http.MethodPost, tc.path, directReport, "kodi-am6")
			for _, want := range []string{`"PlaySessionId":"emby1"`, `"PlayMethod":"Transcode"`, `"PositionTicks":98765432109876543`, `"ItemId":"16"`} {
				if !strings.Contains(emby.gotReport, want) {
					t.Errorf("report %s lacks %s", emby.gotReport, want)
				}
			}
			if emby.gotLength != int64(len(emby.gotReport)) {
				t.Errorf("Content-Length %d for %d bytes", emby.gotLength, len(emby.gotReport))
			}
		})
	}
}

func TestReportIsLeftAlone(t *testing.T) {
	big := `{"PlaySessionId":"player-1","ItemId":"16","Pad":"` + strings.Repeat("x", maxReportBytes) + `"}`
	cases := []struct {
		name        string
		playSegment bool
		playlist    bool
		report      string
		device      string
	}{
		{"before-any-video-is-fetched", false, false, directReport, "kodi-am6"},
		{"after-only-the-playlist-is-fetched", false, true, directReport, "kodi-am6"},
		{"another-box-playing-another-item", true, false, `{"ItemId":"99","PlaySessionId":"other","PlayMethod":"DirectPlay"}`, "other-box"},
		{"same-box-playing-another-item", true, false, `{"ItemId":"99","PlaySessionId":"other","PlayMethod":"DirectPlay"}`, "kodi-am6"},
		{"not-json", true, false, "PlaySessionId=player-1", "kodi-am6"},
		{"over-size-limit", true, false, big, "kodi-am6"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, emby := swapped(t, io.Discard)
			if tc.playlist {
				send(h, emby, http.MethodGet, "/emby/videos/16/main.m3u8?PlaySessionId=emby1", "", "")
			}
			if tc.playSegment {
				fetchSegment(h, emby)
			}
			send(h, emby, http.MethodPost, "/emby/Sessions/Playing/Progress", tc.report, tc.device)
			if emby.gotReport != tc.report {
				t.Errorf("report changed: %d bytes, want the original %d", len(emby.gotReport), len(tc.report))
			}
		})
	}
}

func TestReportMatchedByDeviceAndItemWhenSessionIdDiffers(t *testing.T) {
	h, emby := swapped(t, io.Discard)
	fetchSegment(h, emby)
	send(h, emby, http.MethodPost, "/emby/Sessions/Playing/Progress", `{"ItemId":16,"PlaySessionId":"something-else"}`, "kodi-am6")
	if !strings.Contains(emby.gotReport, `"PlaySessionId":"emby1"`) || !strings.Contains(emby.gotReport, `"PlayMethod":"Transcode"`) {
		t.Errorf("report not corrected: %s", emby.gotReport)
	}
}

func TestUseIsLoggedOnce(t *testing.T) {
	var logs bytes.Buffer
	h, emby := swapped(t, &logs)
	fetchSegment(h, emby)
	fetchSegment(h, emby)
	send(h, emby, http.MethodGet, "/emby/videos/16/hls1/main/0.ts?PlaySessionId=unknown", "", "")
	if got := strings.Count(logs.String(), "substituted stream in use"); got != 1 {
		t.Errorf("logged %d times, want 1: %s", got, logs.String())
	}
}

func TestNewPlayReplacesTheEarlierSwap(t *testing.T) {
	h, emby := swapped(t, io.Discard)
	fetchSegment(h, emby)
	serve(h, &emby.fakeEmby, fileRequest(http.MethodGet, "kodi-am6", "player-2"))
	send(h, emby, http.MethodPost, "/emby/Sessions/Playing/Progress", directReport, "kodi-am6")
	if emby.gotReport != directReport {
		t.Errorf("report corrected from a swap that was replaced and not yet playing: %s", emby.gotReport)
	}
}

func TestObserveModeNeverCorrectsReports(t *testing.T) {
	h := newHandler(t, false, io.Discard)
	emby := &reportSink{fakeEmby: fakeEmby{codec: "av1", bitDepth: "10"}}
	serve(h, &emby.fakeEmby, fileRequest(http.MethodGet, "kodi-am6", "player-1"))
	fetchSegment(h, emby)
	send(h, emby, http.MethodPost, "/emby/Sessions/Playing/Progress", directReport, "kodi-am6")
	if emby.gotReport != directReport {
		t.Errorf("report changed in observe mode: %s", emby.gotReport)
	}
}
