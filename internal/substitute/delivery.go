package substitute

import (
	"strings"

	"emby-policy-proxy/internal/config"
	"emby-policy-proxy/internal/identify"
	"emby-policy-proxy/internal/policy"
)

const (
	maxBitrate    = 120000000
	streamAudio   = "aac,ac3,eac3,mp3"
	transcodeTo   = "h264"
	kodiUserAgent = "kodi"
)

// deliveryFor picks how to replace a blocked file. Kodi reads the address as one file and
// cannot follow a playlist, so it gets a continuous stream unless the rules say otherwise.
func deliveryFor(caps policy.Capabilities, id identify.Identity) string {
	if caps.Delivery != "" {
		return caps.Delivery
	}
	if strings.Contains(strings.ToLower(id.UserAgent), kodiUserAgent) {
		return config.DeliveryStream
	}
	return config.DeliveryHLS
}

// profileFor is the capability list sent to Emby on the player's behalf: no direct video
// play, and a single way to transcode.
func profileFor(delivery string) map[string]any {
	profile := map[string]any{
		"MaxStreamingBitrate": maxBitrate,
		"DirectPlayProfiles":  []any{map[string]any{"Type": "Audio"}},
		"TranscodingProfiles": []any{streamTarget()},
	}
	if delivery == config.DeliveryHLS {
		profile["TranscodingProfiles"] = []any{hlsTarget()}
		profile["SubtitleProfiles"] = []any{map[string]any{"Format": "vtt", "Method": "Hls"}}
	}
	return map[string]any{"DeviceProfile": profile}
}

// hlsTarget is a seekable playlist with text subtitles offered alongside.
func hlsTarget() map[string]any {
	return map[string]any{
		"Container": "ts", "Type": "Video", "VideoCodec": transcodeTo, "AudioCodec": streamAudio,
		"Protocol": "hls", "Context": "Streaming", "ManifestSubtitles": "vtt",
	}
}

// streamTarget is one continuous MKV: it carries the duration but cannot be seeked.
func streamTarget() map[string]any {
	return map[string]any{
		"Container": "mkv", "Type": "Video", "VideoCodec": transcodeTo, "AudioCodec": streamAudio,
		"Protocol": "http", "Context": "Streaming",
	}
}
