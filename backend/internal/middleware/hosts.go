package middleware

import (
	"net/http"
	"strings"
)

// The dashboard at panel.<domain> sends its model requests to api.<domain>,
// like every other client. With any other host name both share one address.

// APIBaseURL returns the address for model requests, or "" for the same one.
func APIBaseURL(r *http.Request) string {
	if rest, ok := strings.CutPrefix(strings.ToLower(r.Host), "panel."); ok {
		return forwardedScheme(r) + "://api." + rest
	}
	return ""
}

// isOwnPanel reports whether the origin is the dashboard of this API host.
func isOwnPanel(r *http.Request, origin string) bool {
	rest, ok := strings.CutPrefix(strings.ToLower(r.Host), "api.")
	return ok && strings.EqualFold(origin, forwardedScheme(r)+"://panel."+rest)
}
