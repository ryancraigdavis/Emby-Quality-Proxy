// Package identify extracts the self-reported client identity from an Emby request.
package identify

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"emby-policy-proxy/internal/query"
)

const (
	maxFieldRunes  = 128
	tokenHashChars = 12
)

// Identity holds client-supplied values. Every field is attacker-controlled.
type Identity struct {
	Client        string `json:"client"`
	ClientVersion string `json:"client_version"`
	DeviceName    string `json:"device_name"`
	DeviceID      string `json:"device_id"`
	UserID        string `json:"user_id"`
	TokenHash     string `json:"token_hash"`
	UserAgent     string `json:"user_agent"`
}

type source func(key string) string

var authParam = regexp.MustCompile(`(\w+)=(?:"([^"]*)"|([^,\s]*))`)

func FromRequest(r *http.Request) Identity {
	auth := authSource(r.Header)
	head := source(r.Header.Get)
	qs := querySource(r.URL.Query())
	return Identity{
		Client:        Sanitize(first(auth("client"), head("X-Emby-Client"), qs("X-Emby-Client"))),
		ClientVersion: Sanitize(first(auth("version"), head("X-Emby-Client-Version"), qs("X-Emby-Client-Version"))),
		DeviceName:    Sanitize(first(auth("device"), head("X-Emby-Device-Name"), qs("X-Emby-Device-Name"))),
		DeviceID:      Sanitize(first(auth("deviceid"), head("X-Emby-Device-Id"), qs("X-Emby-Device-Id"), qs("DeviceId"))),
		UserID:        Sanitize(first(auth("userid"), qs("UserId"))),
		TokenHash: hashToken(first(auth("token"), head("X-Emby-Token"), head("X-MediaBrowser-Token"),
			qs("X-Emby-Token"), qs("api_key"))),
		UserAgent: Sanitize(r.Header.Get("User-Agent")),
	}
}

func (i Identity) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("client", i.Client),
		slog.String("client_version", i.ClientVersion),
		slog.String("device_name", i.DeviceName),
		slog.String("device_id", i.DeviceID),
		slog.String("user_id", i.UserID),
		slog.String("token_hash", i.TokenHash),
		slog.String("user_agent", i.UserAgent),
	)
}

// Sanitize strips control characters and truncates, for safe logging and display.
func Sanitize(s string) string {
	clean := strings.TrimSpace(strings.Map(dropControl, s))
	runes := []rune(clean)
	if len(runes) > maxFieldRunes {
		return string(runes[:maxFieldRunes])
	}
	return clean
}

func dropControl(r rune) rune {
	if unicode.IsControl(r) {
		return -1
	}
	return r
}

func authSource(h http.Header) source {
	params := parseAuthHeader(h.Get("Authorization"))
	for k, v := range parseAuthHeader(h.Get("X-Emby-Authorization")) {
		params[k] = v
	}
	return func(key string) string { return params[key] }
}

func parseAuthHeader(value string) map[string]string {
	params := map[string]string{}
	for _, m := range authParam.FindAllStringSubmatch(value, -1) {
		params[strings.ToLower(m[1])] = unescape(m[2] + m[3])
	}
	return params
}

func unescape(s string) string {
	decoded, err := url.PathUnescape(s)
	if err != nil {
		return s
	}
	return decoded
}

func querySource(q url.Values) source {
	return func(key string) string { return query.Get(q, key) }
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func hashToken(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])[:tokenHashChars]
}
