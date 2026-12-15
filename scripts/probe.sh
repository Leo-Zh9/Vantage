#!/usr/bin/env bash
# Paired latency probe: alternates requests to a direct URL and a URL that goes
# through Vantage, so both see the same network, time of day and cache state.
# Prints one JSON line per request:
#   {"t":unix,"via":"direct|vantage","path":"/","code":200,"connect":s,"tls":s,"ttfb":s,"total":s}
# Usage: probe.sh <direct-base-url> <vantage-base-url|-> [rounds] [paths...]
# If $PROBE_BYPASS is set, direct requests carry it as x-vercel-protection-bypass
# (for probing a protected Vercel origin directly once www points at Vantage).
set -euo pipefail
direct=$1 through=$2 rounds=${3:-5}
shift 3 || true
paths=("$@")
[ ${#paths[@]} -eq 0 ] && paths=(/ /robots.txt)
ua="vantage-probe-bot/1 (+https://github.com/Leo-Zh9/Vantage)"
one() { # via base path
  local extra=()
  [ "$1" = direct ] && [ -n "${PROBE_BYPASS:-}" ] && extra=(-H "x-vercel-protection-bypass: $PROBE_BYPASS")
  curl -s -o /dev/null -A "$ua" -H 'Cache-Control: no-cache' ${extra[@]+"${extra[@]}"} \
    -w "{\"t\":$(date +%s),\"target\":\"${PROBE_LABEL:-}\",\"via\":\"$1\",\"path\":\"$3\",\"code\":%{http_code},\"connect\":%{time_connect},\"tls\":%{time_appconnect},\"ttfb\":%{time_starttransfer},\"total\":%{time_total}}\n" \
    "$2$3" || echo "{\"t\":$(date +%s),\"via\":\"$1\",\"path\":\"$3\",\"code\":0}"
}
for ((r = 0; r < rounds; r++)); do
  for p in "${paths[@]}"; do
    if ((r % 2)); then # alternate which goes first
      [ "$through" != "-" ] && one vantage "$through" "$p"
      one direct "$direct" "$p"
    else
      one direct "$direct" "$p"
      [ "$through" != "-" ] && one vantage "$through" "$p"
    fi
  done
done
