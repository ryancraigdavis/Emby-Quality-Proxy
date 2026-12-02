package playback

import (
	"encoding/json"
	"reflect"
	"testing"

	"emby-policy-proxy/internal/policy"
)

var (
	blockAll   = policy.Capabilities{AV1: false, MaxBitDepth: 10}
	av1Allowed = policy.Capabilities{AV1: true, MaxBitDepth: 10}
	noAV1Only  = policy.Capabilities{AV1: false}

	av1Block = `{"Type":"Video","Codec":"av1","Conditions":[{"Condition":"LessThanEqual","Property":"Width","Value":"0","IsRequired":true}]}`
	depth10  = `{"Type":"Video","Conditions":[{"Condition":"LessThanEqual","Property":"VideoBitDepth","Value":"10","IsRequired":false}]}`
)

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	obj, ok := decodeObject([]byte(s))
	if !ok {
		t.Fatalf("not a JSON object: %s", s)
	}
	return obj
}

func assertJSONEqual(t *testing.T, got map[string]any, want string) {
	t.Helper()
	if !reflect.DeepEqual(got, decode(t, want)) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("got\n%s\nwant\n%s", gotJSON, want)
	}
}

func TestRewrite(t *testing.T) {
	cases := []struct {
		name        string
		caps        policy.Capabilities
		in          string
		want        string
		wantChanges int
	}{
		{
			name: "removes-av1-and-adds-both-conditions",
			caps: blockAll,
			in: `{"MaxStreamingBitrate":140000000,"DeviceProfile":{
				"DirectPlayProfiles":[{"Container":"mkv","Type":"Video","VideoCodec":"h264,hevc,av1","AudioCodec":"aac"}],
				"TranscodingProfiles":[{"Container":"ts","Type":"Video","VideoCodec":"hevc,av1,h264","Protocol":"hls"}],
				"CodecProfiles":[{"Type":"Video","Codec":"h264","Conditions":[]}]}}`,
			want: `{"MaxStreamingBitrate":140000000,"DeviceProfile":{
				"DirectPlayProfiles":[{"Container":"mkv","Type":"Video","VideoCodec":"h264,hevc","AudioCodec":"aac"}],
				"TranscodingProfiles":[{"Container":"ts","Type":"Video","VideoCodec":"hevc,h264","Protocol":"hls"}],
				"CodecProfiles":[{"Type":"Video","Codec":"h264","Conditions":[]},` + av1Block + `,` + depth10 + `]}}`,
			wantChanges: 4,
		},
		{
			name: "codec-names-are-case-and-space-insensitive",
			caps: noAV1Only,
			in:   `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"video","VideoCodec":"h264, AV1 ,hevc"}]}}`,
			want: `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"video","VideoCodec":"h264,hevc"}],
				"CodecProfiles":[` + av1Block + `]}}`,
			wantChanges: 2,
		},
		{
			name: "av1-only-direct-entry-is-dropped-not-emptied",
			caps: noAV1Only,
			in: `{"DeviceProfile":{"DirectPlayProfiles":[
				{"Container":"webm","Type":"Video","VideoCodec":"av1"},{"Container":"mp4","Type":"Video","VideoCodec":"h264"}]}}`,
			want: `{"DeviceProfile":{"DirectPlayProfiles":[{"Container":"mp4","Type":"Video","VideoCodec":"h264"}],
				"CodecProfiles":[` + av1Block + `]}}`,
			wantChanges: 2,
		},
		{
			name: "av1-only-transcode-target-falls-back-to-h264",
			caps: noAV1Only,
			in:   `{"DeviceProfile":{"TranscodingProfiles":[{"Type":"Video","VideoCodec":"av1","Protocol":"hls"}]}}`,
			want: `{"DeviceProfile":{"TranscodingProfiles":[{"Type":"Video","VideoCodec":"h264","Protocol":"hls"}],
				"CodecProfiles":[` + av1Block + `]}}`,
			wantChanges: 2,
		},
		{
			name: "any-codec-entry-is-kept-and-covered-by-the-block",
			caps: noAV1Only,
			in:   `{"DeviceProfile":{"DirectPlayProfiles":[{"Container":"mkv","Type":"Video"}]}}`,
			want: `{"DeviceProfile":{"DirectPlayProfiles":[{"Container":"mkv","Type":"Video"}],
				"CodecProfiles":[` + av1Block + `]}}`,
			wantChanges: 1,
		},
		{
			name: "audio-entries-untouched",
			caps: noAV1Only,
			in:   `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"Audio","VideoCodec":"av1","AudioCodec":"flac"}]}}`,
			want: `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"Audio","VideoCodec":"av1","AudioCodec":"flac"}],
				"CodecProfiles":[` + av1Block + `]}}`,
			wantChanges: 1,
		},
		{
			name: "av1-allowed-only-limits-bit-depth",
			caps: av1Allowed,
			in:   `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"Video","VideoCodec":"h264,hevc,av1"}]}}`,
			want: `{"DeviceProfile":{"DirectPlayProfiles":[{"Type":"Video","VideoCodec":"h264,hevc,av1"}],
				"CodecProfiles":[` + depth10 + `]}}`,
			wantChanges: 1,
		},
		{
			name:        "no-device-profile-is-left-alone",
			caps:        blockAll,
			in:          `{"MaxStreamingBitrate":140000000,"StartTimeTicks":98765432109876543}`,
			want:        `{"MaxStreamingBitrate":140000000,"StartTimeTicks":98765432109876543}`,
			wantChanges: 0,
		},
		{
			name:        "malformed-profile-sections-do-not-panic",
			caps:        blockAll,
			in:          `{"DeviceProfile":{"DirectPlayProfiles":"oops","TranscodingProfiles":[1,null,"x"],"CodecProfiles":{}}}`,
			want:        `{"DeviceProfile":{"DirectPlayProfiles":"oops","TranscodingProfiles":[1,null,"x"],"CodecProfiles":[` + av1Block + `,` + depth10 + `]}}`,
			wantChanges: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := decode(t, tc.in)
			changes := Rewrite(body, tc.caps)
			if len(changes) != tc.wantChanges {
				t.Errorf("changes = %q, want %d of them", changes, tc.wantChanges)
			}
			assertJSONEqual(t, body, tc.want)
		})
	}
}

func TestRewriteBodyKeepsLargeNumbersExact(t *testing.T) {
	in := `{"StartTimeTicks":98765432109876543,"DeviceProfile":{"MaxStreamingBitrate":140000000}}`
	out, changes := rewriteBody([]byte(in), blockAll)
	if len(changes) == 0 {
		t.Fatal("expected changes")
	}
	got := decode(t, string(out))
	if got["StartTimeTicks"] != json.Number("98765432109876543") {
		t.Errorf("StartTimeTicks = %v", got["StartTimeTicks"])
	}
}

func TestRewriteBodyReturnsOriginalBytes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		caps policy.Capabilities
	}{
		{"empty-body", "", blockAll},
		{"not-json", "UserId=abc", blockAll},
		{"json-array", `[1,2,3]`, blockAll},
		{"json-null", `null`, blockAll},
		{"no-profile", `{"UserId" : "abc"}`, blockAll},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, changes := rewriteBody([]byte(tc.in), tc.caps)
			if string(out) != tc.in || len(changes) != 0 {
				t.Errorf("out %q changes %q, want the input untouched", out, changes)
			}
		})
	}
}
