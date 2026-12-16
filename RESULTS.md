# Results from real traffic

Vantage measured on real deployments. This file gets updated as data comes in,
and small numbers stay in.

## Status (15 Dec 2026)

Vantage now runs **out of the request path**: each site sends it a copy of
each request's details in the background and never waits for an answer. If
Vantage or its host goes down, the sites stay up and only the counting stops.
The failure test below shows that.

| Deployment | State |
|---|---|
| a work app I help build (not public yet; testers only) | **live since 16 Dec, 03:26 UTC**: a middleware hook in the app sends events to a collector on the project's private network, with no public address and no token |
| www.leo-zhang.com | **live since 16 Dec, ~03:25 UTC**: an in-page beacon (`navigator.sendBeacon` after the page loads) to a collector on Railway |

Both collectors run on Railway from a pinned image, limited to 0.25 vCPU and
256 MB each. First check after going live: the work app's collector counted
every request I sent (6 requests, 3 routes, 1 visitor; sketch and exact
agree) at 7.6 MB resident memory, and the site's collector counted my visit
to www.leo-zhang.com as one page view.

For about 15 minutes on 15 Dec, Vantage ran as a reverse proxy in front of the
work app. In that setup a Vantage outage would take the app down, so I rolled
it back and moved to the hook design. The two measurements from that window:
5 paired probe requests per path showed +11 to +32 ms of added time to first
byte, and moving the app's hostname onto Vantage left it unreachable for
about 20 seconds.

## Failure test: the sites keep serving when Vantage fails

`scripts/failtest.sh` puts a fault proxy in front of the collector and loads
the app at a constant rate, timing each request from when it was due, so a
stall can't hide behind a slowed-down load generator. Each phase changes what
the collector does: killed, refusing connections, accepting and never
answering, and answering only after 5 seconds. Then it comes back. Everything
ran locally on my laptop.

**The work app** (the real FastAPI app with its middleware, lifespan and
Postgres; `/api/health` hits the database). 100 requests a second, 60 s per
phase:

| collector | requests | errors | p50 | p95 | p99 | counted |
|---|---|---|---|---|---|---|
| healthy | 6,000 | 0 | 1.98 ms | 2.91 ms | 7.6 ms | 6,027 |
| healthy again | 6,000 | 0 | 2.03 ms | 5.48 ms | 860 ms* | 6,000 |
| process killed | 6,000 | 0 | 2.06 ms | 4.21 ms | 95.6 ms | 0 |
| connection refused | 6,000 | 0 | 2.18 ms | 3.71 ms | 18.7 ms | 0 |
| accepts, never answers | 6,000 | 0 | 2.44 ms | 3.59 ms | 6.1 ms | 0 |
| 5 s per response | 6,000 | 0 | 1.99 ms | 3.10 ms | 11.2 ms | 3,800 |
| back | 6,000 | 0 | 1.97 ms | 2.86 ms | 11.7 ms | 9,873 |

\*A one-off stall during a healthy phase: laptop noise, not the hook. A
re-run on the final code (after review fixes, 30 s phases) also had 0 errors
in every phase, with p95 between 2.2 and 4.6 ms.

