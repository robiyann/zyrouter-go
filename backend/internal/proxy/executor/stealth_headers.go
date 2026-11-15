package executor

import (
	"net/http"
	"net/url"
	"sort"

	fhttp "github.com/bogdanfinn/fhttp"
)

// stealthPseudoHeaderOrder is the HTTP/2 pseudo-header order Chrome uses.
var stealthPseudoHeaderOrder = []string{":method", ":authority", ":scheme", ":path"}

// stealthSetOrdered writes values onto an fhttp header set in the given order.
func stealthSetOrdered(header fhttp.Header, order []string, values map[string]string) {
	for _, name := range order {
		value, ok := values[name]
		if !ok {
			continue
		}
		header.Append(name, value)
	}
	named := make(map[string]bool, len(order))
	for _, name := range order {
		named[name] = true
	}
	extra := make([]string, 0, len(values))
	for name := range values {
		if !named[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range extra {
		header.Append(name, values[name])
	}
}

// stealthProxyFrom recovers the proxy a connection was assigned.
func stealthProxyFrom(reference *http.Client, target string) string {
	if reference == nil {
		return ""
	}
	transport, ok := reference.Transport.(*http.Transport)
	if !ok || transport.Proxy == nil {
		return ""
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return ""
	}
	proxyURL, err := transport.Proxy(&http.Request{URL: parsed})
	if err != nil || proxyURL == nil {
		return ""
	}
	return proxyURL.String()
}
