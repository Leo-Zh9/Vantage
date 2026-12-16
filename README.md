# Vantage

[![CI](https://github.com/Leo-Zh9/Vantage/actions/workflows/ci.yml/badge.svg)](https://github.com/Leo-Zh9/Vantage/actions/workflows/ci.yml)

A Go reverse proxy that computes **real-time traffic analytics and rate limiting in constant memory**.

Counting unique visitors or the busiest paths normally means storing every key,
so memory grows with traffic. Vantage answers the same questions from
probabilistic sketches whose size is fixed at startup (about 660 KB, or 1.7 MB with
rate limiting on) no matter how much traffic flows through. It uses only the
standard library, with every sketch implemented from scratch, and builds to one
static binary.

```
            ┌─────────── data plane (:8080) ───────────┐
 client ───▶│  Vantage proxy  ──────────────▶ backend  │──▶ 429 if IP is blocked
            └──────────────┬───────────────────────────┘
                           │ Event{ip, path, ua, referer, status, latency}
                           │ non-blocking send; dropped if buffer full
                           ▼
                  ┌─────────────────────────┐
                  │  analytics engine       │  single goroutine, no locks
                  │  • HyperLogLog          │  unique visitors (all / human / per day)
                  │  • Count-Min + top-K    │  busiest paths, pages, referrers, probes
                  │  • sliding-window CMS   │  per-IP rate limiting → lock-free blocklist
                  │  • histogram            │  p50 / p95 / p99 latency
                  └──────────┬──────────────┘
                             │ immutable snapshot published 1×/s (atomic pointer)
            ┌──────── control plane (:9090) ────────────┐
            │  /  dashboard   /api/stats   /metrics   /report.md
            └────────────────────────────────────────────┘
```

## Highlights

- **Out of the request path if you want it:** run Vantage as a collector (`-ingest`) and have the site send it a copy of each request in the background. If Vantage is killed, unreachable, hanging or slow, the site serves as before and only the counting stops: 0 errors across 42,000 requests in [the failure test](RESULTS.md#failure-test-the-sites-keep-serving-when-vantage-fails). Or run it as a reverse proxy in front of the site, with nothing to add to the site.
- **Fixed memory:** a 16 KB HyperLogLog counts unique IPs with a 0.81% standard error; in 100 seeded trials each at 10K, 100K and 1M visitors, 95% of estimates were within 1.5%. What the sketches get wrong is in [ACCURACY.md](ACCURACY.md).
- **Rate limiting that scales with the attack:** every request's IP is checked against a sliding-window Count-Min estimate, so there is no cap on how many offenders can be caught. In a test with 5,000 abusive IPs, all 5,000 were blocked and 0 of 2,000 normal clients were wrongly blocked. The sliding window stops clients from doubling their allowance across a window boundary.
- **Analytics never blocks a request:** the proxy hands each event to one analytics goroutine over a buffered channel and never waits; the blocklist is a lock-free read (~1.7 ns). The proxy is still an extra network hop; its measured cost is in [RESULTS.md](RESULTS.md).
- **Live page you can poke:** with `-live`, `/_vantage/live` shows the real totals, the sketch estimate next to an exact count (`-exact`) with the live error, and memory both ways. A sandbox lets visitors fire simulated traffic at a separate set of sketches and watch the error move.
- **Site analytics, not just traffic:** requests are classified as human, bot or vulnerability scanner. Page views exclude assets, prefetches and bots; referrers show where visitors came from. A **Markdown report** (per-day table, top pages, referrers, probed paths) is written to a file and served behind a password. It contains no IP addresses.
- **Survives restarts:** per-day history, including today's visitor sketch, is persisted to disk atomically.
- **Safe client IPs:** the client IP comes from the TCP connection unless you name a header set by a trusted edge (`-ip-header Fly-Client-IP`), so clients can't forge `X-Forwarded-For` to dodge the limiter.
- **Production hygiene:** Prometheus metrics, separate data and control ports, a pooled origin connection, race-tested CI, golangci-lint, and a distroless Docker image.

## Quick start

With Docker, from a fresh clone:

```bash
git clone https://github.com/Leo-Zh9/Vantage && cd Vantage
docker compose up
```

Then open http://localhost:8080 (a demo site, through Vantage),
http://localhost:8080/_vantage/live (the live page) and http://localhost:9090
(the dashboard). [compose.yaml](compose.yaml) is also the sample config: point
`-backend` at your own site or API and drop the demo `site` service. The image
is published as `ghcr.io/leo-zh9/vantage`.

With Go:

```bash
python3 -m http.server 8000                                       # any backend
go run ./cmd/vantage -backend http://localhost:8000 -ip-header X-Forwarded-For -ratelimit 100
go run ./tools/loadgen -url http://localhost:8080 -n 100000 -visitors 5000
open http://localhost:9090            # live dashboard
open http://localhost:9090/report.md  # Markdown report
```

`-ip-header X-Forwarded-For` lets the load generator simulate thousands of
visitors locally. Never use it on a server clients can reach directly.

| Flag | Default | Meaning |
|------|---------|---------|
| `-backend` | required unless `-ingest` | origin URL to proxy |
| `-listen` / `-admin` | `:8080` / `:9090` | data-plane / control-plane addresses |
| `-ip-header` | empty (TCP peer) | header a trusted edge sets with the client IP |
| `-ratelimit` / `-ratewindow` | `0` (off) / `10`s | max requests per IP per sliding window |
| `-site` / `-tz` | backend host / `UTC` | report title / time zone where each day starts |
| `-state` | empty | file to persist per-day history across restarts |
| `-report-file` / `-report-every` | empty / `30s` | write the Markdown report to a file |
| `-report-path` | empty | serve the report on the data plane behind Basic auth (`$VANTAGE_REPORT_PASSWORD`) |
| `-buffer` | `4096` | analytics event buffer size |
| `-exact` | off | keep exact counts beside the sketches to measure their error and memory (memory grows, capped at 500K entries) |
| `-live` | off | public live page at `/_vantage/live` with totals only, plus a simulated-traffic sandbox |
| `-upstream-header` | empty | header added to every origin request, value from `$VANTAGE_UPSTREAM_HEADER_VALUE` (e.g. Vercel's `x-vercel-protection-bypass`) |
| `-stats-every` | `0` (off) | log a `vantage-stats` JSON line (memory, CPU, sketch vs exact) this often |
| `-path-ids` | off | record paths with id-like segments (UUIDs, numbers, tokens, anything with `@`) as `:id` |
| `-ingest` | off | accept events at `POST /_vantage/ingest` (Bearer `$VANTAGE_INGEST_TOKEN`); with no `-backend` Vantage is only a collector |
| `-site-hosts` | empty | the site's hostnames: shown on the live page, and the only pages allowed to send beacons |
| `-beacon` | off | accept page-view beacons from browsers at `POST /_vantage/hit` (no token; 30 a minute per IP) |
| `-public-paths` | empty | pages the live page may list (exact, or a prefix ending in `*`) |
| `-path-collapse` | empty | comma-separated prefixes whose tail is recorded as `:rest`, for routes that carry a credential or a name |

Every flag can also come from the environment as `VANTAGE_<NAME>` (`-ip-header` →
`VANTAGE_IP_HEADER`), which is how you configure it on Railway, Render or in
compose. A flag on the command line wins.

What Vantage never records: request or response bodies, cookies, auth
headers, or query strings. It keeps the path, method, status, size, timing,
User-Agent, Referer and client IP; IPs live only in memory, for counting and
rate limiting, and appear only on the private control port.

## Performance

Microbenchmarks (`make bench`, Windows x86-64, 12 threads). All hot paths are zero-allocation:

| Operation | ns/op |
|-----------|-------|
| HyperLogLog `Add` | ~15 |
| Engine event intake | ~17 |
| Top-K `Add`, k=10 | ~88 |
| Top-K `Add`, k=1024 | ~189 (was ~11,800 with a linear scan: **63× faster** with a min-heap) |
| Rate limiter `observe` | ~127 |
| Blocklist check (proxy side) | ~1.7 |

Pooling origin connections: 20,000 requests from 40 concurrent clients went
from 3,921 to 18,122 req/s, and left 31 sockets in `TIME_WAIT` instead of
16,570, which had exhausted the OS's ephemeral ports. (The old proxy used Go's
default of 2 idle connections per host, so it opened a new origin connection
for nearly every request.)

An end-to-end integration test drives 20K concurrent requests through
backend → proxy → engine → control plane and checks unique-visitor estimates
(within ~2%), the busiest path and the Markdown report, with sketch memory flat
throughout.

```bash
make test    # unit + integration tests
make bench   # microbenchmarks
make docker  # static distroless image
```

## When not to use it

- You want sessions, bounce rate, countries, devices, UTM campaigns or goals.
  Vantage counts requests and IPs; it has none of those.
- You run it as a proxy without a failover in front of it. Then if Vantage is
  down, so is the site, and every request takes one more hop. Collector mode
  avoids both.
- You need exact numbers, such as billing. The counts are estimates; see
  [ACCURACY.md](ACCURACY.md).
- Your traffic is small and you already keep logs. A log analyser such as
  GoAccess gives exact counts with nothing in the path. At small scale an
  exact map uses less memory than these sketches do.

See [DESIGN.md](DESIGN.md) for the data-structure trade-offs and concurrency
model, and [DEPLOY.md](DEPLOY.md) for putting Vantage in front of a live site.

## License

MIT
