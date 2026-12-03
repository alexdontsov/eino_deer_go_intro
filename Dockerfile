# syntax=docker/dockerfile:1

FROM golang:1.25-bookworm AS builder

ENV GOPROXY=https://goproxy.io,https://goproxy.cn,https://proxy.golang.org,direct

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -buildvcs=false -o /out/deer-go .

FROM python:3.12-slim-bookworm

ENV DEBIAN_FRONTEND=noninteractive \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    UV_LINK_MODE=copy \
    HOST=0.0.0.0 \
    PORT=8000 \
    DEER_GO_CONFIG=/app/conf/deer-go.yaml

RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl \
    && rm -rf /var/lib/apt/lists/* \
    && curl -LsSf https://astral.sh/uv/install.sh | sh \
    && ln -s /root/.local/bin/uv /usr/local/bin/uv

WORKDIR /app

COPY --from=builder /out/deer-go /app/deer-go
COPY biz /app/biz
COPY conf /app/conf
COPY docker/entrypoint.sh /app/entrypoint.sh

RUN chmod +x /app/entrypoint.sh /app/deer-go \
    && cp /app/conf/deer-go.yaml.docker /app/conf/deer-go.yaml \
    && cd /app/biz/mcps/python && uv sync --frozen || uv sync \
    && cd /app/biz/mcps/search && uv sync

EXPOSE 8000

ENTRYPOINT ["/app/entrypoint.sh"]
CMD ["-s"]
