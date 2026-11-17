package identify

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const Redacted = "REDACTED"

var (
	sensitiveQueryKeys = map[string]bool{
		"x-emby-token": true, "x-mediabrowser-token": true, "api_key": true,
		"token": true, "accesstoken": true, "pw": true, "password": true,
	}
	// Tokens, plus client addresses so captured fixtures do not record who connected from where.
	sensitiveHeaders = []string{
		"X-Emby-Token", "X-MediaBrowser-Token", "Cookie", "Set-Cookie",
		"X-Forwarded-For", "X-Real-Ip", "Forwarded",
	}
	authHeaders = []string{"Authorization", "X-Emby-Authorization"}

	quotedToken = regexp.MustCompile(`(?i)(token=")[^"]*"`)
	bareToken   = regexp.MustCompile(`(?i)\b(api_key|x-emby-token|x-mediabrowser-token|accesstoken|token)=[^&",\\\s]+`)
	jsonToken   = regexp.MustCompile(`(?i)("accesstoken"\s*:\s*")[^"]*"`)
)

func RedactQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = redactQueryValues(k, v)
	}
	return out
}

func redactQueryValues(key string, values []string) []string {
	if sensitiveQueryKeys[strings.ToLower(key)] {
		return []string{Redacted}
	}
	return values
}

func RedactHeaders(h http.Header) http.Header {
	out := h.Clone()
	for _, name := range sensitiveHeaders {
		if out.Get(name) != "" {
			out.Set(name, Redacted)
		}
	}
	for _, name := range authHeaders {
		redactHeaderValues(out, name)
	}
	return out
}

func redactHeaderValues(h http.Header, name string) {
	values := h.Values(name)
	for i, v := range values {
		values[i] = RedactText(v)
	}
}

// RedactText removes tokens embedded in free text such as stream URLs inside JSON bodies.
func RedactText(s string) string {
	s = quotedToken.ReplaceAllString(s, `${1}`+Redacted+`"`)
	s = bareToken.ReplaceAllString(s, `${1}=`+Redacted)
	return jsonToken.ReplaceAllString(s, `${1}`+Redacted+`"`)
}
