# 02 — 上游 Grazie 协议(完整规格)

本文档把 server 需要调用的 Grazie 上游 API 全部列出来。
**所有信息来自对 JetBrains Air 261.474.25 的反编译,已在生产环境实测。**

后面所有 endpoint 文档(04~08)都基于这一篇的字段定义。

---

## 1. 上游主机

```
PROD:        https://api.app.prod.grazie.aws.intellij.net
PROD 别名:   https://api.jetbrains.ai
STAGING:     https://api.stgn.jetbrains.ai
```

> ⚠️ **地区屏蔽**:从中国大陆等地区直连这两个域名会返回 HTTP 451。
> 部署 server 时,**上游出口必须有海外能访问的网络通路**。
> 配置参考 [11-configuration.md](11-configuration.md) 的 `upstream_proxy`。

整个 server 应该把这个 host 当配置项。下面所有路径相对于此 host。

---

## 2. 通用请求头(所有 LLM 端点都要带)

| Header | 值 | 必需? |
|---|---|---|
| `Grazie-Authenticate-JWT` | server 从 cache 拿到的最新 Grazie JWT | ✅ 必需 |
| `Grazie-Agent` | `{"name":"air","version":"261.474.25"}`(JSON 字符串) | 建议带 |
| `User-Agent` | 同上 | 建议带 |
| `Content-Type` | `application/json` | ✅ |
| `Accept` | `text/event-stream`(仅当客户端要求 stream 时) | 视情况 |
| `Grazie-Trace-Id` | 任意 UUIDv4 | 可选,便于排错 |

**重要**:鉴权头是 `Grazie-Authenticate-JWT` 不是 `Authorization: Bearer`。
LLM 端点用 `Authorization: Bearer` 会返回 **401**。
但 `/auth/jwt/refresh` 和 `/auth/jetbrains-jwt/*` 这些 auth 端点用 `Authorization: Bearer` —— 见 [03-jwt-and-cache.md](03-jwt-and-cache.md)。

`Grazie-Agent` 和 `User-Agent` 实测可以省略不影响功能,
但建议固定带上避免上游有一天加严格校验。`name` / `version` 自定义无所谓。

---

## 3. LLM 端点(server 真正要透传的对象)

### 3.1 Anthropic Messages

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| 路径 | `/user/v5/llm/anthropic/v1/messages` |
| 协议 | **Anthropic 官方 Messages API**(原样) |
| 流式 | body 里 `"stream": true` 时 |

请求体 / 响应体格式:**完全等同 https://docs.claude.com/en/api/messages 文档** —— `messages`、`system`、`tools`、`tool_choice`、`max_tokens`、`temperature`、`stop_sequences`、`metadata`、`stream` 等字段全部支持,server 不需要解析,字节级转发即可。

允许的 `model` 字段值(server 必须做 allowlist 校验):

```
claude-sonnet-4-20250514
claude-opus-4-1-20250805
claude-sonnet-4-5-20250929
claude-haiku-4-5-20251001
claude-opus-4-5-20251101
claude-sonnet-4-6
claude-opus-4-6
claude-opus-4-7
```

> 模型 ID 列表的"权威源":server **不要**调上游拉,直接硬编码即可。如果服务端添加新模型,
> 我们更新这个列表,作为新版本发布。
>
> 拉法(运维偶尔自己用)是发一个无效 model 比如 `_query_`,server 会在 400 错误体里返回完整白名单。

### 3.2 Anthropic Count Tokens

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| 路径 | `/user/v5/llm/anthropic/v1/messages/count_tokens` |
| 协议 | Anthropic 官方 count_tokens |
| 流式 | 不流式 |

请求体格式同 messages 但不带 `max_tokens` 等生成参数,响应是 `{"input_tokens": N}`。
模型 allowlist 与 §3.1 相同。

### 3.3 OpenAI Chat Completions

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| 路径 | `/user/v5/llm/openai/v1/chat/completions` |
| 协议 | **OpenAI 官方 Chat Completions**(原样) |
| 流式 | body 里 `"stream": true` 时 |

允许的 model:

