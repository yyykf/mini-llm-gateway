# mini-llm-gateway

[![Release](https://img.shields.io/github/v/release/yyykf/mini-llm-gateway?sort=semver)](https://github.com/yyykf/mini-llm-gateway/releases/latest)
[![CI](https://github.com/yyykf/mini-llm-gateway/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/yyykf/mini-llm-gateway/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/yyykf/mini-llm-gateway.svg)](https://pkg.go.dev/github.com/yyykf/mini-llm-gateway)
[![Go Report Card](https://goreportcard.com/badge/github.com/yyykf/mini-llm-gateway)](https://goreportcard.com/report/github.com/yyykf/mini-llm-gateway)
[![Go](https://img.shields.io/badge/go-1.26.2-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](./LICENSE)
[![OpenAI Compatible](https://img.shields.io/badge/API-OpenAI%20compatible-412991?logo=openai&logoColor=white)](#api-examples)

<p align="center">
  <img src="./docs/assets/mini-llm-gateway-banner.png" alt="mini-llm-gateway architecture banner" width="100%">
</p>

A minimal, OpenAI-compatible LLM gateway in Go. Phase 1 fronts **Azure OpenAI** (chat / embeddings) and **Jina** (rerank) behind a single Bearer-authenticated entry point, with model aliasing, sticky sessions, weighted routing, automatic failover, and Prometheus observability.

> Standard-library-first. No `gin`, no `cobra`, no surprises.

[简体中文](./README.zh-CN.md) · English

---

## Highlights

- **OpenAI-compatible HTTP surface** — `POST /v1/chat/completions`, `POST /v1/embeddings`, and a Jina-first `POST /v1/rerank`. Clients keep using the OpenAI SDK or plain `curl`.
- **Model aliasing** — Apps call `gpt-4o`; the gateway resolves it to one of N concrete Azure deployments. No upstream resource names leak to callers.
- **Resilient routing** — Weighted round-robin selection, automatic failover on `429` / `5xx` / timeout, per-deployment cooldown, and request-level retry across alternative deployments.
- **Sticky sessions (chat only)** — `X-Session-ID` header pins a conversation to one deployment for the session TTL; optional fallback to a body hash when no header is provided.
- **SSE passthrough** — Streaming chat responses are forwarded byte-for-byte, flushed immediately, with `X-Accel-Buffering: no` so proxies don't buffer them.
- **Per-key auth with model ACL** — Each gateway key carries an `allow_models` whitelist; access is checked before any upstream call.
- **First-class observability** — Structured `log/slog` output, `X-Request-ID` propagation, and a Prometheus `/metrics` endpoint (request counts, latencies, token usage, retries, active sessions).
- **Graceful lifecycle** — `SIGINT` / `SIGTERM` trigger a configurable shutdown timeout; background session cleanup keeps gauges honest.

## Status

Phase 1 MVP. The following are intentionally **out of scope** right now: `Responses API`, Anthropic native ingress, datastore-backed quotas / billing / budgets, admin UI. See [`CLAUDE.md`](./CLAUDE.md) for the full scoping notes.

## Architecture at a glance

```
┌─────────┐   Bearer key       ┌────────────────────────────────────────┐
│ Client  │ ─────────────────▶ │  ingress (oai, cohere)                 │
└─────────┘   X-Session-ID     │   • content-type / body-size guard     │
                               │   • OpenAI / Jina request parsing      │
                               └─────────────┬──────────────────────────┘
                                             │
                              ┌──────────────▼──────────────┐
                              │ auth → catalog → routing    │
                              │   • key & model ACL         │
                              │   • alias → deployments     │
                              │   • weighted RR + cooldown  │
                              │   • sticky session lookup   │
                              └──────────────┬──────────────┘
                                             │
                              ┌──────────────▼──────────────┐
                              │ provider adapters           │
                              │   azureopenai · jina        │
                              └──────────────┬──────────────┘
                                             │
                       ┌─────────────────────┼─────────────────────┐
                       ▼                                           ▼
              Azure OpenAI                                       Jina
              /openai/v1/...                              /v1/rerank
```

Internal package layout (`internal/`): `app`, `auth`, `catalog`, `config`, `ingress/{oai,cohere}`, `observe`, `provider/{azureopenai,jina}`, `routing`, `session`, `shared/httpx`.

## Requirements

- **Go 1.26.2** (project pins `go 1.26` in `go.mod`; `gvm use go1.26.2` recommended)
- Upstream credentials: at least one Azure OpenAI deployment for chat / embeddings, and a Jina API key for rerank
- A gateway key value of your choice (any opaque string) for client auth

## Quickstart

```bash
# 1. clone
git clone git@github.com:yyykf/mini-llm-gateway.git
cd mini-llm-gateway

# 2. select the Go toolchain (optional but recommended)
source "$HOME/.gvm/scripts/gvm" && gvm use go1.26.2

# 3. copy the example config and edit it (or rely on env vars)
cp configs/config.example.yaml configs/config.yaml

# 4. export the secrets referenced via ${...} in the config
export GW_KEY_APP_A="sk-local-dev-key"
export AZURE_OPENAI_KEY_EASTUS="..."
export AZURE_OPENAI_KEY_WESTUS="..."
export JINA_API_KEY="..."

# 5. run
make run                        # or: go run ./cmd/gateway --config configs/config.yaml
```

The server listens on `:8080` by default. A successful boot logs `网关已启动 addr=...`.

## API examples

All endpoints expect `Authorization: Bearer <gateway-key>` and a JSON body.

### Chat completions (streaming or not)

```bash
curl -N http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer $GW_KEY_APP_A" \
  -H "Content-Type: application/json" \
  -H "X-Session-ID: user-42" \
  -d '{
    "model": "gpt-4o",
    "stream": true,
    "messages": [{"role": "user", "content": "Hello!"}]
  }'
```

`X-Session-ID` pins the conversation to whichever deployment is chosen first; subsequent requests with the same ID land on the same deployment until its TTL expires or it enters cooldown.

### Embeddings

```bash
curl http://localhost:8080/v1/embeddings \
  -H "Authorization: Bearer $GW_KEY_APP_A" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "text-embedding-ada-002",
    "input": ["hello world", "second sentence"]
  }'
```

### Rerank (Jina-first, Cohere-shaped)

```bash
curl http://localhost:8080/v1/rerank \
  -H "Authorization: Bearer $GW_KEY_APP_A" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "jina-reranker-v2",
    "query": "what is observability?",
    "documents": ["logs are events", "metrics are aggregations", "cats are great"],
    "top_n": 2
  }'
```

### Health and metrics

```bash
curl http://localhost:8080/healthz       # → {"status":"ok"}
curl http://localhost:8080/metrics       # Prometheus exposition format
```

## Configuration

`configs/config.example.yaml` is the source of truth and is annotated. The minimum surface looks like this:

```yaml
server:
  listen: ":8080"
  read_timeout: 30s
  write_timeout: 300s
  shutdown_timeout: 10s

auth:
  keys:
    - id: app-a
      value: "${GW_KEY_APP_A}"
      allow_models: ["gpt-4o", "text-embedding-ada-002", "jina-reranker-v2"]

models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions"]
    allowed_deployments: ["azure-eastus-gpt4o", "azure-westus-gpt4o"]
    routing:
      strategy: weighted_round_robin
      sticky_header: "X-Session-ID"
      fallback_to_body_hash: true
      session_ttl: 30m

deployments:
  - id: azure-eastus-gpt4o
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"        # Azure deployment name
    api_key: "${AZURE_OPENAI_KEY_EASTUS}"
    weight: 3
    capabilities: ["chat_completions", "streaming"]
    cooldown: 60s
    max_fails: 5
    timeout: 120s

retry:
  max_attempts: 3
  retry_statuses: [429, 500, 502, 503, 504]

observability:
  metrics_enabled: true
  metrics_path: /metrics
  request_id_header: X-Request-ID

body:
  max_size: 10MB
```

Key concepts:

| Term              | Meaning                                                              |
| ----------------- | -------------------------------------------------------------------- |
| `ModelAlias`      | Stable, public name clients send in the `model` field                |
| `Deployment`      | Concrete upstream target (e.g. one Azure deployment in one region)   |
| `Provider`        | The upstream protocol family (`azure_openai`, `jina`)                |
| `EndpointFamily`  | The ingress contract: `chat_completions`, `embeddings`, `rerank`     |
| `Capabilities`    | What a deployment supports (`chat_completions`, `streaming`, ...)    |

Environment variables referenced as `${VAR}` are expanded at load time from the real process environment. `.env` is not auto-loaded; use `source .env.local` if you want one.

## Development

```bash
make run     # go run ./cmd/gateway
make test    # go test ./...
make vet     # go vet ./...
make lint    # golangci-lint run
make build   # → bin/gateway
```

Unit and integration tests cover: auth success / failure, model ACL, alias → deployment routing, sticky session behavior, 429-triggered cooldown and retry, and SSE passthrough. Run `go test ./...` before opening a PR.

## Roadmap

Phase 2+ candidates (not committed, ordered loosely):

- OpenAI `Responses API` ingress
- Anthropic provider, with both OpenAI-compatible and native `messages` ingress
- Persistent quotas, budgets, and per-key usage accounting
- Admin surface for key / model / deployment management
- Richer load-shedding (per-deployment concurrency caps, circuit breaker)

## License

Released under the [MIT License](./LICENSE) © 2026 KaiFan Yu.

## Acknowledgements

Built on the Go standard library, [`prometheus/client_golang`](https://github.com/prometheus/client_golang), and [`gopkg.in/yaml.v3`](https://gopkg.in/yaml.v3). Inspired by the surface area of [LiteLLM](https://github.com/BerriAI/litellm) and [Portkey](https://github.com/Portkey-AI/gateway), trimmed to the smallest useful core.
