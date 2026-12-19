package api

import (
	"net/http"
	"strings"
)

// webUISecurityPolicy is the Content-Security-Policy for the BookTorr Web UI
// document and its static assets. Blob/srcdoc iframes created by the built-in
// reader (foliate-js) inherit this policy, so untrusted EPUB/FB2/MOBI markup
// cannot run inline or embedded scripts. Keep this string in sync with the
// <meta http-equiv="Content-Security-Policy"> tag in frontend/index.html.
// style-src and connect-src include blob:/data: because foliate-js rewrites
// book stylesheets to blob: URLs and fetches FB2 cover images (data:/blob:
// URLs) with fetch(); neither scheme is matched by 'self'.
const webUISecurityPolicy = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline' blob: https://fonts.googleapis.com; img-src 'self' data: blob: http: https:; font-src 'self' data: blob: https://fonts.gstatic.com; connect-src 'self' blob: data: http: https:; media-src 'self' blob:; frame-src 'self' blob: data:; child-src 'self' blob: data:; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'"

// webSecurityHeadersMiddleware adds browser security headers to every response
// except the REST API (including token-protected downloads and cover images,
// which are consumed as images/fetch data, not as documents). It must run
// before authMiddleware so even an authentication challenge or static-file
// redirect carries the headers.
func webSecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAPIPath(r.URL.Path) {
			h := w.Header()
			h.Set("Content-Security-Policy", webUISecurityPolicy)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "same-origin")
		}
		next.ServeHTTP(w, r)
	})
}

func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}
