package server

import (
	_ "embed"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Leo-Zh9/vantage/internal/analytics"
	"github.com/Leo-Zh9/vantage/internal/proxy"
)

//go:embed live.html
var liveHTML []byte

// Live paths on the data plane.
const (
	LivePath      = "/_vantage/live"
	LiveJSONPath  = "/_vantage/live.json"
	LiveBurstPath = "/_vantage/live/burst"
)

// LivePage serves the public live page. It is mounted as a counted page, so
// opening it is a page view like any other.
func LivePage() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(liveHTML)
	})
}

// LiveView is everything the public page gets. It is aggregate only: no IPs,
// user agents, referrers or per-visitor data.
type LiveView struct {
	Site          string                 `json:"site"`
	StartedUnix   int64                  `json:"started_unix"`
	UptimeSeconds float64                `json:"uptime_seconds"`
	GeneratedUnix int64                  `json:"generated_unix"`
	Requests      uint64                 `json:"requests"`
	PageViews     uint64                 `json:"page_views"`
	BotRequests   uint64                 `json:"bot_requests"`
	ScannerProbes uint64                 `json:"scanner_probes"`
	Visitors      Compare                `json:"visitors"`
	Humans        Compare                `json:"humans"`
	TopPages      []analytics.PageDiff   `json:"top_pages"`
	Hosts         []analytics.KeyCount   `json:"hosts"` // only hostnames on the -site-hosts list
	Collector     bool                   `json:"collector"`
	Memory        LiveMemory             `json:"memory"`
	Sandbox       *analytics.SandboxView `json:"sandbox,omitempty"`
}

// Compare is one sketch answer beside the exact one. Exact is nil when the
// process runs without -exact.
type Compare struct {
	Sketch   uint64   `json:"sketch"`
	Exact    *uint64  `json:"exact"`
	ErrorPct *float64 `json:"error_pct"`
}

// LiveMemory compares what the sketches hold with what exact maps would hold.
type LiveMemory struct {
	SketchBytes          int     `json:"sketch_bytes"`
	ExactBytes           *int    `json:"exact_bytes"`
	VisitorSketchBytes   int     `json:"visitor_sketch_bytes"`
	ExactBytesPerVisitor float64 `json:"exact_bytes_per_visitor"`
	CrossoverVisitors    int     `json:"crossover_visitors"` // exact visitor set outgrows one HyperLogLog here
	ExactCapped          bool    `json:"exact_capped"`       // exact maps hit their cap and stopped growing
}

// LiveJSON serves the numbers behind the live page.
// LiveOptions describe the deployment to the live page.
type LiveOptions struct {
	Site      string
	Hosts     []string // hostnames whose request counts may be shown
	Collector bool     // events arrive from the site's hook, not through a proxy
	// PublicPaths, when set, are the only pages the public list may show:
	// exact paths, or prefixes ending in "*". Beacons can't prove a page
	// exists, so this keeps made-up paths off the page.
	PublicPaths []string
}

func publicPath(path string, allow []string) bool {
	if len(allow) == 0 {
		return true
	}
	for _, a := range allow {
		if p, ok := strings.CutSuffix(a, "*"); ok && strings.HasPrefix(path, p) || a == path {
			return true
		}
	}
	return false
}

func LiveJSON(s Snapshotter, sb *analytics.Sandbox, o LiveOptions) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(buildLive(s.Snapshot(), sb, o))
	})
}

func buildLive(snap analytics.Snapshot, sb *analytics.Sandbox, o LiveOptions) LiveView {
	v := LiveView{
		Site:          o.Site,
		Collector:     o.Collector,
		StartedUnix:   snap.StartedUnix,
		UptimeSeconds: math.Round(snap.UptimeSeconds),
		GeneratedUnix: snap.GeneratedUnix,
		Requests:      snap.TotalRequests,
		PageViews:     snap.PageViews,
		BotRequests:   snap.BotRequests,
		ScannerProbes: snap.ScannerProbes,
		Visitors:      Compare{Sketch: snap.UniqueVisitors},
		Humans:        Compare{Sketch: snap.HumanVisitors},
		Memory:        LiveMemory{SketchBytes: snap.MemoryBytes},
	}
	if x := snap.Exact; x != nil {
		v.Visitors.Exact, v.Visitors.ErrorPct = &x.UniqueVisitors, ptr(round2(x.VisitorsErrorPct))
		v.Humans.Exact, v.Humans.ErrorPct = &x.HumanVisitors, ptr(round2(x.HumansErrorPct))
		v.TopPages = x.TopPages
		v.Memory.ExactBytes = &x.ExactBytes
		v.Memory.VisitorSketchBytes = x.VisitorSketchBytes
		v.Memory.ExactCapped = x.Capped
		v.Memory.ExactBytesPerVisitor = math.Round(x.ExactBytesPerVisit*10) / 10
		if x.ExactBytesPerVisit > 0 {
			v.Memory.CrossoverVisitors = int(float64(x.VisitorSketchBytes) / x.ExactBytesPerVisit)
		}
	} else {
		for _, kc := range snap.TopPagesOK {
			v.TopPages = append(v.TopPages, analytics.PageDiff{Key: kc.Key, Sketch: kc.Count})
		}
	}
	// A Host header is whatever the client sent, so only listed hostnames are
	// shown; anything else would let a stranger write text onto the page.
	v.Hosts = []analytics.KeyCount{}
	for _, kc := range snap.TopHosts {
		for _, h := range o.Hosts {
			if strings.EqualFold(kc.Key, h) {
				v.Hosts = append(v.Hosts, kc)
			}
		}
	}
	pages := v.TopPages[:0:0]
	for _, p := range v.TopPages {
		if publicPath(p.Key, o.PublicPaths) {
			pages = append(pages, p)
		}
	}
	v.TopPages = pages
	if v.TopPages == nil {
		v.TopPages = []analytics.PageDiff{}
	}
	if sb != nil {
		sv := sb.View()
		sv.ErrorPct = round2(sv.ErrorPct)
		v.Sandbox = &sv
	}
	return v
}

// LiveBurst accepts a POST that adds one burst of simulated traffic to the
// sandbox. The sandbox enforces its own per-client and global limits, because
// internal paths bypass the proxy's rate limiter.
func LiveBurst(sb *analytics.Sandbox) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		ip := proxy.ClientIP(r)
		ok, wait := sb.Burst(ip, time.Now())
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !ok {
			secs := int(math.Ceil(wait.Seconds()))
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]int{"retry_after": secs})
			return
		}
		sv := sb.View()
		sv.ErrorPct = round2(sv.ErrorPct)
		_ = json.NewEncoder(w).Encode(sv)
	})
}

func ptr[T any](v T) *T { return &v }

func round2(f float64) float64 { return math.Round(f*100) / 100 }
