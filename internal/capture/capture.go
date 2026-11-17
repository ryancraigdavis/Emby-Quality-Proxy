// Package capture saves sanitized PlaybackInfo request/response pairs for use as fixtures.
package capture

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"emby-policy-proxy/internal/identify"
	"emby-policy-proxy/internal/streams"
)

const timestampLayout = "20060102T150405.000000000Z"

var unsafeSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

type Recorder struct {
	Dir     string
	MaxBody int64
	Logger  *slog.Logger
	Now     func() time.Time
}

type Record struct {
	CapturedAt      string              `json:"captured_at"`
	Method          string              `json:"method"`
	Path            string              `json:"path"`
	Query           map[string][]string `json:"query"`
	Headers         map[string][]string `json:"headers"`
	Identity        identify.Identity   `json:"identity"`
	RequestBody     json.RawMessage     `json:"request_body"`
	Status          int                 `json:"status"`
	ResponseHeaders map[string][]string `json:"response_headers"`
	ResponseBody    json.RawMessage     `json:"response_body"`
}

func (rec *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if streams.Classify(r.URL.Path, r.URL.Query()) != streams.KindPlaybackInfo {
			next.ServeHTTP(w, r)
			return
		}
		rec.capture(w, r, next)
	})
}

func (rec *Recorder) capture(w http.ResponseWriter, r *http.Request, next http.Handler) {
	record := Record{
		CapturedAt: rec.Now().UTC().Format(time.RFC3339Nano),
		Method:     r.Method,
		Path:       r.URL.Path,
		Query:      identify.RedactQuery(r.URL.Query()),
		Headers:    identify.RedactHeaders(r.Header),
		Identity:   identify.FromRequest(r),
	}
	record.RequestBody = encodeBody(rec.teeRequest(r), "")
	r.Header.Del("Accept-Encoding")
	tee := &teeWriter{ResponseWriter: w, body: bounded{max: rec.MaxBody}}
	next.ServeHTTP(tee, r)
	record.Status = tee.status
	record.ResponseHeaders = identify.RedactHeaders(w.Header())
	record.ResponseBody = encodeBody(&tee.body, w.Header().Get("Content-Encoding"))
	rec.save(record)
}

// teeRequest reads up to MaxBody bytes and puts them back so the upstream sees the full body.
func (rec *Recorder) teeRequest(r *http.Request) *bounded {
	buf, _ := io.ReadAll(io.LimitReader(r.Body, rec.MaxBody+1))
	r.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(buf), r.Body), Closer: r.Body}
	body := &bounded{max: rec.MaxBody}
	body.Write(buf)
	return body
}

func (rec *Recorder) save(record Record) {
	if err := rec.write(record); err != nil {
		rec.Logger.Warn("capture not saved", "error", err.Error())
	}
}

func (rec *Recorder) write(record Record) error {
	dir := filepath.Join(rec.Dir, slug(record.Identity.Client))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	name := rec.Now().UTC().Format(timestampLayout) + "-" + slug(streams.ItemID(record.Path)) + ".json"
	return os.WriteFile(filepath.Join(dir, name), data, 0o640)
}

func slug(s string) string {
	clean := strings.Trim(unsafeSlugChars.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if clean == "" {
		return "unknown"
	}
	return clean
}

func encodeBody(body *bounded, contentEncoding string) json.RawMessage {
	if note := body.omission(contentEncoding); note != "" {
		return quote(note)
	}
	text := identify.RedactText(body.buf.String())
	if json.Valid([]byte(text)) {
		return json.RawMessage(text)
	}
	return quote(text)
}

func quote(s string) json.RawMessage {
	data, _ := json.Marshal(s)
	return data
}

type replayBody struct {
	io.Reader
	io.Closer
}

// bounded keeps a copy of written bytes until the limit is exceeded, then drops everything.
type bounded struct {
	buf  bytes.Buffer
	max  int64
	over bool
}

func (b *bounded) Write(p []byte) {
	if b.over {
		return
	}
	if int64(b.buf.Len()+len(p)) > b.max {
		b.over = true
		b.buf.Reset()
		return
	}
	b.buf.Write(p)
}

func (b *bounded) omission(contentEncoding string) string {
	if b.over {
		return "<omitted: body over capture limit>"
	}
	if contentEncoding != "" {
		return "<omitted: content-encoding " + contentEncoding + ">"
	}
	return ""
}

type teeWriter struct {
	http.ResponseWriter
	status int
	body   bounded
}

func (t *teeWriter) WriteHeader(status int) {
	t.status = status
	t.ResponseWriter.WriteHeader(status)
}

func (t *teeWriter) Write(p []byte) (int, error) {
	if t.status == 0 {
		t.status = http.StatusOK
	}
	t.body.Write(p)
	return t.ResponseWriter.Write(p)
}

func (t *teeWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }
