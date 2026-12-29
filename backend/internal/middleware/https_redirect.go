package middleware

import "net/http"

// HTTPSRedirect redirects plain HTTP requests to HTTPS in production.
// Trusts the X-Forwarded-Proto header set by the reverse proxy (Render/Railway/Fly.io).
func HTTPSRedirect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-Proto") == "http" {
			target := "https://" + r.Host + r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		next.ServeHTTP(w, r)
	})
}
