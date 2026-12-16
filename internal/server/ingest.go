package server

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Leo-Zh9/vantage/internal/analytics"
)

// IngestPath is where an app's hook sends copies of its request metadata.
const IngestPath = "/_vantage/ingest"

// Ingest limits. A hook batches a few seconds of traffic into one request.
const (
	maxIngestBody   = 256 << 10
	maxIngestEvents = 500
)

// IngestEvent is one request as the app saw it. Only metadata: never a body,
// a cookie, an auth header or a query string.
type IngestEvent struct {
	IP       string  `json:"ip"`
	Method   string  `json:"method"`
	Host     string  `json:"host"`
	Path     string  `json:"path"`
	UA       string  `json:"ua"`
	Ref      string  `json:"ref"`
	Status   int     `json:"status"` // 0 = unknown (a hook that runs before the response)
	MS       float64 `json:"ms"`
	Bytes    int64   `json:"bytes"`
	Prefetch bool    `json:"prefetch"`
}

// Ingest accepts a JSON array of events with a Bearer token and hands them to
// the engine without waiting on it: the hook on the other side must never be
// held up. normalize applies the same path rules as proxied traffic.
func Ingest(obs interface{ Observe(analytics.Event) }, token string, normalize func(string) string) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		// An empty token means a private-network collector (-ingest-private):
		// the network is the boundary, and any Authorization header is ignored.
		if token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var events []IngestEvent
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxIngestBody))
		if err := dec.Decode(&events); err != nil {
			code := http.StatusBadRequest
			if strings.Contains(err.Error(), "too large") {
				code = http.StatusRequestEntityTooLarge
			}
			http.Error(w, "bad batch", code)
			return
		}
		if len(events) > maxIngestEvents {
			http.Error(w, "too many events", http.StatusRequestEntityTooLarge)
			return
		}
		for _, e := range events {
			path := e.Path
			if i := strings.IndexByte(path, '?'); i >= 0 { // never keep a query string
				path = path[:i]
			}
			obs.Observe(analytics.Event{
				IP: e.IP, Method: e.Method, Host: e.Host, Path: normalize(path),
				UserAgent: e.UA, Referer: e.Ref, Prefetch: e.Prefetch, Status: e.Status,
				Latency: time.Duration(e.MS * float64(time.Millisecond)), Bytes: e.Bytes,
			})
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