```
gpt-3.5-turbo
gpt-4
gpt-4-turbo
gpt-4o
gpt-4o-mini
gpt-4.1
gpt-4.1-mini
gpt-4.1-nano
o1
o3-mini
o3
o4-mini
gpt-5
gpt-5-mini
gpt-5-nano
gpt-5.1
gpt-5.2
gpt-5.2-pro
gpt-5.4
gpt-5.4-pro
gpt-5.4-mini
gpt-5.4-nano
gpt-5.5
gpt-5.5-pro

# 同名 + 日期 snapshot 也接受:
gpt-3.5-turbo-0125
gpt-4-0613
gpt-4-turbo-2024-04-09
gpt-4o-2024-11-20
gpt-4o-mini-2024-07-18
o1-2024-12-17
o3-mini-2025-01-31
o3-2025-04-16
o4-mini-2025-04-16
gpt-4.1-2025-04-14
gpt-4.1-mini-2025-04-14
gpt-4.1-nano-2025-04-14
gpt-5-2025-08-07
gpt-5-mini-2025-08-07
gpt-5-nano-2025-08-07
gpt-5.1-2025-11-13
gpt-5.2-2025-12-11
gpt-5.4-2026-03-05
gpt-5.4-mini-2026-03-17
gpt-5.4-nano-2026-03-17
gpt-5.5-2026-04-23
```

> ⚠️ GPT-5 系列在请求体里**必须用 `max_completion_tokens`** 不是 `max_tokens`。这是上游 OpenAI 的要求,
> server 不做改写,直接透传——客户端发错就上游 400。这是 OpenAI 协议的标准行为。

### 3.4 OpenAI Responses

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| 路径 | `/user/v5/llm/openai/v1/responses` |
| 协议 | **OpenAI 官方 Responses API**(原样) |
| 流式 | body 里 `"stream": true` 时 |

允许的 model = §3.3 的全集 **加上** codex 系列:

```
gpt-5-codex
gpt-5.1-codex
gpt-5.1-codex-mini
gpt-5.1-codex-max
gpt-5.2-codex
gpt-5.3-codex
gpt-5.3-codex-spark-preview

# 加上 §3.3 所有 GPT-* 模型(也都接受)
```

注:GPT-3.5/o-mini 等老模型在 Responses 里也接受,只是 codex 是 Responses 独有。

### 3.5 Google Gemini (Vertex AI)

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| 路径(generate) | `/user/v5/llm/google/v1/vertex/v1/projects/{project}/locations/{region}/publishers/google/models/{model}:generateContent` |
| 路径(stream) | `/user/v5/llm/google/v1/vertex/v1/projects/{project}/locations/{region}/publishers/google/models/{model}:streamGenerateContent` |
| 协议 | **Google Vertex AI generateContent**(原样) |

`{project}` 和 `{region}` 可以填**任意非空字符串**——上游会忽略实际值用 Grazie 自己的。
建议 server 直接固定填 `placeholder` 之类。

允许的 `{model}`:

```
gemini-2.0-flash-001
gemini-2.0-flash-lite-001
gemini-2.5-pro
gemini-2.5-flash
gemini-2.5-flash-lite
gemini-3-flash-preview
gemini-3.1-pro-preview
gemini-3.1-flash-lite-preview
gemini-flash-early-exp
```

> 我们 server 暴露给客户端的路径是 `/v1beta/models/{model}:generateContent`(Google Generative AI SDK 习惯路径),
> 内部映射到上面的 Vertex 路径。详见 [06-endpoint-google.md](06-endpoint-google.md)。

### 3.6 xAI Responses

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| 路径 | `/user/v5/llm/xai/v1/responses` |
| 协议 | **xAI Responses**(OpenAI Responses 兼容) |
| 流式 | body 里 `"stream": true` 时 |

允许的 model:

```
grok-4-0709
grok-4-fast-reasoning
grok-code-fast-1-0825
grok-4-1-fast-reasoning
grok-4-1-fast-non-reasoning
grok-4.3
```

---

## 4. Auth / 维护端点(server 内部用)

下面这些**不向客户端暴露**,server 自己用来管 token cache。

### 4.1 Refresh JWT(最常用)

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| URL | `<host>/auth/jwt/refresh` |
| 鉴权 | **不需要** Authorization 头(token 在 body 里) |
| 请求体 | `{"token": "<old_grazie_jwt>"}` |
| 响应体 | `{"token": "<new_grazie_jwt>"}`(200) |

