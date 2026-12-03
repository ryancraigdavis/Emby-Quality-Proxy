package substitute

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"emby-policy-proxy/internal/config"
	"emby-policy-proxy/internal/identify"
	"emby-policy-proxy/internal/policy"
)

const kodiAgent = "Kodi/21.2 (Linux; Android 11.0; CoreELEC) App_Bitness/64 Version/21.2"

func TestDeliveryFor(t *testing.T) {
	cases := []struct {
		name      string
		rule      string
		userAgent string
		want      string
	}{
		{"kodi-gets-one-stream", "", kodiAgent, config.DeliveryStream},
		{"other-players-get-the-playlist", "", "SenPlayer/6.3.1", config.DeliveryHLS},
		{"no-user-agent-gets-the-playlist", "", "", config.DeliveryHLS},
		{"rule-overrides-kodi", config.DeliveryHLS, kodiAgent, config.DeliveryHLS},
		{"rule-overrides-default", config.DeliveryStream, "SenPlayer/6.3.1", config.DeliveryStream},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := deliveryFor(policy.Capabilities{Delivery: tc.rule}, identify.Identity{UserAgent: tc.userAgent})
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEmbyIsAskedForTheRightKindOfTranscode(t *testing.T) {
	cases := []struct {
		name      string
		userAgent string
		want      []string
		reject    string
	}{
		{"kodi", kodiAgent, []string{`"Protocol":"http"`, `"Container":"mkv"`}, "SubtitleProfiles"},
		{"senplayer", "SenPlayer/6.3.1", []string{`"Protocol":"hls"`, `"Container":"ts"`, `"ManifestSubtitles":"vtt"`}, `"Protocol":"http"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			emby := &fakeEmby{codec: "av1", bitDepth: "10"}
			r := fileRequest(http.MethodGet, "box-1", "s1")
			r.Header.Set("User-Agent", tc.userAgent)
			serve(newHandler(t, true, io.Discard), emby, r)
			for _, want := range tc.want {
				if !strings.Contains(emby.lastInfoBody, want) {
					t.Errorf("PlaybackInfo body lacks %s: %s", want, emby.lastInfoBody)
				}
			}
			if strings.Contains(emby.lastInfoBody, tc.reject) {
				t.Errorf("PlaybackInfo body contains %s: %s", tc.reject, emby.lastInfoBody)
			}
		})
	}
}

func TestContinuousStreamCountsAsPlaying(t *testing.T) {
	h, emby := swapped(t, io.Discard)
	send(h, emby, http.MethodGet, "/emby/videos/16/stream.mkv?PlaySessionId=emby1&VideoCodec=h264", "", "")
	send(h, emby, http.MethodPost, "/emby/Sessions/Playing/Progress", directReport, "kodi-am6")
	if !strings.Contains(emby.gotReport, `"PlayMethod":"Transcode"`) {
		t.Errorf("report not corrected after the stream was fetched: %s", emby.gotReport)
	}
}
