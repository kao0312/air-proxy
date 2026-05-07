# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this project is

Reverse proxy that wraps JetBrains' Grazie AI gateway as four vendor-native API surfaces (Anthropic, OpenAI, Google Vertex, xAI). A user's Grazie JWT becomes the API key; the server maintains a token cache that auto-refreshes JWTs in the background so the client's original key remains usable indefinitely.

Single-language Go implementation despite `docs/` claiming "language-agnostic". The docs were written before implementation and describe an aspirational config schema (`AIR_PROXY_*` env prefix, YAML config) — **the real implementation does not match**. Treat `docs/*.md` as protocol/contract spec, and the Go code in `src/` as the source of truth for runtime behavior.

## Build / run

```bash
go build -o air-proxy .          # build (entrypoint is main.go → src.Run)
go run .                          # run from source
go vet ./...                      # only static check; there are no tests
docker build -t air-proxy .       # multi-stage, CGO disabled (uses modernc/sqlite pure-Go)
```

There are no unit tests, no linter config, no Makefile. CI only builds and pushes a Docker image to GHCR (`.github/workflows/docker.yml`).

## Configuration (actual env vars, read in `src/config.go`)

A `.env` file in the working directory is loaded if present. Existing OS env wins.

| Var | Default | Notes |
|---|---|---|
| `PORT` | `8080` | |
| `LOG_LEVEL` | `info` | `debug`/`info`/`warn`/`error` |
| `UPSTREAM_HOST` | `https://api.app.prod.grazie.aws.intellij.net` | |
| `UPSTREAM_PROXY` | (unset) | `http://`, `https://`, `socks5://`, `socks5h://`. **Required from geo-blocked regions** — upstream returns 451 without one. |
| `GRAZIE_AGENT_JSON` | `{"name":"air","version":"261.474.25"}` | Sent as both `Grazie-Agent` and `User-Agent` to upstream. Don't change casually. |
| `REFRESH_INTERVAL_SECONDS` | `3600` | Background refresher tick |
| `REFRESH_THRESHOLD_SECONDS` | `86400` | Refresh JWTs within this window of expiry |
| `MAX_REFRESH_FAILURES` | `3` | Mark cache entry DEAD after N consecutive refresh failures |
| `MAX_REQUEST_BODY_MB` | `32` | |
| `STORE_ENABLED` | `true` | Set to `false` to disable SQLite persistence |

SQLite store lives at `data/tokens.db` (WAL mode, pure-Go modernc driver). Mounted as a volume in the Dockerfile. Persisted entries reload on startup so a restart doesn't lose refreshed JWTs.

## Architecture (read these files first when changing behavior)

- `main.go` is a one-liner. All real code is in `src/` (package `proxy`).
- `src/server.go` — startup ordering (`InitConfig` → `InitLogger` → `InitModels` → `NewStore` → `InitCache` → refresher → HTTP client → mux). Routes are wired in `route()`.
- `src/forward.go` — **the shared upstream transport.** Every handler validates the body and the `model` field, then calls `Forward(...)` with `{UpstreamPath, Vendor}`. All header munging, JWT resolution, streaming copy, and 401-handling lives here. If you need to change auth or response-header rules, do it once in this file rather than in the handlers.
- `src/cache.go` — `TokenCache` keyed by `sha256(client_token)`. Bootstrap is singleflighted per fingerprint via the `flights` map; new tokens are validated by issuer (`https://auth.jetbrains.ai`); already-expired tokens get one refresh attempt before being accepted. A 401 from upstream with our latest cached JWT marks the entry `DEAD` (the user must re-bootstrap).
- `src/refresher.go` — single goroutine, ticks every `REFRESH_INTERVAL_SECONDS`, plus one initial tick 15s after start. Refreshes any `LatestExp - now <= REFRESH_THRESHOLD_SECONDS` (entries get refreshed *before* they expire).
- `src/models.go` — single `MODELS` table is the registry; per-endpoint allowlists (`anthropicSet`, `chatSet`, `responsesSet`, `googleSet`, `xaiSet`) are derived from it at startup and also drive `GET /v1/models`. **Adding a new model = one line in this table.**
- `src/handler_*.go` — thin: method check, body read, JSON probe for `model`, allowlist check, `Forward(...)`. Google handler is the exception: model id comes from URL path (`/v1beta/models/{model}:{action}`), not body, and the upstream URL embeds literal `placeholder` for project/region.
- `src/errors.go` — vendor-styled error renderer (`WriteError`). Anthropic/OpenAI/Google each have a different JSON shape; xAI uses OpenAI shape. Always pick the constant matching the endpoint's vendor.
- `src/client.go` — singleton `http.Client`. SOCKS5 proxy path forces HTTP/1.1 (HTTP/2-over-SOCKS5 needs explicit ALPN dial that's not implemented). No client-level `Timeout` — SSE streams must stay open; per-request `r.Context()` controls deadlines.
- `src/jwt.go` — `parseJWTPayload` decodes only `iss` and `exp`. Signature is **not** verified locally; upstream Grazie verifies.

## Core invariant — do not break

The whole point of the proxy is that **request and response bodies are copied byte-for-byte to/from upstream.** Don't add JSON re-serialization in the request/response path, don't translate between vendor protocols, don't rewrite SSE events, and don't auto-route based on model. The only mutations allowed in the request path are:

1. Replace the user's bearer token with the latest cached JWT (set as `Grazie-Authenticate-JWT`).
2. Inject `Grazie-Agent` and `User-Agent`.
3. Rewrite the URL path to the upstream `/user/v5/llm/<vendor>/...` form.

Response side: only the headers in `allowedRespHeaders` (plus `anthropic-ratelimit-*` / `x-ratelimit-*`) are propagated; everything else (including `Set-Cookie`, `Grazie-*`, `Content-Length`) is dropped.

If you ever need to inspect a streaming response body, do it in a pass-through `io.TeeReader` wrapper — never buffer the whole body.

## JWT extraction precedence (in `extractToken`)

`Authorization: Bearer ...` → `x-api-key` → `Grazie-Authenticate-JWT` → `x-goog-api-key` → `?key=` query. First non-empty wins.

## Endpoint → upstream map

| Local | Upstream |
|---|---|
| `POST /v1/messages` | `/user/v5/llm/anthropic/v1/messages` |
| `POST /v1/messages/count_tokens` | `/user/v5/llm/anthropic/v1/messages/count_tokens` |
| `POST /v1/chat/completions` | `/user/v5/llm/openai/v1/chat/completions` |
| `POST /v1/responses` | `/user/v5/llm/openai/v1/responses` |
| `POST /v1beta/models/{model}:{generateContent\|streamGenerateContent}` | `/user/v5/llm/google/v1/vertex/v1/projects/placeholder/locations/placeholder/publishers/google/models/{model}:{action}` |
| `POST /xai/v1/responses` | `/user/v5/llm/xai/v1/responses` |
| `GET /v1/models` | (local; static, derived from `MODELS` table) |
| `GET /health` | (local; HEADs upstream `/`) |
