// Package substitute handles players that fetch the original file without asking Emby first.
// When the file is something the player may not receive directly, the request is redirected
// to a transcode that Emby prepares on the player's behalf.
package substitute

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"emby-policy-proxy/internal/identify"
	"emby-policy-proxy/internal/playback"
	"emby-policy-proxy/internal/policy"
	"emby-policy-proxy/internal/query"
	"emby-policy-proxy/internal/streams"
)

const maxAnswerBytes = 5 << 20

// transcodeOnly is the capability list sent to Emby for the player: no direct video play,
// HLS with H.264, common audio copied, text subtitles offered in the playlist.
var transcodeOnly = map[string]any{
	"DeviceProfile": map[string]any{
		"MaxStreamingBitrate": 120000000,
		"DirectPlayProfiles":  []any{map[string]any{"Type": "Audio"}},
		"TranscodingProfiles": []any{map[string]any{
			"Container": "ts", "Type": "Video", "VideoCodec": "h264", "AudioCodec": "aac,ac3,eac3,mp3",
			"Protocol": "hls", "Context": "Streaming", "ManifestSubtitles": "vtt",
		}},
		"SubtitleProfiles": []any{map[string]any{"Format": "vtt", "Method": "Hls"}},
	},
}

// passedOn are the query keys copied from the file request to the PlaybackInfo call.
var passedOn = []string{"api_key", "X-Emby-Token", "X-Emby-Client", "X-Emby-Device-Id", "X-Emby-Device-Name",
	"X-Emby-Client-Version", "DeviceId", "MediaSourceId"}

type Handler struct {
	Policy  policy.Policy
	Enforce bool
	Logger  *slog.Logger
	Now     func() time.Time
	cache   cache
	swaps   registry
}

func (h *Handler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isFileFetch(r) {
			h.intercept(w, r, next)
			return
		}
		h.observe(r)
		next.ServeHTTP(w, r)
	})
}

// observe handles the requests that follow a swap: fetching the transcode and reporting on it.
func (h *Handler) observe(r *http.Request) {
	if isSegmentFetch(r) {
		h.noteUse(r)
	}
	if isPlayReport(r) {
		h.correctReport(r)
	}
}

func isFileFetch(r *http.Request) bool {
	fetch := r.Method == http.MethodGet || r.Method == http.MethodHead
	return fetch && streams.Classify(r.URL.Path, r.URL.Query()) == streams.KindDirect
}

func (h *Handler) intercept(w http.ResponseWriter, r *http.Request, next http.Handler) {
	id := identify.FromRequest(r)
	decision := h.Policy.For(id)
	if decision.Unrestricted() {
		next.ServeHTTP(w, r)
		return
	}
	location := h.verdict(r, next, id, decision)
	if location == "" || !h.Enforce {
		next.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

// verdict returns the transcode location for a blocked file, or "" when the file may be sent.
func (h *Handler) verdict(r *http.Request, next http.Handler, id identify.Identity, decision policy.Decision) string {
	key := cacheKey(r, id)
	if v, ok := h.cache.get(key, h.Now()); ok {
		return v.location
	}
	reason, transcodingURL, ok := h.askEmby(r, next, decision.Capabilities)
	if !ok {
		return ""
	}
	location := ""
	if reason != "" && transcodingURL != "" {
		location = embyPrefix(r.URL.Path) + transcodingURL
		h.remember(r, id, decision, transcodingURL)
	}
	h.cache.put(key, location, h.Now())
	h.log(r, id, decision, reason, location)
	return location
}

// remember registers the swap so later stream fetches and play reports can be tied to it.
func (h *Handler) remember(r *http.Request, id identify.Identity, decision policy.Decision, transcodingURL string) {
	if !h.Enforce {
		return
	}
	h.swaps.add(swap{
		transcodeSession: sessionOf(transcodingURL),
		playerSession:    query.Get(r.URL.Query(), "PlaySessionId"),
		deviceID:         id.DeviceID,
		item:             streams.ItemID(r.URL.Path),
		player:           decision.Player,
		expires:          h.Now().Add(blockedTTL),
	}, h.Now())
}

func sessionOf(transcodingURL string) string {
	u, err := url.Parse(transcodingURL)
	if err != nil {
		return ""
	}
	return query.Get(u.Query(), "PlaySessionId")
}

func cacheKey(r *http.Request, id identify.Identity) string {
	q := r.URL.Query()
	return strings.Join([]string{id.DeviceID, id.TokenHash, streams.ItemID(r.URL.Path),
		query.Get(q, "MediaSourceId"), query.Get(q, "PlaySessionId")}, "|")
}

// askEmby makes a PlaybackInfo call as the player and reads the media's codec and bit depth
// from the answer. ok is false when Emby's answer cannot be used; the file is then sent as is.
func (h *Handler) askEmby(r *http.Request, next http.Handler, caps policy.Capabilities) (reason, transcodingURL string, ok bool) {
	answer := &recorder{header: http.Header{}}
	next.ServeHTTP(answer, playbackInfoRequest(r))
	response, parsed := playback.DecodeObject(answer.body.Bytes())
	if answer.status != http.StatusOK || !parsed {
		h.Logger.Warn("file request not checked: PlaybackInfo failed", "path", r.URL.Path, "status", answer.status)
		return "", "", false
	}
	reason, transcodingURL = playback.Blocked(response, query.Get(r.URL.Query(), "MediaSourceId"), caps)
	return reason, transcodingURL, true
}

func playbackInfoRequest(r *http.Request) *http.Request {
	body, _ := json.Marshal(transcodeOnly)
	req := r.Clone(r.Context())
	req.Method = http.MethodPost
	req.URL = &url.URL{Path: "/emby/Items/" + streams.ItemID(r.URL.Path) + "/PlaybackInfo", RawQuery: playbackInfoQuery(r.URL.Query())}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	for _, name := range []string{"Range", "If-Range", "Accept-Encoding", "If-Modified-Since", "If-None-Match"} {
		req.Header.Del(name)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

func playbackInfoQuery(original url.Values) string {
	q := url.Values{"IsPlayback": {"true"}, "AutoOpenLiveStream": {"false"}}
	for _, key := range passedOn {
		if value := query.Get(original, key); value != "" {
			q.Set(key, value)
		}
	}
	return q.Encode()
}

// embyPrefix keeps the redirect under /emby when the player used that prefix.
func embyPrefix(path string) string {
	if strings.HasPrefix(strings.ToLower(path), "/emby/") {
		return "/emby"
	}
	return ""
}

func (h *Handler) log(r *http.Request, id identify.Identity, decision policy.Decision, reason, location string) {
	h.Logger.LogAttrs(r.Context(), slog.LevelInfo, "file request decision",
		slog.String("player", decision.Player),
		slog.String("item", streams.ItemID(r.URL.Path)),
		slog.String("blocked_for", reason),
		slog.Bool("substituted", location != "" && h.Enforce),
		slog.Bool("enforced", h.Enforce),
		slog.String("transcode", identify.RedactText(location)),
		slog.Any("identity", id),
	)
}

// recorder collects Emby's PlaybackInfo answer in memory.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (rec *recorder) Header() http.Header { return rec.header }

func (rec *recorder) WriteHeader(status int) { rec.status = status }

func (rec *recorder) Write(p []byte) (int, error) {
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	if rec.body.Len()+len(p) <= maxAnswerBytes {
		rec.body.Write(p)
	}
	return len(p), nil
}

func (rec *recorder) Flush() {}
