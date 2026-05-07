# 01 — 整体架构

## 一句话

`air-proxy` 是一个 HTTP 反向代理:把上游 Grazie API 包装成各 vendor 官方协议端点,**协议体本身不转换、不重写**,只在外层统一鉴权和续期。

## 数据流

```
                  ┌────────────────────────────────────────────────┐
   用户 (SDK)     │  air-proxy                                     │   Grazie 上游
                  │                                                │
  Anthropic SDK ──┼─POST /v1/messages          ╲                  ╱──POST /user/v5/llm/anthropic/v1/messages
                  │                              ╲              ╱
   OpenAI SDK  ──┼─POST /v1/chat/completions    ╲   ┌────────┐  ╱──POST /user/v5/llm/openai/v1/chat/completions
                  │                                ╲ │ TOKEN  │ ╱
   OpenAI SDK  ──┼─POST /v1/responses             ──┤ CACHE  ├──POST /user/v5/llm/openai/v1/responses
                  │                                ╱ │        │ ╲
   Google SDK  ──┼─POST /v1beta/models/X:gen…    ╱   └────────┘  ╲──POST /user/v5/llm/google/v1/vertex/...
                  │                              ╱              ╲
   xAI SDK     ──┼─POST /xai/v1/responses      ╱                  ╲──POST /user/v5/llm/xai/v1/responses
                  │                                                │
                  │  (request/response body 字节级不动)            │
                  └────────────────────────────────────────────────┘
```

## 核心原则(不要破坏)

1. **vendor 协议字节级透传** —— 请求体什么样就什么样发到上游,响应体什么样就什么样发回客户端。
   不解析 model 路由、不改 prompt、不合并/分裂 message、不做 vendor 之间的协议翻译。
2. **每个本地端点对应 1 个上游端点** —— 1:1 映射,不做"智能分发"。
3. **每个端点只接受自己 vendor 的模型** —— Claude 模型只能进 `/v1/messages`,GPT 模型只能进 `/v1/chat/completions` 或 `/v1/responses`。
   不在 server 这一层做"看 model 决定路由"的逻辑(除了拒绝 model 不在 allowlist 时返回错误,见 [10-error-handling.md](10-error-handling.md))。
4. **JWT 是唯一的 API key** —— 用户带的 JWT 既是身份证又是 quota 计费 id。
5. **server 只在 header 层动手** —— 把用户传的 token 替换成 cache 里 refresh 过的最新 JWT,然后注入 `Grazie-Agent` / `User-Agent`,其它 header 透传。

## 组件

| 组件 | 职责 | 详见 |
|---|---|---|
| **HTTP server** | 监听本地端口,把请求路由到对应 forwarder | [04-08](.) |
| **Forwarder** (每个 endpoint 一个) | 校验 model 在 allowlist、改写 URL、改写鉴权头、转发到 Grazie、流式转发响应 | [04-08](.) |
| **Token cache** | 维护 `用户 JWT → 最新可用 JWT` 映射,后台 worker 续期 | [03-jwt-and-cache.md](03-jwt-and-cache.md) |
| **Refresh worker** | 后台协程,每隔 N 分钟扫一遍 cache,临近过期的 JWT 调 `/auth/jwt/refresh` 续期 | [03-jwt-and-cache.md](03-jwt-and-cache.md) |
| **Models registry** | 硬编码的模型清单,服务于 `GET /v1/models` 和 model allowlist 校验 | [08-endpoint-models.md](08-endpoint-models.md) |
| **Upstream HTTP client** | 一个共享的 keep-alive 客户端,带可选代理 | [11-configuration.md](11-configuration.md) |

## 一个请求的生命周期

以 `POST /v1/messages` 为例:

```
1. 客户端 ─→ POST /v1/messages
              Authorization: Bearer <client_jwt>
              Content-Type: application/json
              { "model": "claude-opus-4-7", "messages": [...] }

2. air-proxy:
   a. 从 Authorization / x-api-key / Grazie-Authenticate-JWT 任一头部解出 client_jwt
   b. 解 JSON,读 "model" 字段
   c. 在 Anthropic allowlist 里找 model,找不到 → 400 (见 10-error-handling.md)
   d. 拿 client_jwt 去 token cache 查最新 JWT
        - hit: 用 cache 里的 latest_jwt
        - miss: 把 client_jwt 当 latest_jwt 直接用,同时异步加入 cache 启动后台 refresh
   e. 构造上游请求:
        URL:     https://api.app.prod.grazie.aws.intellij.net/user/v5/llm/anthropic/v1/messages
        Header:  Grazie-Authenticate-JWT: <latest_jwt>
                 Grazie-Agent: {"name":"air","version":"261.474.25"}
                 User-Agent:   {"name":"air","version":"261.474.25"}
                 Content-Type: application/json
        Body:    原样 (字节级 copy)
   f. 上游响应:
        - 非 200:把响应体和状态码原样回给客户端 (see 10)
        - 200 非流式:整个 body copy 回去
        - 200 SSE:按 chunk 透传,每个 chunk 立刻 flush

3. 客户端 ←─ 200 OK
              Content-Type: application/json
              { "id":"msg_...", "type":"message", "content":[...], ... }
```

## 不在 server 里做的事

| 不做 | 因为 |
|---|---|
| 解析 SSE 事件流的语义 | 上游已经按 vendor 协议格式发出来了,直接 byte copy 即可 |
| 把 Anthropic 协议转成 OpenAI 协议 | 用户用 vendor SDK 自己挑 |
| 自动 fallback 模型 | 上游 quota 满 → 客户端自己处理 |
| 把 system prompt 注入到请求 | 透传 |
| 多用户 quota 节流 | 上游统一计费,这层不参与 |
| 持久化用户对话 | 透传无状态 |

## 关于"OpenAI 兼容性"

一些工具(LiteLLM、OneAPI)期望 server 用 OpenAI 协议代理所有 vendor。我们**不这么干**。
原因是 vendor 协议各有特性(Anthropic 的 `tool_use` blocks、Google 的 `parts` 数组、OpenAI Responses 的
`reasoning` 块),硬翻译总会丢信息。因此每个 endpoint 保持 vendor 原生格式。

如果用户需要"统一 OpenAI 协议",在 air-proxy 之前再串一层 LiteLLM 即可。

## 文件树建议

```
air-proxy/
├── docs/                  ← 你正在读的这个
├── README.md
├── src/                   (实现自由,仅做参考)
│   ├── server.{py,go,...}      入口、路由表
│   ├── forwarders/             每个 endpoint 一个文件
│   │   ├── anthropic.{...}
│   │   ├── openai_chat.{...}
│   │   ├── openai_responses.{...}
│   │   ├── google.{...}
│   │   └── xai.{...}
│   ├── token_cache.{...}       cache + 后台 refresh worker
│   ├── upstream_client.{...}   带代理的 httpx/reqwest/...
│   ├── models_registry.{...}   硬编码 allowlist
│   └── errors.{...}            统一错误响应
├── config.example.yaml
└── tests/
```

## 接下来

- 上游协议细节: [02-upstream-grazie.md](02-upstream-grazie.md)
- JWT cache 怎么实现: [03-jwt-and-cache.md](03-jwt-and-cache.md)
- 第一个端点(Anthropic): [04-endpoint-anthropic.md](04-endpoint-anthropic.md)
