// Package playback edits PlaybackInfo requests and responses so that Emby transcodes
// what a player is not allowed to receive directly.
package playback

import (
	"strconv"
	"strings"

	"emby-policy-proxy/internal/policy"
)

const (
	codecAV1       = "av1"
	fallbackCodec  = "h264"
	typeVideo      = "Video"
	directProfiles = "DirectPlayProfiles"
	transcodes     = "TranscodingProfiles"
	codecProfiles  = "CodecProfiles"
)

// Rewrite edits the DeviceProfile inside a decoded PlaybackInfo request and reports each
// change. A request without a DeviceProfile is left alone: Emby ignores every other lever.
func Rewrite(body map[string]any, caps policy.Capabilities) []string {
	profile, ok := body["DeviceProfile"].(map[string]any)
	if !ok {
		return nil
	}
	var changes []string
	if !caps.AV1 {
		changes = append(changes, blockCodec(profile, codecAV1)...)
	}
	if caps.MaxBitDepth > 0 {
		changes = append(changes, limitBitDepth(profile, caps.MaxBitDepth))
	}
	return changes
}

func blockCodec(profile map[string]any, codec string) []string {
	var changes []string
	if dropFromDirectPlay(profile, codec) {
		changes = append(changes, "removed "+codec+" from "+directProfiles)
	}
	if dropFromTranscodeTargets(profile, codec) {
		changes = append(changes, "removed "+codec+" from "+transcodes)
	}
	appendCodecProfile(profile, map[string]any{
		"Type": typeVideo, "Codec": codec,
		"Conditions": []any{condition("Width", "0", true)},
	})
	return append(changes, "added "+codec+" block to "+codecProfiles)
}

func limitBitDepth(profile map[string]any, max int) string {
	appendCodecProfile(profile, map[string]any{
		"Type":       typeVideo,
		"Conditions": []any{condition("VideoBitDepth", strconv.Itoa(max), false)},
	})
	return "added bit depth <= " + strconv.Itoa(max) + " to " + codecProfiles
}

func condition(property, value string, required bool) map[string]any {
	return map[string]any{"Condition": "LessThanEqual", "Property": property, "Value": value, "IsRequired": required}
}

func appendCodecProfile(profile map[string]any, entry map[string]any) {
	existing, _ := profile[codecProfiles].([]any)
	profile[codecProfiles] = append(existing, entry)
}

// dropFromDirectPlay removes the codec from every video entry. An entry left with no codecs
// is deleted, because Emby reads an empty list as "any codec".
func dropFromDirectPlay(profile map[string]any, codec string) bool {
	entries, _ := profile[directProfiles].([]any)
	kept := make([]any, 0, len(entries))
	changed := false
	for _, entry := range entries {
		remaining, removed := withoutCodec(entry, codec)
		changed = changed || removed
		if removed && remaining == "" {
			continue
		}
		kept = append(kept, entry)
	}
	if changed {
		profile[directProfiles] = kept
	}
	return changed
}

// dropFromTranscodeTargets stops Emby from "transcoding" by copying the blocked codec.
func dropFromTranscodeTargets(profile map[string]any, codec string) bool {
	entries, _ := profile[transcodes].([]any)
	changed := false
	for _, entry := range entries {
		remaining, removed := withoutCodec(entry, codec)
		changed = changed || removed
		if removed && remaining == "" {
			entry.(map[string]any)["VideoCodec"] = fallbackCodec
		}
	}
	return changed
}

// withoutCodec strips the codec from a video entry's VideoCodec list in place.
func withoutCodec(entry any, codec string) (remaining string, removed bool) {
	m, ok := entry.(map[string]any)
	if !ok || !isVideo(m) {
		return "", false
	}
	list, _ := m["VideoCodec"].(string)
	kept := filterCodecs(list, codec)
	if len(kept) == len(splitCodecs(list)) {
		return list, false
	}
	m["VideoCodec"] = strings.Join(kept, ",")
	return strings.Join(kept, ","), true
}

func isVideo(entry map[string]any) bool {
	kind, _ := entry["Type"].(string)
	return strings.EqualFold(kind, typeVideo)
}

func splitCodecs(list string) []string {
	var out []string
	for _, c := range strings.Split(list, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func filterCodecs(list, codec string) []string {
	var kept []string
	for _, c := range splitCodecs(list) {
		if !strings.EqualFold(c, codec) {
			kept = append(kept, c)
		}
	}
	return kept
}
