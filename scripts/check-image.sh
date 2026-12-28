#!/usr/bin/env bash
# Checks a built image: scripts/check-image.sh <image>
# It must start without an inverter, report that honestly, stop cleanly on SIGTERM
# and contain no fixable HIGH or CRITICAL vulnerability.
set -euo pipefail
image="$1"
cd "$(dirname "$0")/.."

# 192.0.2.0/24 is reserved for documentation: nothing answers there.
id=$(docker run -d --read-only --cap-drop ALL -p 127.0.0.1::9105 \
	-e DEYE_ADDR=192.0.2.10 -e DEYE_LOGGER_SERIAL=1234567890 "$image")
trap 'docker rm -f "$id" >/dev/null' EXIT
base="http://$(docker port "$id" 9105/tcp | head -1)"

curl -fsS --retry 10 --retry-delay 1 --retry-all-errors "$base/healthz"
code=$(curl -s -o /dev/null -w '%{http_code}' "$base/readyz")
[ "$code" = 503 ] || { echo "/readyz returned $code, want 503"; exit 1; }
curl -fsS "$base/metrics" | grep -x 'deye_up 0'
docker stop -t 10 "$id" >/dev/null
code=$(docker inspect "$id" --format '{{.State.ExitCode}}')
[ "$code" = 0 ] || { echo "exit code $code after SIGTERM, want 0"; docker logs "$id"; exit 1; }

# Scans the sources too, and installs the pinned Trivy.
scripts/security-scan.sh trivy
bin/tools/trivy image --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 --no-progress --skip-db-update "$image"
echo "image is fine"
