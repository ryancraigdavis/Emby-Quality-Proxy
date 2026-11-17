// Package streams classifies Emby request paths.
package streams

import (
	"net/url"
	"regexp"
	"strings"

	"emby-policy-proxy/internal/query"
)

type Kind string

const (
	KindPlaybackInfo Kind = "playbackinfo"
	KindDirect       Kind = "direct"
	KindTranscode    Kind = "transcode"
	KindSegment      Kind = "segment"
	KindAuth         Kind = "auth"
	KindOther        Kind = "other"
)

type rule struct {
	kind    Kind
	pattern *regexp.Regexp
	static  *bool
}

var (
	yes = true
	no  = false

	streamPath = regexp.MustCompile(`^/(videos|audio)/[^/]+/stream(\.[a-z0-9]+)?$`)
	itemPath   = regexp.MustCompile(`^/(?:items|videos|audio)/([^/]+)`)

	rules = []rule{
		{kind: KindPlaybackInfo, pattern: regexp.MustCompile(`^/items/[^/]+/playbackinfo$`)},
		{kind: KindDirect, pattern: regexp.MustCompile(`^/(videos|audio)/[^/]+/original(\.[a-z0-9]+)?$`)},
		{kind: KindDirect, pattern: regexp.MustCompile(`^/items/[^/]+/(download|file)$`)},
		{kind: KindDirect, pattern: streamPath, static: &yes},
		{kind: KindTranscode, pattern: streamPath, static: &no},
		{kind: KindTranscode, pattern: regexp.MustCompile(`^/(videos|audio)/[^/]+/(master|main|live)\.m3u8$`)},
		{kind: KindSegment, pattern: regexp.MustCompile(`^/(videos|audio)/[^/]+/hls[^/]*/`)},
		{kind: KindAuth, pattern: regexp.MustCompile(`^/(users/authenticatebyname|users/[^/]+/authenticate|connect/.*)$`)},
	}
)

// Normalize lowercases the path and strips the optional /emby or /mediabrowser prefix.
func Normalize(path string) string {
	p := strings.ToLower(path)
	for _, prefix := range []string{"/emby", "/mediabrowser"} {
		if rest, ok := strings.CutPrefix(p, prefix); ok && strings.HasPrefix(rest, "/") {
			return rest
		}
	}
	return p
}

func Classify(path string, q url.Values) Kind {
	p := Normalize(path)
	static := strings.EqualFold(query.Get(q, "static"), "true")
	for _, r := range rules {
		if r.matches(p, static) {
			return r.kind
		}
	}
	return KindOther
}

func (r rule) matches(path string, static bool) bool {
	if r.static != nil && *r.static != static {
		return false
	}
	return r.pattern.MatchString(path)
}

// ItemID returns the item id segment of an /Items, /Videos or /Audio path, or "".
func ItemID(path string) string {
	m := itemPath.FindStringSubmatch(Normalize(path))
	if m == nil {
		return ""
	}
	return m[1]
}
