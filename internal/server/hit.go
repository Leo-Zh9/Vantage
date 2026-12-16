package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Leo-Zh9/vantage/internal/analytics"
	"github.com/Leo-Zh9/vantage/internal/proxy"
)

// HitPath takes page-view beacons straight from browsers:
//
//	navigator.sendBeacon("https://<vantage>/_vantage/hit",
//	  JSON.stringify({p: location.pathname, r: document.referrer}))
//
// It is out of the page's way entirely: the browser sends it after the page
// has loaded and never waits for an answer. Unlike /_vantage/ingest it needs
// no token, so it only takes a path and a referrer, only from pages on the
// -site-hosts list, and at most hitsPerMinute per client IP.
const HitPath = "/_vantage/hit"

const (
	maxHitBody    = 2 << 10
	hitsPerMinute = 30
)

type hitLimiter struct {
	mu    sync.Mutex
	seen  map[string][]time.Time
	limit int
}

func (l *hitLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.seen) > 10000 { // bound memory under a flood of distinct IPs
		for k, ts := range l.seen {
			if now.Sub(ts[len(ts)-1]) >= time.Minute {
				delete(l.seen, k)
			}
		}
	}
	ts := l.seen[ip]
	cut := 0
	for cut < len(ts) && now.Sub(ts[cut]) >= time.Minute {
		cut++
	}
	ts = ts[cut:]
	if len(ts) >= l.limit {
		l.seen[ip] = ts
		return false
	}
	l.seen[ip] = append(ts, now)
	return true
}

// Hit returns the beacon handler. hosts are the site's hostnames; a beacon
// whose Origin is not one of them is refused.
func Hit(obs interface{ Observe(analytics.Event) }, hosts []string, normalize func(string) string) http.Handler {
	allowed := map[string]bool{}
	for _, h := range hosts {
		allowed[strings.ToLower(h)] = true
	}
	lim := &hitLimiter{seen: map[string][]time.Time{}, limit: hitsPerMinute}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		u, err := url.Parse(origin)
		if err != nil || !allowed[strings.ToLower(u.Hostname())] {
			http.Error(w, "unknown site", http.StatusForbidden)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "POST")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		ip := proxy.ClientIP(r)
		if !lim.allow(ip, time.Now()) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		var b struct {
			P string `json:"p"`
			R string `json:"r"`
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHitBody))
		if err != nil || json.Unmarshal(body, &b) != nil || !strings.HasPrefix(b.P, "/") {
			http.Error(w, "bad beacon", http.StatusBadRequest)
			return
		}
		path := b.P
		if i := strings.IndexAny(path, "?#"); i >= 0 {
			path = path[:i]
		}
		obs.Observe(analytics.Event{
			IP: ip, Method: http.MethodGet, Host: u.Hostname(), Path: normalize(path),
			UserAgent: r.UserAgent(), Referer: b.R, Status: http.StatusOK,
		})
		w.WriteHeader(http.StatusNoContent)
	})
}
