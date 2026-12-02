package playback

import (
	"strconv"
	"testing"

	"emby-policy-proxy/internal/policy"
)

func source(id, codec string, bitDepth int, direct bool, transcodingURL string) string {
	s := `{"Id":"` + id + `","SupportsDirectPlay":` + strconv.FormatBool(direct) + `,"SupportsDirectStream":` + strconv.FormatBool(direct) +
		`,"MediaStreams":[{"Type":"Audio","Codec":"aac"},{"Type":"Video","Codec":"` + codec + `","BitDepth":` + strconv.Itoa(bitDepth) + `}]`
	if direct {
		s += `,"DirectStreamUrl":"/videos/1/stream.mkv?Static=true"`
	}
	if transcodingURL != "" {
		s += `,"TranscodingUrl":"` + transcodingURL + `"`
	}
	return s + `}`
}

func response(sources ...string) string {
	out := `{"PlaySessionId":"p1","MediaSources":[`
	for i, s := range sources {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out + `]}`
}

const hls = "/videos/1/master.m3u8?VideoCodec=h264"

func TestVerify(t *testing.T) {
	cases := []struct {
		name           string
		caps           policy.Capabilities
		source         string
		wantDirect     bool
		wantChanges    int
		wantUnenforced int
	}{
		{"allowed-media-untouched", blockAll, source("m1", "hevc", 10, true, ""), true, 0, 0},
		{"av1-already-transcode-only", blockAll, source("m1", "av1", 10, false, hls), false, 0, 0},
		{"av1-direct-with-transcode-is-withdrawn", blockAll, source("m1", "AV1", 8, true, hls), false, 1, 0},
		{"av1-direct-without-transcode-is-reported", blockAll, source("m1", "av1", 8, true, ""), true, 0, 1},
		{"12-bit-direct-with-transcode-is-withdrawn", blockAll, source("m1", "hevc", 12, true, hls), false, 1, 0},
		{"12-bit-direct-without-transcode-is-reported", blockAll, source("m1", "hevc", 12, true, ""), true, 0, 1},
		{"av1-allowed-player-keeps-direct-play", av1Allowed, source("m1", "av1", 10, true, hls), true, 0, 0},
		{"av1-allowed-player-still-limited-to-10-bit", av1Allowed, source("m1", "av1", 12, true, hls), false, 1, 0},
		{"no-bit-depth-limit", noAV1Only, source("m1", "hevc", 12, true, hls), true, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := decode(t, response(tc.source))
			result := Verify(resp, tc.caps)
			if len(result.Changes) != tc.wantChanges || len(result.Unenforced) != tc.wantUnenforced {
				t.Errorf("changes %q unenforced %q, want %d and %d", result.Changes, result.Unenforced, tc.wantChanges, tc.wantUnenforced)
			}
			src := resp["MediaSources"].([]any)[0].(map[string]any)
			if src["SupportsDirectPlay"] != tc.wantDirect || src["SupportsDirectStream"] != tc.wantDirect {
				t.Errorf("direct play/stream = %v/%v, want %v", src["SupportsDirectPlay"], src["SupportsDirectStream"], tc.wantDirect)
			}
			if _, has := src["DirectStreamUrl"]; has != tc.wantDirect {
				t.Errorf("DirectStreamUrl present = %v, want %v", has, tc.wantDirect)
			}
		})
	}
}

func TestVerifyChecksEachSourceSeparately(t *testing.T) {
	resp := decode(t, response(source("ok", "h264", 8, true, ""), source("bad", "av1", 10, true, hls)))
	result := Verify(resp, blockAll)
	if len(result.Changes) != 1 {
		t.Fatalf("changes = %q, want 1", result.Changes)
	}
	sources := resp["MediaSources"].([]any)
	if sources[0].(map[string]any)["SupportsDirectPlay"] != true || sources[1].(map[string]any)["SupportsDirectPlay"] != false {
		t.Errorf("wrong source changed: %v", sources)
	}
}

func TestVerifyToleratesOddResponses(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"no-media-sources", `{"ErrorCode":"NoCompatibleStream"}`},
		{"media-sources-not-a-list", `{"MediaSources":"x"}`},
		{"source-without-streams", `{"MediaSources":[{"Id":"m1","SupportsDirectPlay":true}]}`},
		{"audio-only-source", `{"MediaSources":[{"Id":"m1","SupportsDirectPlay":true,"MediaStreams":[{"Type":"Audio","Codec":"flac"}]}]}`},
		{"bit-depth-missing", `{"MediaSources":[{"Id":"m1","SupportsDirectPlay":true,"MediaStreams":[{"Type":"Video","Codec":"hevc"}]}]}`},
		{"junk-entries", `{"MediaSources":[null,1,{"MediaStreams":[null,"x"]}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := Verify(decode(t, tc.body), blockAll)
			if len(result.Changes)+len(result.Unenforced) != 0 {
				t.Errorf("unexpected findings: %+v", result)
			}
		})
	}
}