**My site, first design** (`next start` with a server-side `proxy.ts` hook,
which I've since replaced with a browser beacon; see below). 50 requests a
second, 60 s per phase:

| collector | requests | errors | p50 | p95 | p99 | counted |
|---|---|---|---|---|---|---|
| healthy | 3,000 | 0 | 2.66 ms | 3.79 ms | 5.1 ms | 3,019 |
| healthy again | 3,000 | 0 | 2.54 ms | 3.27 ms | 4.0 ms | 3,000 |
| process killed | 3,000 | 0 | 3.00 ms | 4.28 ms | 5.2 ms | 0 |
| connection refused | 3,000 | 0 | 2.95 ms | 4.38 ms | 5.5 ms | 0 |
| accepts, never answers | 3,000 | 0 | 2.56 ms | 5.28 ms | 12.5 ms | 0 |
| 5 s per response | 3,000 | 0 | 2.59 ms | 5.51 ms | 23.9 ms | 2,948 |
| back | 3,000 | 0 | 2.41 ms | 3.89 ms | 10.2 ms | 3,052 |

What this shows, and what it doesn't:

- **Zero errors in every phase, on both.** Not one request failed because the
  collector was dead, unreachable, hanging or slow.
- **The work app's latency didn't move.** p95 in the failure phases sat
  inside the range of the two healthy phases.
- **The site's p95 rose by 1–2 ms** while the collector hung or was slow
  (5.3–5.5 ms against 3.3–3.8 ms). The background requests waiting on a dead
  collector share the site's Node process. On Vercel each request runs in its
  own function, so this local number doesn't carry over. Whether the hook
  adds latency on Vercel at all still needs a measurement on a preview
  deployment.
- **The site now uses a browser beacon instead**, because on Vercel
  `proxy.ts` would run as a function in front of otherwise static pages. The
  beacon is sent after the page has loaded and is never waited on. With the
  collector killed, the page still loaded completely, in 29 ms locally; the
  only trace was a refused request in the console. The catch: browsers
  without JavaScript and most bots aren't counted.
- **Counting recovers by itself.** "Back" counts resume within one flush
  interval. The work app's "back" phase counted more than it sent because
  events buffered during the slow phase arrived too.
- **Events during an outage are lost.** The hooks never retry, on purpose. A
  slow collector still received some batches the app had already given up
  on, so the app's drop counter overstates the real loss.

## Local soak (synthetic, for scale)

Real traffic on both sites is small, so this is what the same binary does
under steady load. It ran on my laptop (Apple M-series), with Vantage in front
of a local Go web server, `-exact -live` on, at 200 requests a second for 10
minutes, from 20,000 simulated visitors. It is not real traffic and doesn't
include a network hop.

| | value |
|---|---|
| requests | 119,420, 0 failed, 0 dropped events |
| resident memory | 17.5 MB at 10 s, then flat at 22.5–23.2 MB from 2 minutes to the end |
| CPU | 26 s over 600 s, about 4.4% of one core at 200 req/s |
| added latency (paired, same request direct and through Vantage, n = 2,985) | p50 +0.10 ms, p95 +0.37 ms, p99 +3.0 ms |
| unique visitors, sketch vs exact | 20,050 vs 20,037 at the end (+0.06%); worst sample +0.83% |
| sketch memory | 645 KB the whole run |
| exact-count memory | 178 KB at 1,800 visitors → 1.97 MB at 20,000 |

The exact maps passed the sketches' size at about 6,500 visitors in this run.
Below that, on a site like mine, an exact counter is the smaller of the two.

## How it's measured

| Question | How | Source |
|---|---|---|
| Memory and CPU over time | `VANTAGE_STATS_EVERY=5m` logs heap, RSS and CPU seconds; Railway's metrics as a cross-check | Railway logs and metrics |
| Added latency (p50/p95) | the same paths requested directly from the origin and through Vantage, alternating, every 15 minutes | `.github/workflows/probe.yml`, `scripts/probe.sh` |
| Uptime and restarts | Railway deployments and health checks; each start logs `vantage ... started` | Railway |
| Sketch error vs exact counts | `-exact` keeps exact maps beside the sketches on the same events | `vantage-stats` lines |
| Sketch memory vs exact memory | sketch sizes are fixed; exact map size uses per-entry costs measured by `TestExactMemoryEstimate` | same |

Known limits:

- The probe runs from GitHub's US runners, not from where users are.
- Since-start numbers reset on every restart or deploy.
- At small traffic HyperLogLog uses linear counting and is near-exact, so the
  0.81% bound only shows at scale: see the seeded test in
  [ACCURACY.md](ACCURACY.md) and the soak above.
