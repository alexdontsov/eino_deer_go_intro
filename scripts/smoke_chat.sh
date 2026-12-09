#!/usr/bin/env bash
# Smoke-test Deer-Go SSE chat endpoint (auto-accepts plan).
set -euo pipefail

BASE_URL="${BASE_URL:-http://127.0.0.1:8000}"
THREAD_ID="${THREAD_ID:-smoke-$(date +%s)}"
QUERY="${1:-Compare Go and Rust for backend services in 2024. Keep it short.}"

payload=$(cat <<EOF
{
  "thread_id": "${THREAD_ID}",
  "messages": [{"role": "user", "content": $(python3 -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$QUERY")}],
  "auto_accepted_plan": true,
  "enable_background_investigation": false,
  "max_plan_iterations": 1,
  "max_step_num": 1
}
EOF
)

echo "POST ${BASE_URL}/api/chat/stream  thread_id=${THREAD_ID}"
echo "query: ${QUERY}"
echo "----- SSE stream -----"

curl -N -sS \
  -X POST "${BASE_URL}/api/chat/stream" \
  -H 'Content-Type: application/json' \
  -H 'Accept: text/event-stream' \
  -d "${payload}"
