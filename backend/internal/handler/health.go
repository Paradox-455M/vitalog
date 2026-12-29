package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type HealthHandler struct {
	pool        *pgxpool.Pool
	analyserURL string
	startedAt   time.Time
}

func NewHealthHandler(pool *pgxpool.Pool, analyserURL string) *HealthHandler {
	return &HealthHandler{pool: pool, analyserURL: analyserURL, startedAt: time.Now()}
}

// Check returns a minimal public health response.
// DB status is intentionally omitted to avoid leaking infrastructure topology.
func (h *HealthHandler) Check(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// DetailedCheck is an authenticated endpoint that checks DB + analyser connectivity.
// Used by ops tooling — never exposed publicly.
func (h *HealthHandler) DetailedCheck(w http.ResponseWriter, r *http.Request) {
	type result struct {
		DB       string `json:"db"`
		Analyser string `json:"analyser"`
		UptimeS  int64  `json:"uptime_s"`
	}

	res := result{
		DB:       "ok",
		Analyser: "ok",
		UptimeS:  int64(time.Since(h.startedAt).Seconds()),
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	if err := h.pool.Ping(ctx); err != nil {
		res.DB = "error"
	}

	analyserHealthURL := h.analyserURL + "/health"
	if u, err := url.Parse(h.analyserURL); err == nil {
		u.Path = "/health"
		analyserHealthURL = u.String()
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, analyserHealthURL, nil)
	client := &http.Client{Timeout: 3 * time.Second}
	if resp, err := client.Do(req); err != nil || resp.StatusCode >= 500 {
		res.Analyser = "unreachable"
	}

	respondJSON(w, http.StatusOK, res)
}
