package proxy

import (
	"log/slog"
	"net/http"
	"time"

	"emby-policy-proxy/internal/identify"
	"emby-policy-proxy/internal/streams"
)

type Middleware func(http.Handler) http.Handler

// Chain applies middlewares so that the first one listed is outermost.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

func Recover(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer handlePanic(logger, w, r)
			next.ServeHTTP(w, r)
		})
	}
}

func handlePanic(logger *slog.Logger, w http.ResponseWriter, r *http.Request) {
	rec := recover()
	if rec == nil {
		return
	}
	if rec == http.ErrAbortHandler {
		panic(rec)
	}
	logger.Error("handler panic", "path", r.URL.Path, "panic", rec)
	w.WriteHeader(http.StatusBadGateway)
}

type countingWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (c *countingWriter) WriteHeader(status int) {
	c.status = status
	c.ResponseWriter.WriteHeader(status)
}

func (c *countingWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	n, err := c.ResponseWriter.Write(p)
	c.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach Flush and Hijack on the real writer.
func (c *countingWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// AccessLog writes one line per request. Segments and unclassified traffic log at debug.
func AccessLog(logger *slog.Logger, resolver Resolver, listener string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			cw := &countingWriter{ResponseWriter: w}
			next.ServeHTTP(cw, r)
			kind := streams.Classify(r.URL.Path, r.URL.Query())
			logger.LogAttrs(r.Context(), levelFor(kind), "request",
				slog.String("listener", listener),
				slog.String("kind", string(kind)),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("query", identify.RedactQuery(r.URL.Query()).Encode()),
				slog.Int("status", cw.status),
				slog.Int64("bytes", cw.bytes),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
				slog.String("client_ip", resolver.ClientIP(r).String()),
				slog.String("range", r.Header.Get("Range")),
				slog.Any("identity", identify.FromRequest(r)),
			)
		})
	}
}

func levelFor(kind streams.Kind) slog.Level {
	if kind == streams.KindSegment || kind == streams.KindOther {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}
