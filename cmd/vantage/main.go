// Command vantage is a reverse proxy that computes real-time traffic analytics
// (unique visitors, page views, bots, top paths, latency percentiles) in
// constant memory, rate limits abusive clients, and serves the results on a
// separate control-plane port and as a Markdown report.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the distroless image has no zoneinfo; embed it for -tz

	"github.com/Leo-Zh9/vantage/internal/analytics"
	"github.com/Leo-Zh9/vantage/internal/proxy"
	"github.com/Leo-Zh9/vantage/internal/server"
	"github.com/Leo-Zh9/vantage/internal/version"
)

// reportPasswordEnv holds the password for the public report path. It is read
// from the environment (a Fly secret in production) so it never appears in a
// config file or the process list.
const reportPasswordEnv = "VANTAGE_REPORT_PASSWORD"

// upstreamValueEnv holds the value for -upstream-header, kept out of the
// command line for the same reason.
const upstreamValueEnv = "VANTAGE_UPSTREAM_HEADER_VALUE"

// ingestTokenEnv holds the Bearer token apps use to send events to -ingest.
const ingestTokenEnv = "VANTAGE_INGEST_TOKEN"

func main() {
	listen := flag.String("listen", ":8080", "data-plane address where the proxy accepts client traffic")
	admin := flag.String("admin", ":9090", "control-plane address for the dashboard, /api/stats, /metrics and /report.md")
	backend := flag.String("backend", "", "origin URL to proxy to, e.g. http://localhost:8000 (required unless -ingest)")
	ingest := flag.Bool("ingest", false, "accept copies of request metadata from apps at POST /_vantage/ingest (Bearer $"+ingestTokenEnv+"); with no -backend, Vantage is only a collector and never in a request path")
	ingestPrivate := flag.Bool("ingest-private", false, "accept -ingest without a token; only for a collector reachable solely on a private network (no public address)")
	beacon := flag.Bool("beacon", false, "accept page-view beacons from browsers at POST /_vantage/hit, only from -site-hosts pages")
	publicPaths := flag.String("public-paths", "", "comma-separated pages the live page may list (exact, or prefix ending in *); empty lists any 2xx page")
	siteHosts := flag.String("site-hosts", "", "comma-separated hostnames the live page may show request counts for")
	buffer := flag.Int("buffer", 4096, "analytics event buffer size; events are dropped when full")
	rateLimit := flag.Int("ratelimit", 0, "max requests per client IP within -ratewindow before returning 429; 0 disables")
	rateWindow := flag.Int("ratewindow", 10, "rate-limit sliding window in seconds")
	ipHeader := flag.String("ip-header", "", "read the client IP from this header set by a trusted edge (e.g. Fly-Client-IP, X-Forwarded-For); empty uses the TCP peer address")
	site := flag.String("site", "", "site name shown in the report; defaults to the backend host")
	tz := flag.String("tz", "UTC", "IANA time zone that decides where each day starts, e.g. America/Toronto")
	state := flag.String("state", "", "file to persist per-day history across restarts (e.g. /data/state.json); empty keeps it in memory")
	reportFile := flag.String("report-file", "", "write the Markdown report to this file every -report-every")
	reportEvery := flag.Duration("report-every", 30*time.Second, "how often to rewrite -report-file")
	reportPath := flag.String("report-path", "", "also serve the report on the data plane at this path, behind Basic auth using $"+reportPasswordEnv)
	exact := flag.Bool("exact", false, "also keep exact counts beside the sketches, to measure sketch error and memory (memory grows with traffic)")
	live := flag.Bool("live", false, "serve a public live page at /_vantage/live with aggregate numbers and a simulated-traffic sandbox")
	upstreamHeader := flag.String("upstream-header", "", "header to add to every origin request, value from $"+upstreamValueEnv+" (e.g. x-vercel-protection-bypass)")
	statsEvery := flag.Duration("stats-every", 0, "log one JSON line of process and accuracy stats this often (e.g. 5m); 0 disables")
	pathCollapse := flag.String("path-collapse", "", "comma-separated path prefixes whose tail is recorded as :rest (e.g. /api/links/ for signed download links)")
	pathIDs := flag.Bool("path-ids", false, "record paths with id-like segments (UUIDs, numbers, tokens) collapsed to :id")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	// Platforms such as Railway mark every stderr line as an error; these are
	// ordinary status lines.
	log.SetOutput(os.Stdout)
	if err := flagsFromEnv(); err != nil {
		log.Fatal(err)
	}

	if *showVersion {
		fmt.Println("vantage", version.String())
		return
	}
	var target *url.URL
	switch {
	case *backend != "":
		t, err := url.Parse(*backend)
		if err != nil || t.Scheme == "" || t.Host == "" {
			log.Fatalf("invalid -backend %q: expected an absolute URL like http://host:port", *backend)
		}
		target = t
	case !*ingest && !*beacon:
		log.Fatal("missing -backend URL (e.g. -backend http://localhost:8000), or -ingest/-beacon to run as a collector")
	}
	loc, err := time.LoadLocation(*tz)
	if err != nil {
		log.Fatalf("invalid -tz %q: %v", *tz, err)
	}
	if *site == "" && target != nil {
		*site = target.Host
	}
	reportOpts := server.ReportOptions{Site: *site, Location: loc}

	engine := analytics.NewEngine(*buffer)
	if *exact {
		engine.EnableExact()
		log.Printf("exact counting on: memory grows with distinct visitors and paths")
	}
	if err := engine.ConfigureDaily(loc, *state); err != nil {
		log.Printf("warning: could not restore state from %s (starting fresh): %v", *state, err)
	}
	proxyOpts := []proxy.Option{
		proxy.WithIPHeader(*ipHeader),
		// A health check on the data plane that never touches the origin, so the
		// platform's checks don't count as traffic or depend on the site.
		proxy.WithInternal("/_vantage/healthz", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("ok"))
		})),
	}
	if *pathCollapse != "" {
		var prefixes []string
		for _, p := range strings.Split(*pathCollapse, ",") {
			if p = strings.TrimSpace(p); p != "" {
				prefixes = append(prefixes, p)
			}
		}
		proxyOpts = append(proxyOpts, proxy.WithPathCollapse(prefixes))
		log.Printf("paths recorded as :rest after %v", prefixes)
	}
	if *pathIDs {
		proxyOpts = append(proxyOpts, proxy.WithPathIDs())
		log.Printf("paths are recorded with ids collapsed to :id")
	}
	if *upstreamHeader != "" {
		v := os.Getenv(upstreamValueEnv)
		if v == "" {
			log.Fatalf("-upstream-header %s set but $%s is empty", *upstreamHeader, upstreamValueEnv)
		}
		proxyOpts = append(proxyOpts, proxy.WithUpstreamHeader(*upstreamHeader, v))
		log.Printf("origin requests carry the %s header", *upstreamHeader)
	}
	var px *proxy.Proxy // set below; the ingest handler borrows its path rules
	if *ingest {
		tok := os.Getenv(ingestTokenEnv)
		switch {
		case tok == "" && *ingestPrivate:
			log.Printf("ingest: no token (-ingest-private); keep this service off any public address")
		case len(tok) < 16:
			log.Fatalf("-ingest needs $%s of at least 16 characters, or -ingest-private on a private network", ingestTokenEnv)
		}
		proxyOpts = append(proxyOpts, proxy.WithInternal(server.IngestPath,
			server.Ingest(engine, tok, func(p string) string { return px.RecordedPath(p) })))
		log.Printf("ingest: POST %s", server.IngestPath)
	}
	if *beacon {
		if *siteHosts == "" {
			log.Fatal("-beacon needs -site-hosts: the pages allowed to send beacons")
		}
		proxyOpts = append(proxyOpts, proxy.WithInternal(server.HitPath,
			server.Hit(engine, splitList(*siteHosts), func(p string) string { return px.RecordedPath(p) })))
		log.Printf("beacons: POST %s from %s", server.HitPath, *siteHosts)
	}
	var sandbox *analytics.Sandbox
	if *live {
		sandbox = analytics.NewSandbox(5*time.Second, 20, uint64(time.Now().UnixNano()))
		proxyOpts = append(proxyOpts,
			proxy.WithCountedPage(server.LivePath, server.LivePage()),
			proxy.WithInternal(server.LiveJSONPath, server.LiveJSON(engine, sandbox, server.LiveOptions{Site: *site, Hosts: splitList(*siteHosts), Collector: target == nil, PublicPaths: splitList(*publicPaths)})),
			proxy.WithInternal(server.LiveBurstPath, server.LiveBurst(sandbox)),
		)
		log.Printf("live page: %s", server.LivePath)
	}
	if *rateLimit > 0 {
		engine.EnableRateLimit(uint64(*rateLimit), time.Duration(*rateWindow)*time.Second)
		proxyOpts = append(proxyOpts, proxy.WithLimiter(engine))
		log.Printf("rate limit: %d req/IP per %ds sliding window", *rateLimit, *rateWindow)
	}
	if *ipHeader == "" {
		log.Printf("client IP: TCP peer address (set -ip-header when behind a trusted edge proxy)")
	} else {
		log.Printf("client IP: %s header (only safe behind an edge that overwrites it)", *ipHeader)
	}
	if *reportPath != "" {
		if pw := os.Getenv(reportPasswordEnv); pw != "" {
			proxyOpts = append(proxyOpts, proxy.WithInternal(*reportPath, server.NewReport(engine, reportOpts, pw)))
			log.Printf("report: https://<site>%s (Basic auth)", *reportPath)
		} else {
			log.Printf("warning: -report-path set but $%s is empty; report path disabled", reportPasswordEnv)
		}
	}
	go engine.Run()

	px = proxy.New(target, engine, proxyOpts...)
	dataSrv := &http.Server{Addr: *listen, Handler: px, ReadHeaderTimeout: 5 * time.Second}
	ctrlSrv := &http.Server{Addr: *admin, Handler: server.NewAdmin(engine, reportOpts), ReadHeaderTimeout: 5 * time.Second}

	if target == nil {
		go serve(dataSrv, fmt.Sprintf("data plane %s (collector only, no backend)", *listen))
	} else {
		go serve(dataSrv, fmt.Sprintf("data plane %s -> %s", *listen, target))
	}
	go serve(ctrlSrv, fmt.Sprintf("control plane %s (dashboard /, /api/stats, /metrics, /report.md)", *admin))

	stopReport := make(chan struct{})
	reportDone := make(chan struct{})
	go func() {
		defer close(reportDone)
		if *reportFile == "" {
			return
		}
		writeReport(*reportFile, engine, reportOpts)
		t := time.NewTicker(*reportEvery)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				writeReport(*reportFile, engine, reportOpts)
			case <-stopReport:
				return
			}
		}
	}()
	stopStats := make(chan struct{})
	if *statsEvery > 0 {
		go logStats(*statsEvery, engine, sandbox, stopStats)
	}
	log.Printf("vantage %s started", version.String())

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Println("shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = dataSrv.Shutdown(ctx)
	_ = ctrlSrv.Shutdown(ctx)
	close(stopStats)
	engine.Stop() // persists daily state when -state is set
	close(stopReport)
	<-reportDone
	if *reportFile != "" {
		writeReport(*reportFile, engine, reportOpts)
	}
	log.Println("stopped")
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// flagsFromEnv lets every flag come from the environment as VANTAGE_<NAME>
// (-ip-header -> VANTAGE_IP_HEADER), for platforms configured through
// variables. A flag given on the command line wins.
func flagsFromEnv() error {
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var err error
	flag.VisitAll(func(f *flag.Flag) {
		if set[f.Name] || err != nil {
			return
		}
		env := "VANTAGE_" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))
		if v, ok := os.LookupEnv(env); ok {
			if e := f.Value.Set(v); e != nil {
				err = fmt.Errorf("$%s: %v", env, e)
			}
		}
	})
	return err
}

func writeReport(path string, s server.Snapshotter, o server.ReportOptions) {
	if err := analytics.WriteFileAtomic(path, []byte(server.Markdown(s.Snapshot(), o))); err != nil {
		log.Printf("writing report %s: %v", path, err)
	}
}

func serve(s *http.Server, desc string) {
	log.Printf("listening: %s", desc)
	if err := s.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("%s: %v", desc, err)
	}
}
