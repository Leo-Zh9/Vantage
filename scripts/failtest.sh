#!/usr/bin/env bash
# Load an app while its Vantage collector is healthy, killed, refusing,
# hanging and slow, then back; print one JSON line per phase.
#
# The app must send its events to http://127.0.0.1:18091 (the fault proxy),
# with the same token as $VANTAGE_INGEST_TOKEN. Build the tools first:
#   go build -o failtest ./tools/failtest && go build -o vantage ./cmd/vantage
# Usage: scripts/failtest.sh <app base URL> <comma-separated paths> [rate] [seconds per phase]
set -euo pipefail
APP=$1 PATHS=$2 RATE=${3:-100} SECS=${4:-60}
FT=${FAILTEST_BIN:-./failtest} VT=${VANTAGE_BIN:-./vantage} LOGS=${LOG_DIR:-.}
: "${VANTAGE_INGEST_TOKEN:?set VANTAGE_INGEST_TOKEN}"

vpid=""
start_vantage() {
  "$VT" -ingest -listen 127.0.0.1:18090 -admin 127.0.0.1:18099 -exact -path-ids >>"$LOGS/vantage.log" 2>&1 &
  vpid=$!
  sleep 1
}
stop_vantage() { [ -n "$vpid" ] && kill "$vpid" 2>/dev/null && wait "$vpid" 2>/dev/null; vpid=""; }
count() { curl -s -m 1 127.0.0.1:18099/api/stats | python3 -c 'import json,sys; print(json.load(sys.stdin)["total_requests"])' 2>/dev/null || echo 0; }
mode() { curl -s -m 2 -X POST "127.0.0.1:18092/mode?m=$1" >/dev/null; }
phase() { # label
  local before after line
  before=$(count)
  line=$("$FT" load -url "$APP" -paths "$PATHS" -rate "$RATE" -for "${SECS}s" -label "$1")
  sleep 4 # one flush interval and a bit, so counts that will arrive have arrived
  after=$(count)
  echo "${line%\}},\"counted_by_vantage\":$((after - before))}"
}

"$FT" fault -listen 127.0.0.1:18091 -to http://127.0.0.1:18090 -control 127.0.0.1:18092 >>"$LOGS/fault.log" 2>&1 &
fpid=$!
trap 'stop_vantage; kill $fpid 2>/dev/null' EXIT
sleep 1
start_vantage
"$FT" load -url "$APP" -paths "$PATHS" -rate 20 -for 5s -label warmup >/dev/null

mode pass; phase healthy-1
phase healthy-2
stop_vantage; phase collector-killed
mode refuse; phase connection-refused
mode hang; phase collector-hangs
start_vantage; mode slow; phase collector-slow-5s
mode pass; phase collector-back
