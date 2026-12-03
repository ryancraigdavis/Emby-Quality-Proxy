package substitute

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"emby-policy-proxy/internal/identify"
	"emby-policy-proxy/internal/playback"
	"emby-policy-proxy/internal/query"
	"emby-policy-proxy/internal/streams"
)

const maxReportBytes = 64 << 10

var playReport = regexp.MustCompile(`^/sessions/playing(/progress|/stopped)?$`)

func isPlayReport(r *http.Request) bool {
	return r.Method == http.MethodPost && playReport.MatchString(streams.Normalize(r.URL.Path))
}

// isVideoFetch is true when the player fetches transcoded video: an HLS chunk or a continuous
// transcode stream. Loading a playlist does not count, since it proves nothing about playback.
func isVideoFetch(r *http.Request) bool {
	kind := streams.Classify(r.URL.Path, r.URL.Query())
	playlist := strings.HasSuffix(streams.Normalize(r.URL.Path), ".m3u8")
	return kind == streams.KindSegment || (kind == streams.KindTranscode && !playlist)
}

// noteUse logs the first time a player actually fetches video from a swapped-in transcode.
func (h *Handler) noteUse(r *http.Request) {
	s, first := h.swaps.markInUse(query.Get(r.URL.Query(), "PlaySessionId"))
	if !first {
		return
	}
	h.Logger.LogAttrs(r.Context(), slog.LevelInfo, "substituted stream in use",
		slog.String("player", s.player), slog.String("item", s.item), slog.String("device_id", s.deviceID))
}

// correctReport rewrites a player's "now playing" report for a swapped play. The player
// believes it is playing the file directly; without this Emby's dashboard would say so too,
// and Emby would not stop the transcode when playback ends.
func (h *Handler) correctReport(r *http.Request) {
	original, err := io.ReadAll(io.LimitReader(r.Body, maxReportBytes+1))
	replaceBody(r, original, r.Body)
	report, ok := playback.DecodeObject(original)
	if err != nil || !ok || len(original) > maxReportBytes {
		return
	}
	s, found := h.swaps.forReport(text(report["PlaySessionId"]), identify.FromRequest(r).DeviceID, text(report["ItemId"]))
	if !found {
		return
	}
	report["PlaySessionId"] = s.transcodeSession
	report["PlayMethod"] = "Transcode"
	replaceBody(r, playback.EncodeObject(report, original), http.NoBody)
}

// replaceBody puts body back on the request, followed by whatever is still unread in rest.
func replaceBody(r *http.Request, body []byte, rest io.ReadCloser) {
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), rest), rest}
	if rest == http.NoBody {
		r.ContentLength = int64(len(body))
		r.TransferEncoding = nil
		r.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
}

func text(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
