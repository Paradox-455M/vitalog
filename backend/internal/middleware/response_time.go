package middleware

import (
	"fmt"
	"net/http"
	"time"
)

type timingWriter struct {
	http.ResponseWriter
	start   time.Time
	written bool
}

func (tw *timingWriter) stamp() {
	if !tw.written {
		tw.written = true
		tw.Header().Set("X-Response-Time", fmt.Sprintf("%dms", time.Since(tw.start).Milliseconds()))
	}
}

func (tw *timingWriter) WriteHeader(status int) {
	tw.stamp()
	tw.ResponseWriter.WriteHeader(status)
}

func (tw *timingWriter) Write(b []byte) (int, error) {
	tw.stamp()
	return tw.ResponseWriter.Write(b)
}

// ResponseTime adds an X-Response-Time header (milliseconds) to every response.
func ResponseTime(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &timingWriter{ResponseWriter: w, start: time.Now()}
		next.ServeHTTP(tw, r)
		tw.stamp() // handles HEAD / empty responses that never call Write
	})
}
