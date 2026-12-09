# Deer-Go (локальный Deep Research на Go + Eino)

Рабочий пример Deep Research из статьи [`docs/article.md`](docs/article.md):
граф агентов CloudWeGo **Eino** (Coordinator → Planner → Human-in-the-Loop → Research Team → Reporter), общий `State`, `CheckPointStore`, MCP-инструменты и SSE.

Исходная реализация: [cloudwego/eino-examples/.../deer-go](https://github.com/cloudwego/eino-examples/tree/main/flow/agent/deer-go).

## Что поднимает Docker

| Сервис | Порт | Назначение |
|--------|------|------------|
| `deer-go` | `8000` | HTTP API + SSE (`POST /api/chat/stream`) |
| `ollama` | `11434` | Локальная OpenAI-совместимая LLM |
| `ollama-init` | — | Один раз тянет модель (`qwen2.5:3b` по умолчанию) |

Внутри `deer-go` по stdio стартуют локальные MCP без платных ключей:

- **search** — `web_search` (DuckDuckGo) и `fetch_url`
- **python** — REPL (`execute_python`, …)

## Быстрый старт

Через Make:

```bash
make setup
make up-build
make logs          # дождаться "HTTP server listening"
make smoke         # SSE smoke / auto-accept
make help          # все цели
```

Или вручную:

```bash
cp .env.example .env
docker compose up --build -d
docker compose logs -f deer-go   # дождаться "HTTP server listening"
```

Первый запуск скачает образ Ollama и модель (~2 GB для `qwen2.5:3b`) — это может занять время.
Если `ollama-init` не дотянул модель из‑за сети, выполните вручную:

```bash
docker exec -it eino_deer_go_intro-ollama-1 ollama pull qwen2.5:3b
```

Проверка:

```bash
chmod +x scripts/smoke_chat.sh
./scripts/smoke_chat.sh "Сравни Go и Rust для backend. Кратко."
```

Или вручную:

```bash
curl -N -X POST http://127.0.0.1:8000/api/chat/stream \
  -H 'Content-Type: application/json' \
  -d '{
    "thread_id": "demo-1",
    "messages": [{"role":"user","content":"Обзор MCP для AI-агентов"}],
    "auto_accepted_plan": true,
    "max_plan_iterations": 1,
    "max_step_num": 2
  }'
```

Human-in-the-Loop: отправьте запрос с `"auto_accepted_plan": false`. В SSE придёт событие `interrupt`. Затем повторите запрос с тем же `thread_id` и `"interrupt_feedback": "accepted"` (или `"edit_plan"`).

## Конфигурация

- Шаблон для хоста: `conf/deer-go.yaml.example` → скопируйте в `conf/deer-go.yaml`
- Конфиг в контейнере: `conf/deer-go.yaml.docker`
- Переопределение LLM через env (см. `.env.example`): `MODEL_BASE_URL`, `MODEL_API_KEY`, `MODEL_NAME`

Пример с OpenAI вместо Ollama:

```bash
# в .env
MODEL_BASE_URL=https://api.openai.com/v1
MODEL_API_KEY=sk-...
MODEL_NAME=gpt-4o-mini
MODEL_USE_JSON_SCHEMA=true
```

И в `docker-compose.yml` для `deer-go` добавьте `WAIT_OLLAMA=false` (или уберите зависимость от `ollama` / `ollama-init`).

## Запуск без Docker (опционально)

Нужны Go 1.25+, [uv](https://github.com/astral-sh/uv), локальный Ollama (или другой OpenAI-compatible endpoint).

```bash
cd biz/mcps/search && uv sync
cd ../python && uv sync
cd ../../..
cp conf/deer-go.yaml.example conf/deer-go.yaml
# поправьте base_url / model в conf/deer-go.yaml
./run.sh -s          # HTTP :8000
./run.sh             # консольный режим (план принимается автоматически)
```

## Карта кода (как в статье)

| Тема статьи | Код |
|-------------|-----|
| Граф агентов / `agentHandOff` | `biz/eino/builder.go` |
| Coordinator / Planner / Human / Researcher | `biz/eino/*.go` |
| `State`, SQLite `CheckPointStore` | `biz/model/state.go`, `biz/model/checkpoint_sqlite.go` |
| `InterruptAndRerun` | `biz/eino/human_feedback.go` |
| MCP | `biz/infra/mcp.go`, `biz/mcps/*` |
| SSE + callbacks | `biz/handler/deer.go`, `biz/infra/logger.go` |

## Примечания

- `CheckPointStore` в демо — SQLite-файл (`CHECKPOINT_PATH`, volume `deer_go_data`); сессии переживают рестарт одного контейнера. Для нескольких инстансов логичнее Redis/Postgres.
- Для tool-calling лучше модели с поддержкой tools (по умолчанию `qwen2.5:3b`). Лёгкие модели могут хуже вызывать MCP.
- Сетевой поиск идёт через DuckDuckGo; качество и доступность зависят от сети хоста.
