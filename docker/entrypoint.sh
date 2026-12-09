#!/usr/bin/env bash
set -euo pipefail

MODEL_BASE_URL="${MODEL_BASE_URL:-http://ollama:11434/v1}"
MODEL_NAME="${MODEL_NAME:-qwen2.5:3b}"
OLLAMA_HOST_URL="${OLLAMA_HOST_URL:-http://ollama:11434}"
WAIT_OLLAMA="${WAIT_OLLAMA:-true}"

if [[ "${WAIT_OLLAMA}" == "true" ]]; then
  echo "Waiting for Ollama at ${OLLAMA_HOST_URL} ..."
  for i in $(seq 1 60); do
    if curl -fsS "${OLLAMA_HOST_URL}/api/tags" >/dev/null 2>&1; then
      echo "Ollama is up."
      break
    fi
    if [[ "$i" -eq 60 ]]; then
      echo "WARNING: Ollama did not become ready in time; continuing anyway."
    fi
    sleep 2
  done

  echo "Waiting for model ${MODEL_NAME} ..."
  for i in $(seq 1 90); do
    if curl -fsS "${OLLAMA_HOST_URL}/api/tags" 2>/dev/null | grep -Fq "\"${MODEL_NAME}\""; then
      echo "Model ${MODEL_NAME} is ready."
      break
    fi
    if [[ "$i" -eq 90 ]]; then
      echo "WARNING: model ${MODEL_NAME} not found yet; continuing anyway."
    fi
    sleep 2
  done
fi

export MODEL_BASE_URL MODEL_NAME
export MODEL_API_KEY="${MODEL_API_KEY:-ollama}"

echo "Starting Deer-Go (MODEL_BASE_URL=${MODEL_BASE_URL}, MODEL_NAME=${MODEL_NAME})"
exec /app/deer-go "$@"
