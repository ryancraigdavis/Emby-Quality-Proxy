// Package proxy forwards requests to Emby without buffering and with forwarding headers
// rebuilt from the real peer address.
package proxy

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

type Options struct {
	Upstream *url.URL
	Resolver Resolver
	Logger   *slog.Logger
}

type forwarder struct {
	Options
}

func NewForwarder(o Options) http.Handler {
	f := forwarder{o}
	return &httputil.ReverseProxy{
		Rewrite:       f.rewrite,
		Transport:     newTransport(),
		FlushInterval: -1,
		ErrorHandler:  f.onError,
		ErrorLog:      slog.NewLogLogger(o.Logger.Handler(), slog.LevelWarn),
	}
}

// rewrite runs after ReverseProxy has already dropped inbound Forwarded and X-Forwarded-* headers.
func (f forwarder) rewrite(pr *httputil.ProxyRequest) {
	pr.SetURL(f.Upstream)
	pr.Out.Host = pr.In.Host
	client := f.Resolver.ClientIP(pr.In).String()
	pr.Out.Header.Set("X-Forwarded-For", client)
	pr.Out.Header.Set("X-Real-IP", client)
	pr.Out.Header.Set("X-Forwarded-Proto", f.Resolver.Proto(pr.In))
	pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
}

func (f forwarder) onError(w http.ResponseWriter, r *http.Request, err error) {
	f.Logger.Log(r.Context(), errorLevel(err), "upstream error", "path", r.URL.Path, "error", err.Error())
	w.WriteHeader(http.StatusBadGateway)
}

func errorLevel(err error) slog.Level {
	if errors.Is(err, context.Canceled) {
		return slog.LevelDebug
	}
	return slog.LevelError
}

func newTransport() *http.Transport {
	return &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		DisableCompression:  true,
		MaxIdleConns:        256,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
	}
}
