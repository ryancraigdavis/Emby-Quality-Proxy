// Package query reads URL query values the way Emby does: key names are case-insensitive.
package query

import (
	"net/url"
	"strings"
)

func Get(q url.Values, key string) string {
	for k, v := range q {
		if strings.EqualFold(k, key) && len(v) > 0 {
			return v[0]
		}
	}
	return ""
}
