package playback

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"emby-policy-proxy/internal/identify"
	"emby-policy-proxy/internal/policy"
	"emby-policy-proxy/internal/streams"
)

type Handler struct {
	Policy  policy.Policy
	Enforce bool
	MaxBody int64
	Logger  *slog.Logger
}

// Middleware intercepts PlaybackInfo calls and passes everything else straight through.
func (h *Handler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if streams.Classify(r.URL.Path, r.URL.Query()) != streams.KindPlaybackInfo {
			next.ServeHTTP(w, r)
			return
		}
		h.intercept(w, r, next)
	})
}

func (h *Handler) intercept(w http.ResponseWriter, r *http.Request, next http.Handler) {
	decision := h.Policy.For(identify.FromRequest(r))
	if decision.Unrestricted() {
		next.ServeHTTP(w, r)
		return
	}
	h.handle(w, r, next, decision)
}

func (h *Handler) handle(w http.ResponseWriter, r *http.Request, next http.Handler, decision policy.Decision) {
	original, complete := readBody(r, h.MaxBody)
	if !complete {
		h.Logger.Warn("playbackinfo body over limit, passed through unchanged", "path", r.URL.Path)
		next.ServeHTTP(w, r)
		return
	}
	rewritten, requestChanges := rewriteBody(original, decision.Capabilities)
	setBody(r, h.choose(original, rewritten))
	r.Header.Del("Accept-Encoding")

	buffered := &bufferedResponse{ResponseWriter: w, limit: h.MaxBody}
	next.ServeHTTP(buffered, r)
	result := h.finish(buffered, decision.Capabilities)
	h.log(r, decision, requestChanges, result)
}

// choose returns the body to send: the edited one only when enforcing.
func (h *Handler) choose(original, edited []byte) []byte {
	if h.Enforce {
		return edited
	}
	return original
}

func (h *Handler) finish(b *bufferedResponse, caps policy.Capabilities) Result {
	if b.spilled {
		return Result{}
	}
	body := b.buf.Bytes()
	patched, result := verifyBody(b, caps)
	b.send(h.choose(body, patched))
	return result
}

func (h *Handler) log(r *http.Request, decision policy.Decision, requestChanges []string, result Result) {
	h.Logger.LogAttrs(r.Context(), h.logLevel(requestChanges, result), "playbackinfo decision",
		slog.String("player", decision.Player),
		slog.Bool("av1_allowed", decision.AV1),
		slog.Int("max_bit_depth", decision.MaxBitDepth),
		slog.Bool("enforced", h.Enforce),
		slog.String("item", streams.ItemID(r.URL.Path)),
		slog.Any("request_changes", requestChanges),
		slog.Any("response_changes", result.Changes),
		slog.Any("unenforced", result.Unenforced),
		slog.Any("identity", identify.FromRequest(r)),
	)
}

// logLevel warns only when enforcing: in observe mode the request was not edited, so Emby
// offering direct play is expected.
func (h *Handler) logLevel(requestChanges []string, result Result) slog.Level {
	if h.Enforce && len(result.Unenforced) > 0 {
		return slog.LevelWarn
	}
	if len(requestChanges)+len(result.Changes) > 0 {
		return slog.LevelInfo
	}
	return slog.LevelDebug
}

// readBody reads the whole request body when it fits in max and always leaves r.Body readable.
func readBody(r *http.Request, max int64) ([]byte, bool) {
	buf, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil || int64(len(buf)) > max {
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(buf), r.Body), r.Body}
		return nil, false
	}
	return buf, true
}

func setBody(r *http.Request, body []byte) {
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	r.TransferEncoding = nil
	if len(body) > 0 {
		r.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
}

// rewriteBody returns the edited request body, or the original when it is not a JSON object,
// nothing changed, or the edit failed.
func rewriteBody(original []byte, caps policy.Capabilities) (out []byte, changes []string) {
	defer func() {
		if recover() != nil {
			out, changes = original, nil
		}
	}()
	body, ok := decodeObject(original)
	if !ok {
		return original, nil
	}
	changes = Rewrite(body, caps)
	if len(changes) == 0 {
		return original, nil
	}
	return encodeObject(body, original), changes
}

func verifyBody(b *bufferedResponse, caps policy.Capabilities) (out []byte, result Result) {
	original := b.buf.Bytes()
	defer func() {
		if recover() != nil {
			out, result = original, Result{}
		}
	}()
	response, ok := decodeObject(original)
	if !ok || b.status != http.StatusOK || b.Header().Get("Content-Encoding") != "" {
		return original, Result{}
	}
	result = Verify(response, caps)
	if len(result.Changes) == 0 {
		return original, result
	}
	return encodeObject(response, original), result
}

// decodeObject keeps numbers as written so that large ids and tick counts survive a round trip.
func decodeObject(data []byte) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

func encodeObject(obj map[string]any, fallback []byte) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return fallback
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

// bufferedResponse holds the upstream answer so it can be checked before the player sees it.
// A response larger than limit is not a PlaybackInfo answer worth parsing: it spills through.
type bufferedResponse struct {
	http.ResponseWriter
	status  int
	buf     bytes.Buffer
	limit   int64
	spilled bool
}

func (b *bufferedResponse) WriteHeader(status int) {
	b.status = status
	if b.spilled {
		b.ResponseWriter.WriteHeader(status)
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	if !b.spilled && int64(b.buf.Len()+len(p)) > b.limit {
		b.spill()
	}
	if b.spilled {
		return b.ResponseWriter.Write(p)
	}
	return b.buf.Write(p)
}

func (b *bufferedResponse) spill() {
	b.spilled = true
	b.ResponseWriter.WriteHeader(b.status)
	b.ResponseWriter.Write(b.buf.Bytes())
	b.buf.Reset()
}

// Flush is deliberately a no-op while buffering, so the proxy cannot push headers early.
func (b *bufferedResponse) Flush() {
	if b.spilled {
		http.NewResponseController(b.ResponseWriter).Flush()
	}
}

func (b *bufferedResponse) send(body []byte) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	b.Header().Set("Content-Length", strconv.Itoa(len(body)))
	b.ResponseWriter.WriteHeader(b.status)
	b.ResponseWriter.Write(body)
}
