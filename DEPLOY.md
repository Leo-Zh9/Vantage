# Deploying Vantage

Vantage is configured entirely through `VANTAGE_*` variables (each flag
`-some-flag` is also `VANTAGE_SOME_FLAG`), so any platform that runs a
container works. These notes cover Railway, which is where mine runs, in two
setups:

1. in front of a site hosted elsewhere (my personal site on Vercel), and
2. in front of an app that already runs on Railway.

Pin the image to a commit (`ghcr.io/leo-zh9/vantage:sha-<short>`), not
`:latest`, so a redeploy never picks up code you haven't looked at.

## What it costs and what can go wrong

- **Cost:** one small container. Vantage idles at a few tens of MB of RAM and
  almost no CPU; on Railway's usage pricing that is well under a dollar a
  month, plus egress for the traffic it relays.
- **Latency:** every request takes one more hop. The measured cost is in
  [RESULTS.md](RESULTS.md).
- **Availability:** if Vantage is down, the site behind it is down. Railway
  restarts it on a failed health check (`/_vantage/healthz`). Rollback is
  always one DNS record or one domain move, written down below.
- **The origin sees Vantage, not the visitor.** Its own analytics, geo and bot
  rules see Railway's address. Vantage passes `X-Forwarded-For`,
  `X-Forwarded-Host` and `X-Forwarded-Proto`.
- **Redirects:** the origin gets its own hostname in `Host`. Vantage rewrites
  any redirect that points at the origin's hostname back to the hostname the
  visitor used.

## Variables

| Variable | Example | Notes |
|---|---|---|
| `VANTAGE_BACKEND` | `https://origin.example.com` | required |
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

## 1. In front of a site on Vercel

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

## 2. In front of an app already on Railway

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
