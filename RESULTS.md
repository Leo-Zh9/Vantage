# Results from real traffic

Vantage in front of my personal site, www.leo-zhang.com, measured on its own
traffic. This file gets updated as data comes in. Small numbers stay in.

## Status

**Not live yet.** The deployment ([DEPLOY.md](DEPLOY.md)) is waiting on a Fly
account and a DNS change. Until then there are no real-traffic numbers here.

## What gets measured, and how

| Question | How | Where it comes from |
|---|---|---|
| Memory and CPU over time | `-stats-every 5m` logs heap, RSS and CPU seconds; Fly's machine metrics as a cross-check | `fly logs`, Fly dashboard |
| Overhead per request (p50/p95) | paired probes: the same paths requested directly from Vercel and through Vantage, alternating, every 15 min from GitHub Actions | `.github/workflows/probe.yml`, `scripts/probe.sh` |
| Uptime and restarts | Fly machine events and deploy history; each start logs `vantage ... started` | `fly status`, `fly logs` |
| Sketch error vs exact counts | `-exact` keeps exact maps beside the sketches on the same events | `vantage-stats` lines, `/_vantage/live` |
| Sketch memory vs exact-count memory | sketch sizes are fixed; exact map size is estimated from per-entry costs measured by `TestExactMemoryEstimate` | same |

Known limits of these measurements:

- The probe runs on GitHub's runners, which sit in US data centres, not where
  my visitors are. It measures the added hop from one place, not for every
  visitor.
- After the DNS switch, `www` itself goes through Vantage, so the "direct"
  side of the probe moves to the Vercel origin.
- Since-start numbers reset on every restart or deploy; per-day rows don't.
- On a personal site, distinct visitors per day are in the tens. At that size
  HyperLogLog uses linear counting and an exact map is smaller than the
  sketches. The accuracy at scale comes from the seeded test in
  [ACCURACY.md](ACCURACY.md), not from this traffic.
