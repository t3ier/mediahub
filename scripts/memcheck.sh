#!/usr/bin/env bash
# Démarre mediahub avec une configuration temporaire, attend 60 s, lit VmRSS et compare à la limite.
# Usage : memcheck.sh <binaire> [limite_en_Mo]
set -euo pipefail
bin="${1:?binaire requis}"
limit="${2:-60}"
tmp="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$tmp"' EXIT
cat >"$tmp/c.yaml" <<EOF
listen: "127.0.0.1:18080"
data_dir: "$tmp/data"
EOF
"$bin" serve --config "$tmp/c.yaml" >"$tmp/log" 2>&1 &
pid=$!
for _ in $(seq 1 20); do curl -fsS -m 1 http://127.0.0.1:18080/healthz >/dev/null 2>&1 && break; sleep 0.5; done
sleep "${MEMCHECK_WAIT:-60}"
rss_kb="$(awk '/VmRSS/ {print $2}' "/proc/$pid/status")"
rss_mb=$((rss_kb / 1024))
echo "VmRSS = ${rss_mb} Mo (limite ${limit} Mo)"
[ "$rss_mb" -le "$limit" ] || { echo "ECHEC: trop de mémoire"; exit 1; }
