package streams

import (
	"net/url"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		query string
		want  Kind
	}{
		{"playbackinfo-emby-prefix", "/emby/Items/73084/PlaybackInfo", "UserId=u", KindPlaybackInfo},
		{"playbackinfo-no-prefix-lowercase", "/items/73084/playbackinfo", "", KindPlaybackInfo},
		{"playbackinfo-mediabrowser-prefix", "/mediabrowser/Items/1/PlaybackInfo", "", KindPlaybackInfo},
		{"static-stream-is-direct", "/emby/Videos/1/stream.mkv", "static=true&MediaSourceId=m", KindDirect},
		{"static-key-case-insensitive", "/Videos/1/stream", "Static=True", KindDirect},
		{"original-is-direct", "/emby/videos/1/original.mkv", "", KindDirect},
		{"download-is-direct", "/emby/Items/1/Download", "", KindDirect},
		{"file-is-direct", "/Items/1/File", "", KindDirect},
		{"static-audio-is-direct", "/Audio/9/stream.flac", "static=true", KindDirect},
		{"non-static-stream-is-transcode", "/Videos/1/stream.ts", "VideoCodec=h264", KindTranscode},
		{"master-playlist", "/emby/videos/1/master.m3u8", "VideoBitrate=4000000", KindTranscode},
		{"main-playlist", "/Videos/1/main.m3u8", "", KindTranscode},
		{"live-playlist", "/Videos/1/live.m3u8", "", KindTranscode},
		{"hls-segment", "/emby/videos/1/hls1/main/0.ts", "", KindSegment},
		{"authenticate-by-name", "/emby/Users/AuthenticateByName", "", KindAuth},
		{"authenticate-by-id", "/Users/abc/Authenticate", "", KindAuth},
		{"connect", "/emby/Connect/Exchange", "", KindAuth},
		{"images-are-other", "/emby/Items/1/Images/Primary", "", KindOther},
		{"subtitles-are-other", "/Videos/1/m/Subtitles/2/Stream.srt", "", KindOther},
		{"websocket-is-other", "/embywebsocket", "", KindOther},
		{"emby-prefix-needs-separator", "/embyItems/1/PlaybackInfo", "", KindOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			if got := Classify(tc.path, q); got != tc.want {
				t.Errorf("Classify(%q, %q) = %q, want %q", tc.path, tc.query, got, tc.want)
			}
		})
	}
}

func TestItemID(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"items", "/emby/Items/73084/PlaybackInfo", "73084"},
		{"videos", "/Videos/abc/stream.mkv", "abc"},
		{"audio", "/emby/Audio/9/stream", "9"},
		{"unrelated", "/emby/System/Info", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ItemID(tc.path); got != tc.want {
				t.Errorf("ItemID(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}
