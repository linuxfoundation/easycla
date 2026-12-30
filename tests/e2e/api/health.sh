#!/usr/bin/env bash
# Copyright The Linux Foundation and each contributor to CommunityBridge.
# SPDX-License-Identifier: MIT
# Build under test: v4/v3 health, dot-segment paths, legacy health + X-EasyCLA-Backend header, legacy alias redirect.
set -uo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib/common.sh"

e2e_http anon GET "$API_V4/v4/ops/health"; code=$E2E_LAST_CODE
if [ "$code" != 200 ]; then
  e2e_result HEALTH-V4 FAIL "v4 /ops/health -> $code"
elif info=$(python3 -I - "$E2E_HTTP_OUT" 2>/dev/null <<'PY'
import json
import sys
with open(sys.argv[1]) as f:
    data = json.load(f)
print(json.dumps({"githash": data.get("Githash"), "build": data.get("BuildTimeStamp"),
                  "health": data.get("Status"), "version": data.get("Version")}))
sys.exit(0 if data.get("Status") == "healthy" else 1)
PY
); then
  e2e_result HEALTH-V4 PASS "v4 /ops/health 200 $info" "$info"
else
  e2e_result HEALTH-V4 FAIL "v4 /ops/health 200, expected Status=healthy, got ${info:-invalid JSON}" "$info"
fi
e2e_check HEALTH-V3 anon "200|401" GET "$API_V4/v3/ops/health"

for t in "V4 $API_V4/v4/ops/health/../health" "V3 $LEGACY_API/v3/ops/health/../health"; do
  set -- $t
  code=$(curl -s --max-time 30 --path-as-is -o /dev/null -w '%{http_code}' "$2")
  if [ "$code" = 400 ]; then e2e_result "HEALTH-$1-DOT-SEGMENT" PASS "${2#*://*/} -> 400"
  else e2e_result "HEALTH-$1-DOT-SEGMENT" FAIL "${2#*://*/} -> $code (expected 400)"; fi
done

hdr="$E2E_EVIDENCE_DIR/legacy-health.headers"
code=$(curl -s --max-time 30 -D "$hdr" -o "$E2E_EVIDENCE_DIR/legacy-health.json" -w '%{http_code}' "$LEGACY_API/v2/health")
backend=$(grep -i '^x-easycla-backend' "$hdr" | tr -d '\r' | sed 's/^[^:]*: *//' | sed -n '$p')
if [ "$code" = 200 ]; then e2e_result HEALTH-LEGACY PASS "legacy /v2/health 200 (X-EasyCLA-Backend: ${backend:-absent})" "{\"backend\":$(e2e_json_escape "${backend:-}")}"
else e2e_result HEALTH-LEGACY FAIL "legacy /v2/health -> $code"; fi

if [ -n "${LEGACY_API_ALIAS:-}" ]; then
  code=$(curl -s --max-time 30 -o /dev/null -w '%{http_code}' "$LEGACY_API_ALIAS/v2/health")
  case "$code" in
    200|301|302|308) e2e_result HEALTH-LEGACY-ALIAS PASS "$LEGACY_API_ALIAS/v2/health -> $code" ;;
    *) e2e_result HEALTH-LEGACY-ALIAS FAIL "$LEGACY_API_ALIAS/v2/health -> $code" ;;
  esac
fi
e2e_summary_line
[ "$E2E_FAIL" = 0 ]
