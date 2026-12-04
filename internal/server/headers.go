package server

import (
	"net/http"
	"strings"
)

// dashboardPolicy is the Content-Security-Policy of every response that does
// not set its own (the API docs page does). It says where the dashboard may
// load from and send to: the dashboard's own origin, GitHub's avatar host and
// inline images, so a script that gets into the page cannot send the token
// anywhere else. A document may not be framed, take a <base>, or load
// plugins.
//
// It has no script-src or style-src. The sandboxed frame of an agent's page
// is a srcdoc document, which inherits this policy and needs inline script and
// style (docs/requirements/pages.md), so a script-src strict enough to stop
// injected inline script would stop every page. That waits for pages served
// from a content origin of their own (pages.md 2.3).
const dashboardPolicy = "base-uri 'self'; connect-src 'self'; font-src 'self'; form-action 'self'; frame-ancestors 'none'; " +
	"img-src 'self' data: blob: https://avatars.githubusercontent.com; object-src 'none'; worker-src 'self' blob:"

// hstsValue is a year, without includeSubDomains: the operator's other
// subdomains are not this server's to pin.
const hstsValue = "max-age=31536000"

// securityHeaders sets the browser-facing headers on every response. A
// handler that sets one itself keeps its own value. Strict-Transport-Security
// is sent only when the public URL is https: over plain http a browser ignores
// it, and a local setup must not pin a host to https.
func securityHeaders(publicURL string, next http.Handler) http.Handler {
	hsts := strings.HasPrefix(strings.ToLower(publicURL), "https://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", dashboardPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if hsts {
			h.Set("Strict-Transport-Security", hstsValue)
		}
		next.ServeHTTP(w, r)
	})
}
