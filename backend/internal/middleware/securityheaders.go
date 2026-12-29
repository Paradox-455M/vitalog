package middleware

import "net/http"

// SecurityHeaders adds defensive HTTP headers to every response.
// CSP is scoped to the Vitalog frontend and Supabase endpoints.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		// HSTS: tell browsers to always use HTTPS for 2 years (TLS 1.3 enforcement at infra layer).
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		h.Set("Content-Security-Policy",
			"default-src 'self'; "+
				"script-src 'self' https://checkout.razorpay.com; "+
				"connect-src 'self' https://*.supabase.co; "+
				"img-src 'self' data:; "+
				"frame-src 'self' https://api.razorpay.com; "+
				"frame-ancestors 'none'",
		)
		next.ServeHTTP(w, r)
	})
}
