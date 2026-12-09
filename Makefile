# Deer-Go — local Deep Research (Go + Eino)
# Usage: make help

SHELL := /bin/bash
.DEFAULT_GOAL := help

COMPOSE      ?= docker compose
BASE_URL      ?= http://127.0.0.1:8000
MODEL_NAME    ?= qwen2.5:3b
QUERY         ?= Сравни LangGraph, CrewAI и Eino для multi-agent бэкенда. Кратко.
THREAD_ID     ?= demo-$(shell date +%s)
OLLAMA_CTR    ?= $$( $(COMPOSE) ps -q ollama 2>/dev/null )

.PHONY: help env setup config mcp \
	up up-build down restart logs logs-all ps rebuild pull-model \
	smoke chat hitl-start hitl-accept \
	test test-model build run run-server tidy clean

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*##"; printf "\nTargets:\n"} \
		/^[a-zA-Z0-9_.-]+:.*##/ { printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)
	@printf "\nExamples:\n"
	@printf "  make setup && make up-build\n"
	@printf "  make logs\n"
	@printf "  make smoke\n"
	@printf "  make chat QUERY='Обзор MCP для AI-агентов'\n"
	@printf "  make hitl-start THREAD_ID=article-1\n"
	@printf "  make hitl-accept THREAD_ID=article-1\n\n"

# ── environment ──────────────────────────────────────────────

env: ## Create .env from .env.example if missing
	@if [ ! -f .env ]; then cp .env.example .env && echo "created .env"; else echo ".env already exists"; fi

config: ## Create conf/deer-go.yaml from example if missing
	@if [ ! -f conf/deer-go.yaml ]; then \
		cp conf/deer-go.yaml.example conf/deer-go.yaml && echo "created conf/deer-go.yaml"; \
	else echo "conf/deer-go.yaml already exists"; fi

mcp: ## Sync local MCP tool environments (uv)
	cd biz/mcps/search && uv sync
	cd biz/mcps/python && uv sync

setup: env config ## Prepare .env + local yaml (Docker needs only .env)

# ── docker ───────────────────────────────────────────────────

up: setup ## Start stack in background
	$(COMPOSE) up -d

up-build: setup ## Build images and start stack
	$(COMPOSE) up --build -d

down: ## Stop stack
	$(COMPOSE) down

restart: ## Restart deer-go service
	$(COMPOSE) restart deer-go

logs: ## Follow deer-go logs
	$(COMPOSE) logs -f deer-go

logs-all: ## Follow all services
	$(COMPOSE) logs -f

ps: ## Show compose status
	$(COMPOSE) ps

rebuild: ## Rebuild deer-go image without cache and restart it
	$(COMPOSE) build --no-cache deer-go
	$(COMPOSE) up -d deer-go

pull-model: ## Pull Ollama model inside compose (MODEL_NAME=$(MODEL_NAME))
	@cid="$(OLLAMA_CTR)"; \
	if [ -z "$$cid" ]; then echo "ollama is not running; try: make up"; exit 1; fi; \
	docker exec -it "$$cid" ollama pull "$(MODEL_NAME)"

# ── API / demos ──────────────────────────────────────────────

smoke: ## SSE smoke test (auto-accept plan). Optional: QUERY='...'
	BASE_URL="$(BASE_URL)" ./scripts/smoke_chat.sh "$(QUERY)"

chat: smoke ## Alias for smoke

hitl-start: ## Start HITL flow (wait for interrupt). THREAD_ID / QUERY optional
	@echo "POST $(BASE_URL)/api/chat/stream  thread_id=$(THREAD_ID)  auto_accepted_plan=false"
	@THREAD_ID="$(THREAD_ID)" QUERY="$(QUERY)" curl -N -sS -X POST "$(BASE_URL)/api/chat/stream" \
		-H 'Content-Type: application/json' \
		-H 'Accept: text/event-stream' \
		-d "$$(THREAD_ID="$(THREAD_ID)" QUERY="$(QUERY)" python3 -c 'import json,os; print(json.dumps({\
			"thread_id": os.environ["THREAD_ID"],\
			"messages": [{"role":"user","content": os.environ["QUERY"]}],\
			"auto_accepted_plan": False,\
			"max_plan_iterations": 1,\
			"max_step_num": 2\
		}))')"
	@echo
	@echo "Next: make hitl-accept THREAD_ID=$(THREAD_ID)"

hitl-accept: ## Resume HITL with accepted plan (same THREAD_ID)
	@test -n "$(THREAD_ID)" || (echo "THREAD_ID is required"; exit 1)
	@echo "POST $(BASE_URL)/api/chat/stream  thread_id=$(THREAD_ID)  interrupt_feedback=accepted"
	@THREAD_ID="$(THREAD_ID)" curl -N -sS -X POST "$(BASE_URL)/api/chat/stream" \
		-H 'Content-Type: application/json' \
		-H 'Accept: text/event-stream' \
		-d "$$(THREAD_ID="$(THREAD_ID)" python3 -c 'import json,os; print(json.dumps({\
			"thread_id": os.environ["THREAD_ID"],\
			"messages": [{"role":"user","content":"accepted"}],\
			"auto_accepted_plan": False,\
			"interrupt_feedback": "accepted",\
			"max_plan_iterations": 1,\
			"max_step_num": 2\
		}))')"

# ── local Go (without Docker) ────────────────────────────────

tidy: ## go mod tidy
	go mod tidy

test: ## Run Go tests
	go test ./...

test-model: ## Run model package tests only
	go test ./biz/model/ -count=1

build: ## Build binary via ./run.sh (no start)
	@mkdir -p output/bin output/conf
	@cp conf/* output/conf/ 2>/dev/null || true
	go build -buildvcs=false -o output/bin/deer-flow-go .

run-server: config mcp ## Build and run HTTP server locally (./run.sh -s)
	./run.sh -s

run: config mcp ## Build and run console mode locally
	./run.sh

# ── cleanup ──────────────────────────────────────────────────

clean: ## Remove local build artifacts and SQLite checkpoint files
	rm -rf output /tmp/deer-go-test
	rm -f data/checkpoints.db data/checkpoints.db-shm data/checkpoints.db-wal
