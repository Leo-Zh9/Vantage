# Deploying Vantage in front of www.leo-zhang.com

Vantage runs on Fly.io and sits between visitors and the site's Vercel
deployment. Visitors keep typing `leo-zhang.com`; only one DNS record changes.

```
before:  visitor ──▶ Vercel (www.leo-zhang.com)
after:   visitor ──▶ Fly.io: Vantage (Toronto) ──▶ Vercel (<project>.vercel.app)
```

`leo-zhang.com` (the apex) redirects to `www.leo-zhang.com` on Vercel. The
apex stays on Vercel. Only `www` moves, and the apex redirect keeps sending
people to it.

The same steps work for any site whose origin has a public URL: skip step 1's
protection bypass if your origin isn't protected, and use your own DNS host
in steps 4 and 5.

## What it costs and what can go wrong

- **Cost:** Fly's Free plan includes $5 of usage a month and needs a card. One
  always-on `shared-cpu-1x` machine with 256 MB and no volume costs less than
  that, so the bill is $0. Past $5, Fly moves the account to pay-as-you-go
  rather than shutting it down. Check fly.io/pricing.
- **Latency:** every visit takes one more hop (visitor → Toronto → Vercel's
  edge). The measured cost is in [RESULTS.md](RESULTS.md).
- **Availability:** if Vantage is down, `www` is down. Fly restarts it on a
  failed health check. Deploys are blue-green: the new machine has to pass
  its health check before the old one stops. Rollback is one DNS record.
- **Vercel sees Vantage, not the visitor.** Vercel's own analytics, geo
  headers and bot protection all see Fly's address. The bypass header also
  skips Vercel's firewall rules for these requests. Vantage's own
  `-ratelimit` is on for that reason.
- **Host header:** Vercel gets the request for `<project>.vercel.app`, with
  the original host in `X-Forwarded-Host`. A static or ordinary Next.js site
  doesn't care. If the site builds absolute URLs from the request host (for
  example OG image URLs), check them after the switch.

## 1. Let Vantage reach the Vercel origin

The project's `*.vercel.app` URLs sit behind Vercel Deployment Protection,
so a plain request gets a 302 to a Vercel login. Vantage sends Vercel's
bypass header on every origin request instead:

1. Vercel → the `personal-website` project → **Settings → Deployment
   Protection → Protection Bypass for Automation** → **Add Secret**. Copy it.
2. Note the project's production domain from **Settings → Domains**, the one
   ending in `.vercel.app`.

Check that it works (prints `200`):

```bash
curl -s -o /dev/null -w '%{http_code}\n' -H "x-vercel-protection-bypass: <secret>" https://<project>.vercel.app/
```

## 2. Deploy to Fly

```bash
brew install flyctl
fly auth login
```

Edit `fly.toml`: set `app` to a unique name, and replace
`REPLACE-WITH-YOUR-PROJECT.vercel.app` with the origin from step 1. Then:

```bash
fly launch --no-deploy --copy-config --name <app-name>
fly secrets set VANTAGE_UPSTREAM_HEADER_VALUE='<secret from step 1>'
fly secrets set VANTAGE_REPORT_PASSWORD="$(openssl rand -base64 24)"   # save this password
fly deploy
```

`fly deploy` pulls the public image `ghcr.io/leo-zh9/vantage:latest`.

Test it before touching DNS. The site should load through Fly:

```bash
curl -sI https://<app-name>.fly.dev | head -1                  # 200 from the site
curl -s  https://<app-name>.fly.dev/_vantage/healthz           # ok
open https://<app-name>.fly.dev/_vantage/live                  # live page
```

## 3. Get the certificate before moving traffic

```bash
fly certs add www.leo-zhang.com
fly certs setup www.leo-zhang.com
```

The second command prints a DNS validation record, a CNAME for
`_acme-challenge.www.leo-zhang.com`. Add it in Vercel: **Domains →
leo-zhang.com → DNS Records**. This record doesn't affect traffic. Wait until
`fly certs check www.leo-zhang.com` reports the certificate as issued. Fly
then holds a valid certificate before any traffic arrives, so the switch
causes no HTTPS errors.

## 4. Switch www to Fly

In the same DNS Records page, add:

| Name | Type | Value | TTL |
|---|---|---|---|
| `www` | `CNAME` | `<app-name>.fly.dev` | 60 |

Leave `www.leo-zhang.com` on the Vercel project. The apex's **Redirect to**
setting can only target a domain that is on the project, so removing `www`
would break `leo-zhang.com`. The DNS record decides where `www` goes, and
Vercel may show `www` as misconfigured; that warning is expected.

Verify:

```bash
dig +short www.leo-zhang.com                                     # a fly.dev name / Fly IPs
curl -sI https://www.leo-zhang.com | grep -i fly-request-id     # present = through Vantage
curl -sI https://leo-zhang.com | grep -i location               # still https://www.leo-zhang.com/
```

## 5. Read the numbers

- **Live page (public, totals only):** `https://www.leo-zhang.com/_vantage/live`
- **Markdown report:** `https://www.leo-zhang.com/_vantage/report`, with the
  password from step 2 (any username).
- **Full dashboard:** `fly proxy 9090:9090`, then open `http://localhost:9090`.
- **Process and accuracy samples:** every 5 minutes Vantage logs a
  `vantage-stats {json}` line: memory, CPU seconds, requests, sketch against
  exact. `fly logs | grep vantage-stats`.

## Rollback

Delete the `www` CNAME record in Vercel DNS. With a 60 s TTL, traffic goes
straight back to Vercel within minutes, because `www` never left the project.
The Fly app can stay or be destroyed with `fly apps destroy <app-name>`.
