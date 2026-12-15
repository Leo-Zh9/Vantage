# Results from real traffic

Vantage measured on real deployments. This file gets updated as data comes in,
and small numbers stay in.

## Status (15 Dec 2026)

| Deployment | In front since | Notes |
|---|---|---|
| a work app I help build (not public yet; testers only) | 15 Dec, 22:45 UTC | Railway us-west2, same region as the app |
| www.leo-zhang.com | not yet | deployed and tested on its Railway URL; waiting for a DNS change |

Both run the image `ghcr.io/leo-zh9/vantage:sha-334752f` on Railway, each
limited to 0.25 vCPU and 256 MB.

For the work app, Vantage records only totals, sketch-vs-exact errors and memory.
Paths are recorded with ids collapsed and download-link tokens dropped, and
none of its paths are published here.

## First numbers: the work app, first hour

Too little traffic to say much. These numbers show the deployment works, not
how it behaves under load.

| | value |
|---|---|
| requests in the first 5 minutes | 45, from 2 distinct clients (mostly my own checks) |
| resident memory | 11.7 MB (Railway's own metric: 13 MB) |
| CPU | 0.25 s in 5 minutes; Railway shows under 0.1% of a vCPU on average |
| sketch memory | 660 KB, fixed |
| exact-count memory | 354 bytes (2 visitors, 5 paths) |
| sketch error | 0 (2 visitors; linear counting is exact this small) |

**Added latency, first probe run** (GitHub Actions runner, 5 paired requests
per path, each a fresh TLS connection, time to first byte):

| path | direct p50 | through Vantage p50 | added |
|---|---|---|---|
| health check | 231 ms | 263 ms | +32 ms |
| home page | 224 ms | 235 ms | +11 ms |

Five pairs is not a measurement. The probe runs every 15 minutes, and this
table will be replaced with p50/p95 over days.

**Switch-over:** moving the app's hostname onto Vantage left it unreachable
for about 20 seconds. No configuration in the app changed: sign-in redirects,
the Outlook add-in's URL and download links all still use the same hostname.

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