**重要 TTL 行为**:
- 第一次签发的 JWT:24h 过期
- refresh 后的 JWT:**14 天**过期 ← 稳态
- 因此后台 worker 只要每隔 ≤14 天 refresh 一次就能让 JWT 永远有效

如果 token 已过期或被吊销:返回 401/403。这种情况见 [03-jwt-and-cache.md](03-jwt-and-cache.md) 的"失效处理"。

### 4.2 Verify JWT (可选)

| 项目 | 值 |
|---|---|
| 方法 | `POST` |
| URL | `<host>/auth/jwt/verify` |
| 鉴权 | header `Authorization: Bearer <jwt>` 或 body `{"token": ...}` |
| 用途 | 校验 JWT 有效性、查 server 端 timestamp |

不强制使用——直接试调一次 LLM 端点也能得到同样信息。

### 4.3 Grazie 用户管理(server 通常不主动调,只在 bootstrap 工具里)

这些用户已经在 [13-jwt-bootstrap.md](13-jwt-bootstrap.md) 里跑过一次,server 运行时用不到。
列在这里只是规格完整。

| 路径 | 用途 |
|---|---|
| `POST /auth/jetbrains-jwt/register` | 注册新用户(用 JBA id_token 鉴权) |
| `GET /auth/jetbrains-jwt/user-info` | 查用户状态 |
| `POST /auth/jetbrains-jwt/license/obtain/grazie-lite` | 拿免费 Grazie Lite license |
| `POST /auth/jetbrains-jwt/provide-access/license/v2` | license + JBA id_token → Grazie JWT |

---

## 5. Quota 查询(可选暴露给客户端)

| 项目 | 值 |
|---|---|
| 方法 | `GET` |
| URL | `<host>/user/v5/llm/credits/v1` |
| 鉴权 | `Grazie-Authenticate-JWT` |
| 响应 | JSON,包含当月剩余 credits |

server 可以选择暴露成 `GET /v1/credits` 让客户端查自己额度。**可选实现**。

---

## 6. 错误响应格式(上游)

上游错误体的 schema 因端点而异:

- LLM 端点(透传 vendor 错误):返回 vendor 的 error 体
  - Anthropic: `{"type":"error","error":{"type":"...","message":"..."}}`
  - OpenAI: `{"error":{"message":"...","type":"...","param":...,"code":...}}`
  - Google: `{"error":{"code":N,"message":"...","status":"..."}}`
- Grazie 自家 auth/refresh 端点:plain text 或简单 JSON,通常 4xx 直接看 body 字符串

server 处理策略:**整体透传**。详见 [10-error-handling.md](10-error-handling.md)。

---

## 7. SSE 流式响应

每个 vendor 的 SSE 事件格式不同,但都是标准 `text/event-stream`:

- Anthropic: `event: message_start\ndata: {...}\n\n` 等等(`message_start`/`content_block_start`/`content_block_delta`/`content_block_stop`/`message_delta`/`message_stop`)
- OpenAI Chat: `data: {...}\n\n` ... `data: [DONE]\n\n`
- OpenAI Responses: `event: response.created\ndata: {...}\n\n` 等
- Google: 一连串 JSON 对象,服务器端按 `;` 或换行分隔(具体见 06)
- xAI: 同 OpenAI Responses

server 不需要解析,**纯 byte stream**透传即可。每收到一个 chunk 立刻 flush。
更多细节见 [09-streaming.md](09-streaming.md)。

---

## 8. 重要边界条件

| 情况 | 表现 | server 处理 |
|---|---|---|
| 上游 451 Unavailable | 部署区域被墙 | 让运维知道——日志告警,不要 retry |
| 上游 429 Too Many Requests | quota 超 | 透传给客户端 |
| 上游 401 Unauthorized | JWT 过期或被吊销 | 见 [03-jwt-and-cache.md](03-jwt-and-cache.md) 的失效处理 |
| 上游 5xx | 上游故障 | 透传,加 retry-after 让客户端退避 |
| Grazie 路径返回 404 | 配错 URL 或 vendor 路径变了 | 检查路径表,fail-fast |

---

## 接下来

- 怎么管 JWT、怎么 cache、怎么 refresh: [03-jwt-and-cache.md](03-jwt-and-cache.md)
- 第一个 endpoint 实现: [04-endpoint-anthropic.md](04-endpoint-anthropic.md)
