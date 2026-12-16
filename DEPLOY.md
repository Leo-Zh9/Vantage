# Deploying Vantage

There are two ways to run Vantage. Use the first unless you have a reason not
to.

1. **As a collector, out of the request path (recommended).** Visitors reach
   your site directly. The site sends Vantage a copy of each request's
   metadata in the background and never waits for an answer. If Vantage is
   down, slow or unreachable, the site is unaffected and only the counting
   stops. This is how both of my deployments run.
2. **As a reverse proxy in front of the site.** Nothing to add to the site,
   but Vantage is then in the request path: if it is down, the site is down.
   Only do this with a health-checked failover in front of it that is not
   Vantage itself (a cloud load balancer that falls back to the origin).
   Without one, it is a single point of failure.

Vantage is configured entirely through `VANTAGE_*` variables (each flag
`-some-flag` is also `VANTAGE_SOME_FLAG`), so any platform that runs a
container works. Pin the image to a commit
(`ghcr.io/leo-zh9/vantage:sha-<short>`), not `:latest`, so a redeploy never
picks up code you haven't looked at.

## 1. Collector mode

Run Vantage with `VANTAGE_INGEST=true` and no backend, and give it a token in
`VANTAGE_INGEST_TOKEN` (16+ characters). It then answers only
`/_vantage/healthz`, `/_vantage/ingest`, and the live page if `VANTAGE_LIVE`
is on.

The site posts JSON arrays of up to 500 events to `POST /_vantage/ingest`
with `Authorization: Bearer <token>`:

```json
[{"ip":"203.0.113.9","method":"GET","host":"www.example.com","path":"/about",
  "ua":"Mozilla/5.0 ...","ref":"https://news.ycombinator.com/","status":200,"ms":12.5,"bytes":5120}]
```

`status: 0` means unknown, for a hook that runs before the response. Query
strings are dropped on arrival, and `VANTAGE_PATH_IDS` and
`VANTAGE_PATH_COLLAPSE` apply as for proxied traffic.

The hook on the site must never make a request wait:

- **A Python (ASGI) app:** a middleware that appends each request's metadata
  to a bounded queue after the response, and a background task that posts the
  queue every couple of seconds with a short deadline, dropping what fails.
  The one I use is linked from [RESULTS.md](RESULTS.md).
- **Next.js on Vercel:** `proxy.ts` that posts one event with
  `event.waitUntil(fetch(..., {signal: AbortSignal.timeout(1500)}).catch(() => {}))`
  and returns `NextResponse.next()` at once, with the whole body in
  `try/catch`. Its `matcher` should list only the site's real pages.

- **Any static site, no server code at all:** run Vantage with
  `VANTAGE_BEACON=true` and `VANTAGE_SITE_HOSTS=www.example.com`, and add
  one line to the pages:

  ```html
  <script>navigator.sendBeacon("https://<vantage>/_vantage/hit",
    JSON.stringify({p: location.pathname, r: document.referrer}))</script>
  ```

  The browser sends it after the page loads and never waits for it, so the
  page can't be slowed or broken. The cost: it needs JavaScript, so bots and
  scanners aren't counted, and some blockers may drop it. Beacons need no
  token, so they're limited to pages on `VANTAGE_SITE_HOSTS` and 30 a minute
  per IP. Set `VANTAGE_PUBLIC_PATHS` (for example `/,/blog/*`) so made-up
  paths can't appear on the public live page.

- **On a private network** (for example a Railway service with no public
  domain, next to the app in the same project): set
  `VANTAGE_INGEST_PRIVATE=true` and leave `VANTAGE_INGEST_TOKEN` unset. Only
  services on that network can reach the collector, so there's no secret to
  share; the app points at `http://<service>.railway.internal:8080`. Never
  give that service a public domain.

**What you lose when Vantage is down:** the events for that time. The hooks
don't retry, on purpose. A queue that fills up drops its oldest events. The
stats lag the traffic by up to one flush interval (2 s in the Python hook).

`scripts/failtest.sh` loads an app while its collector is killed, refusing
connections, hanging and answering in 5 s, and reports errors and latency per
phase. My numbers are in [RESULTS.md](RESULTS.md).

## 2. Reverse proxy mode

### What it costs and what can go wrong

- **Availability:** if Vantage is down, the site behind it is down. The
  platform restarts it on a failed health check (`/_vantage/healthz`), but
  that isn't failover. Rollback is one DNS record or one domain move,
  written down below.
- **Latency:** every request takes one more hop.
- **The origin sees Vantage, not the visitor.** Its own analytics, geo and bot
  rules see the proxy's address. Vantage passes `X-Forwarded-For`,
  `X-Forwarded-Host` and `X-Forwarded-Proto`.
- **Redirects:** the origin gets its own hostname in `Host`. Vantage rewrites
  any redirect that points at the origin's hostname back to the hostname the
  visitor used.

## Variables (both modes)

