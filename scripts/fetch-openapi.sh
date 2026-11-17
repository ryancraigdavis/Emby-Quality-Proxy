#!/usr/bin/env bash
# Save the Emby server's OpenAPI document to fixtures/openapi.json.
# Usage: scripts/fetch-openapi.sh http://EMBY_LAN_IP:8096
set -euo pipefail

base="${1:?usage: fetch-openapi.sh http://EMBY_LAN_IP:8096}"
out="$(dirname "$0")/../fixtures/openapi.json"
mkdir -p "$(dirname "$out")"

for path in /emby/openapi /emby/openapi.json /emby/swagger; do
	if curl -fsS --max-time 20 "${base}${path}" -o "$out.tmp" && head -c 1 "$out.tmp" | grep -q '{'; then
		mv "$out.tmp" "$out"
		echo "saved ${base}${path} -> $out"
		exit 0
	fi
done

rm -f "$out.tmp"
echo "no OpenAPI document found at ${base}" >&2
exit 1
