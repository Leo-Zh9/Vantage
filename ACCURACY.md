# What Vantage measures, and how wrong it can be

Vantage counts traffic with sketches: fixed-size data structures that give
approximate answers. This page says what each number means, how far off it can
be, and the ways it is wrong that no error bar covers.

## What it measures

| Number | How | Window |
|---|---|---|
| Requests, bytes, status classes | exact counters | since the process started |
| Unique clients (all, and people only) | HyperLogLog, 16 KB each | since start |
| Visitors per day | HyperLogLog, 16 KB, saved with `-state` | one day in `-tz` |
| Page views | exact counter, after filtering (below) | since start, and per day |
| Top paths, pages, referrers, scanner probes | Count-Min sketch + top-K heap | since start |
| Latency p50/p95/p99 | log-bucketed histogram | since start |
| Rate limiting | sliding-window Count-Min per IP | last `-ratewindow` seconds |

A page view is a successful (status below 400) `GET` from a client classified
as a person. Scripts, images, fonts and other assets don't count, and neither
do prefetches. The public top-pages list on the live page is stricter: only
pages that returned 2xx, with paths up to 60 characters.

## Error bounds

**Unique visitors (HyperLogLog, p = 14).** The standard error is
1.04/√16384 ≈ 0.81%. I checked it with a seeded test, 100 trials at each size
(`VANTAGE_ACCURACY=1 go test -run ErrorSpread -v ./internal/analytics/`):

| distinct visitors | mean error | RMS error | 95% of runs within | worst run |
|---|---|---|---|---|
| 10,000 | +0.02% | 0.61% | 1.04% | 1.41% |
| 100,000 | −0.01% | 0.79% | 1.49% | 2.29% |
| 1,000,000 | +0.05% | 0.75% | 1.27% | 1.69% |

So: about 1 in 20 estimates is off by more than 1.5%, and about 1 in 100 by
more than 2%. Below about 40,000 distinct visitors the sketch uses linear
counting, which is closer than this but still not exact. Expect a few visitors
of difference on a small site.

**Top paths and pages (Count-Min, conservative update).** A count can only be
too high, never too low. For any one key, with probability at least 1 − δ the
overcount is at most ε·N, where N is the total counted:

| list | ε | δ | worst overcount (99.9% of the time) |
|---|---|---|---|
| paths, IPs | 0.001 | 0.001 | 0.1% of all requests |
| pages, referrers, probes | 0.002 | 0.001 | 0.2% of all page views |

The top-K list can miss a key that sits near the cutoff. It keeps the 10
heaviest by estimate, and a key that was overcounted early can hold a place
that belongs to one that grew later. Keys well above the 10th place are not
affected.

**Latency percentiles.** Each bucket is 20% wider than the one before, and
a percentile is interpolated inside its bucket, so it can be off by up to one
bucket width: 20% relative at worst.

## What no error bar covers

- **An IP is not a person.** Everyone behind one office NAT, university
  network or mobile carrier's CGNAT counts as one visitor. One person on
  IPv6 with privacy addresses, or moving from Wi-Fi to mobile data, counts as
  several. Both effects are larger than the sketch error.
- **Bots are guessed from the User-Agent.** Honest crawlers, uptime monitors
  and HTTP libraries say what they are and are counted as bots. A bot that
  claims to be Chrome is counted as a person.
- **Under overload, events are dropped, not queued.** If the analytics
  goroutine falls behind by more than `-buffer` events, new events are
  dropped and counted in `dropped_events`. The request itself is never slowed
  down. The counts are then low by that amount.
- **Restarts reset the since-start numbers.** Only the per-day rows (and
  today's visitor sketch) survive a restart, and only with `-state`.
- **It only sees what passes through it.** Requests served by a CDN in front
  of Vantage, or by a browser cache, never reach it.

## Memory

The sketches take about 650 KB, set at startup, or about 1.7 MB with rate
limiting on. That doesn't change with traffic.

The usual alternative is to keep every key in a map. In Go that costs about
35–55 bytes per entry plus the key itself, measured by
`TestExactMemoryEstimate`; an IPv4 address string adds 7–15 bytes. An exact
visitor set therefore passes one 16 KB HyperLogLog at a few hundred visitors,
and the whole set of exact maps passes all the sketches at somewhere in the
tens of thousands of visitors and paths, depending on how many distinct paths
the traffic has.

So on a small site an exact counter uses **less** memory than Vantage's fixed
sketches. The sketches pay off at scale, or when you can't let memory grow
with traffic at all, for example a proxy that a scanner can hit with millions
of made-up paths. Run with `-exact` to see both on your own traffic. The live
numbers from my site are in [RESULTS.md](RESULTS.md).

## Sitting in the request path

Vantage is a reverse proxy, so it is on the critical path:

- If it's down, the site behind it is down.
- Every request takes one more network hop. On my site that hop is measured
  in [RESULTS.md](RESULTS.md).
- If you use an origin bypass header (such as Vercel's deployment-protection
  bypass), the origin trusts Vantage fully and its own bot or firewall rules
  may no longer see the real client. Keep `-ratelimit` on.
