package playback

import (
	"encoding/json"
	"fmt"
	"strings"

	"emby-policy-proxy/internal/policy"
)

// Result describes what Verify found in a PlaybackInfo response.
type Result struct {
	Changes    []string // direct play removed because a transcode was on offer
	Unenforced []string // direct play left in place because Emby offered nothing else
}

// Verify checks every media source in a decoded PlaybackInfo response against the player's
// capabilities and withdraws direct play where Emby still offers it for blocked media.
func Verify(response map[string]any, caps policy.Capabilities) Result {
	var result Result
	sources, _ := response["MediaSources"].([]any)
	for _, s := range sources {
		if source, ok := s.(map[string]any); ok {
			result.check(source, caps)
		}
	}
	return result
}

func (r *Result) check(source map[string]any, caps policy.Capabilities) {
	reason := violation(videoStream(source), caps)
	if reason == "" || !offersDirect(source) {
		return
	}
	label := fmt.Sprintf("source %v: %s", source["Id"], reason)
	if url, _ := source["TranscodingUrl"].(string); url == "" {
		r.Unenforced = append(r.Unenforced, label+" offered for direct play, no transcode available")
		return
	}
	source["SupportsDirectPlay"] = false
	source["SupportsDirectStream"] = false
	delete(source, "DirectStreamUrl")
	r.Changes = append(r.Changes, label+" direct play withdrawn")
}

func offersDirect(source map[string]any) bool {
	play, _ := source["SupportsDirectPlay"].(bool)
	stream, _ := source["SupportsDirectStream"].(bool)
	return play || stream
}

func videoStream(source map[string]any) map[string]any {
	streams, _ := source["MediaStreams"].([]any)
	for _, s := range streams {
		if stream, ok := s.(map[string]any); ok && isVideo(stream) {
			return stream
		}
	}
	return nil
}

func violation(video map[string]any, caps policy.Capabilities) string {
	codec, _ := video["Codec"].(string)
	if !caps.AV1 && strings.EqualFold(codec, codecAV1) {
		return "av1"
	}
	if depth := bitDepth(video); caps.MaxBitDepth > 0 && depth > caps.MaxBitDepth {
		return fmt.Sprintf("%d-bit video", depth)
	}
	return ""
}

func bitDepth(video map[string]any) int {
	number, ok := video["BitDepth"].(json.Number)
	if !ok {
		return 0
	}
	depth, _ := number.Int64()
	return int(depth)
}

// Blocked reports why a media source may not be played directly ("" when it may) together
// with the transcode URL Emby offers for it. An empty mediaSourceID means the first source.
func Blocked(response map[string]any, mediaSourceID string, caps policy.Capabilities) (reason, transcodingURL string) {
	source := findSource(response, mediaSourceID)
	transcodingURL, _ = source["TranscodingUrl"].(string)
	return violation(videoStream(source), caps), transcodingURL
}

func findSource(response map[string]any, id string) map[string]any {
	sources, _ := response["MediaSources"].([]any)
	for _, s := range sources {
		source, ok := s.(map[string]any)
		if ok && (id == "" || source["Id"] == id) {
			return source
		}
	}
	return nil
}

// DecodeObject parses a JSON object, keeping numbers exactly as written.
func DecodeObject(data []byte) (map[string]any, bool) {
	return decodeObject(data)
}

// EncodeObject writes a JSON object back out, returning fallback if that fails.
func EncodeObject(obj map[string]any, fallback []byte) []byte {
	return encodeObject(obj, fallback)
}
