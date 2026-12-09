package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var staticFS embed.FS

type freshnessResponse struct {
	OK                bool   `json:"ok"`
	StatusCode        int    `json:"status_code"`
	LatencyMS         int64  `json:"latency_ms"`
	LatestPublishedAt string `json:"latest_published_at,omitempty"`
	LatestTitle       string `json:"latest_title,omitempty"`
	AgeMinutes        *int64 `json:"age_minutes,omitempty"`
	CheckedAt         string `json:"checked_at"`
	Error             string `json:"error,omitempty"`
}

type feedRecommendationsEnvelope struct {
	Data struct {
		Items []struct {
			Title       string `json:"title"`
			PublishedAt string `json:"published_at"`
			CreatedAt   string `json:"created_at"`
		} `json:"items"`
	} `json:"data"`
	Items []struct {
		Title       string `json:"title"`
		PublishedAt string `json:"published_at"`
		CreatedAt   string `json:"created_at"`
	} `json:"items"`
}

type server struct {
	vmBaseURL   string
	feedURL     string
	httpClient  *http.Client
	mu          sync.Mutex
	cachedAt    time.Time
	cachedFresh freshnessResponse
}

func main() {
	listenAddr := flag.String("listen", "127.0.0.1:8429", "HTTP listen address")
	vmURL := flag.String("vm", "http://100.85.33.102:8428", "VictoriaMetrics base URL")
	feedURL := flag.String("feed-url", "https://api.aroen.eu.cc/api/v1/feed/recommendations?limit=1", "Feed URL for freshness check")
	flag.Parse()

	s := &server{
		vmBaseURL: strings.TrimRight(*vmURL, "/"),
		feedURL:   *feedURL,
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/api/freshness", s.handleFreshness)
	mux.HandleFunc("/api/v1/query", s.handleVMProxy("/api/v1/query"))
	mux.HandleFunc("/api/v1/query_range", s.handleVMProxy("/api/v1/query_range"))

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("messagefeed-obs-ui listening on %s (vm=%s)", *listenAddr, s.vmBaseURL)
	if err := httpSrv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("index.html")
	if err != nil {
		http.Error(w, "missing ui", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *server) handleVMProxy(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		target, err := url.Parse(s.vmBaseURL + path)
		if err != nil {
			http.Error(w, "invalid vm url", http.StatusInternalServerError)
			return
		}
		target.RawQuery = r.URL.RawQuery

		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			http.Error(w, "build request failed", http.StatusInternalServerError)
			return
		}
		resp, err := s.httpClient.Do(req)
		if err != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "error": err.Error()})
			return
		}
		defer resp.Body.Close()

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 4<<20))
	}
}

func (s *server) handleFreshness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	if !s.cachedAt.IsZero() && time.Since(s.cachedAt) < 20*time.Second {
		cached := s.cachedFresh
		s.mu.Unlock()
		writeJSON(w, cached)
		return
	}
	s.mu.Unlock()

	res := s.fetchFreshness(r.Context())
	s.mu.Lock()
	s.cachedAt = time.Now()
	s.cachedFresh = res
	s.mu.Unlock()
	writeJSON(w, res)
}

func (s *server) fetchFreshness(ctx context.Context) freshnessResponse {
	now := time.Now().UTC()
	out := freshnessResponse{
		CheckedAt: now.Format(time.RFC3339),
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, s.feedURL, nil)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	start := time.Now()
	resp, err := s.httpClient.Do(req)
	out.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer resp.Body.Close()
	out.StatusCode = resp.StatusCode
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		out.Error = "http status " + resp.Status
		return out
	}
	var env feedRecommendationsEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		out.Error = err.Error()
		return out
	}
	items := env.Data.Items
	if len(items) == 0 {
		items = env.Items
	}
	out.OK = true
	if len(items) > 0 {
		ts := strings.TrimSpace(items[0].PublishedAt)
		if ts == "" {
			ts = strings.TrimSpace(items[0].CreatedAt)
		}
		out.LatestPublishedAt = ts
		out.LatestTitle = items[0].Title
		if parsed, parseErr := time.Parse(time.RFC3339, ts); parseErr == nil {
			mins := int64(now.Sub(parsed.UTC()).Minutes())
			if mins < 0 {
				mins = 0
			}
			out.AgeMinutes = &mins
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