| Variable | Example | Notes |
|---|---|---|
| `VANTAGE_BACKEND` | `https://origin.example.com` | proxy mode only; leave empty for a collector |
| `VANTAGE_INGEST` + `VANTAGE_INGEST_TOKEN` | `true` | collector mode: accept events at `/_vantage/ingest` |
| `VANTAGE_SITE_HOSTS` | `www.example.com,example.com` | hostnames the live page may show counts for |
| `VANTAGE_LISTEN` | `:8080` | point the Railway domain at this port |
| `VANTAGE_IP_HEADER` | `X-Real-IP` | Railway's edge sets it; don't use a header clients can set themselves |
| `VANTAGE_SITE`, `VANTAGE_TZ` | `www.leo-zhang.com`, `America/Toronto` | report title, where days start |
| `VANTAGE_RATELIMIT` | `300` | per IP per 10 s; leave unset in front of APIs that shared IPs call (webhooks) |
| `VANTAGE_EXACT` | `true` | exact counts beside the sketches, for comparison; capped at 500K entries |
| `VANTAGE_LIVE` | `true` | public live page at `/_vantage/live`, totals only |
| `VANTAGE_PATH_IDS` | `true` | record id-like path segments as `:id` |
| `VANTAGE_PATH_COLLAPSE` | `/api/links/` | record everything after these prefixes as `:rest` |
| `VANTAGE_STATS_EVERY` | `5m` | log a `vantage-stats` JSON line (memory, CPU, sketch vs exact) |
| `VANTAGE_REPORT_PATH` + `VANTAGE_REPORT_PASSWORD` | `/_vantage/report` | Markdown report behind Basic auth |
| `VANTAGE_UPSTREAM_HEADER` + `VANTAGE_UPSTREAM_HEADER_VALUE` | `x-vercel-protection-bypass` | a header sent to the origin on every request |

## Proxy mode, step by step

### In front of a site on Vercel

The site's `*.vercel.app` URLs sit behind Vercel Deployment Protection (a
302 to a Vercel login), so Vantage sends Vercel's bypass header instead:

1. Vercel → the project → **Settings → Deployment Protection → Protection
   Bypass for Automation → Add Secret**. Copy it.
2. Railway → new service → **Docker image** `ghcr.io/leo-zh9/vantage:sha-<short>`.
   Set the variables above, with `VANTAGE_BACKEND` = the project's production
   `.vercel.app` domain, `VANTAGE_UPSTREAM_HEADER=x-vercel-protection-bypass`
   and `VANTAGE_UPSTREAM_HEADER_VALUE` = the secret.
3. **Settings → Networking → Generate Domain** (port 8080). Check through it:
   `curl -sI https://<service>.up.railway.app | head -1` gives 200, and
   `/_vantage/live` loads.
4. **Settings → Networking → Custom Domain** `www.example.com`. Railway shows
   a CNAME and a TXT record. In Vercel → **Domains → example.com → DNS
   Records**, add the TXT first (no effect on traffic), then the CNAME `www`
   → the value Railway shows, TTL 60.
5. Leave `www` on the Vercel project. The apex's **Redirect to** setting can
   only target a domain that is on the project, so removing `www` would break
   the bare domain. The DNS record decides where `www` goes.

Check: `curl -sI https://www.example.com | grep -i x-railway` shows the
request went through Railway, and `curl -sI https://example.com` still
redirects to `www`.

**Rollback:** delete the `www` CNAME in Vercel. With a 60 s TTL, traffic goes
straight back to Vercel, because `www` never left the project.

### In front of an app already on Railway

If the app's users reach it at a Railway hostname
(`app-production-xxxx.up.railway.app`), and that hostname is baked into OAuth
redirect URIs, webhooks or a client manifest, move the hostname to Vantage
rather than changing the app's URL anywhere:

1. Deploy Vantage as a separate service (`VANTAGE_BACKEND` = the app's current
   hostname) with its own generated domain, and test through that domain:
   health check, sign-in page, a redirect such as `/portal` → `/portal/`.
2. Give the app a second domain, `app-origin-xxxx.up.railway.app`, and point
   `VANTAGE_BACKEND` at it. (If the platform allows only one, set
   `VANTAGE_BACKEND` to the origin name you are about to create and deploy
   first, then rename the app's domain to it.)
3. Remove the original hostname from the app and add the same hostname to the
   Vantage service, one straight after the other.

**Rollback:** remove the hostname from Vantage and add it back to the app.

For an app that handles private data, also set `VANTAGE_PATH_IDS=true` and
`VANTAGE_PATH_COLLAPSE` for any route whose tail is a token or a name, leave
`VANTAGE_LIVE` off, and don't set a rate limit if webhooks or link fetches
arrive from shared IPs. Vantage never records bodies, cookies, auth headers
or query strings.

## Other hosts

Anything that runs a container and gives it a public HTTPS hostname works:
Fly.io, Render, a VPS with Caddy in front. `compose.yaml` shows the same
configuration with flags.
