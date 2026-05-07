# 10 — 错误处理

server 自己产生的错误必须用**对应 endpoint 的 vendor 风格 schema**,这样 SDK 才能正常解析。

---

## 1. 透传 vs 自产

| 场景 | server 怎么做 |
|---|---|
| 上游返回 4xx/5xx | **透传**:状态码 + body 原样回客户端,不要改 |
| server 自己挡下来的(没 token / model 不在 allowlist / token DEAD) | **自产**:用 vendor 风格 schema 构造 error,带正确状态码 |

---

## 2. 各 endpoint 的错误 schema(server 自产时用)

每个 endpoint 文件里 import 一个 helper,根据当前 endpoint 选 schema。

### Anthropic 风格(`/v1/messages`, `/v1/messages/count_tokens`)

```json
{
  "type": "error",
  "error": {
    "type": "invalid_request_error" | "authentication_error" | "permission_error"
          | "not_found_error" | "request_too_large" | "rate_limit_error"
          | "api_error" | "overloaded_error",
    "message": "<人类可读>"
  }
}
```

### OpenAI 风格(`/v1/chat/completions`, `/v1/responses`, `/xai/v1/responses`)

```json
{
  "error": {
    "message": "<人类可读>",
    "type": "invalid_request_error" | "authentication_error" | "permission_error"
          | "not_found_error" | "rate_limit_error" | "api_error" | "internal_error",
    "param": "<可选,字段名>",
    "code": "<可选,机器可读 code>"
  }
}
```

### Google 风格(`/v1beta/models/{model}:...`)

```json
{
  "error": {
    "code": <int,与 HTTP 状态码相同>,
    "message": "<人类可读>",
    "status": "INVALID_ARGUMENT" | "UNAUTHENTICATED" | "PERMISSION_DENIED"
            | "NOT_FOUND" | "RESOURCE_EXHAUSTED" | "FAILED_PRECONDITION"
            | "INTERNAL" | "UNAVAILABLE" | "DEADLINE_EXCEEDED"
  }
}
```

### `GET /v1/models` & `/health`

OpenAI 风格(因为是 OpenAI 兼容路径)。

---

## 3. server 自产错误的具体场景

### 3.1 缺 token

```
HTTP 401 Unauthorized
Content-Type: application/json

(Anthropic) {"type":"error","error":{"type":"authentication_error","message":"Missing API key. Provide it in 'Authorization: Bearer <jwt>', 'x-api-key', or 'Grazie-Authenticate-JWT' header."}}
(OpenAI)    {"error":{"message":"Missing API key. Provide it in 'Authorization: Bearer <jwt>'.","type":"authentication_error","code":"missing_api_key"}}
(Google)    {"error":{"code":401,"message":"API key missing","status":"UNAUTHENTICATED"}}
```

### 3.2 token 已被标记 DEAD

```
HTTP 401 Unauthorized

(Anthropic) {"type":"error","error":{"type":"authentication_error","message":"Token has been revoked or expired beyond recovery. Re-issue a new JWT via the bootstrap tool."}}
(OpenAI)    {"error":{"message":"Token has been revoked or expired beyond recovery.","type":"authentication_error","code":"token_revoked"}}
```

### 3.3 model 不在 allowlist(其它 vendor 模型送错 endpoint,或拼错)

```
HTTP 400 Bad Request

(Anthropic) {"type":"error","error":{"type":"invalid_request_error","message":"Unsupported model 'gpt-5'. Allowed models: claude-sonnet-4-20250514, ..., claude-opus-4-7. Use a Claude model on /v1/messages."}}
(OpenAI)    {"error":{"message":"Unsupported model 'claude-opus-4-7'. Use a GPT model on /v1/chat/completions or send to /v1/messages instead.","type":"invalid_request_error","param":"model","code":"model_not_found"}}
(Google)    {"error":{"code":400,"message":"Unsupported model 'gemini-foo'","status":"INVALID_ARGUMENT"}}
```

### 3.4 缺 model 字段(对 Anthropic / OpenAI / xAI;Google 不会发生因为 model 在 URL)

```
HTTP 400 Bad Request

(OpenAI) {"error":{"message":"Missing required parameter 'model'.","type":"invalid_request_error","param":"model","code":"missing_required_parameter"}}
```

### 3.5 body 不是合法 JSON

```
HTTP 400 Bad Request

(对应 schema) "Invalid JSON body."
```

### 3.6 上游连接失败 / DNS / 5xx

如果是 server 没法到达上游(DNS、connection refused),返回 502:

```
HTTP 502 Bad Gateway
(对应 schema) "Upstream connection failed: <reason>"
```

如果上游返回 5xx,**透传**(不要包一层),让客户端看到原始错误。

### 3.7 上游 451(地区屏蔽)

服务端被部署到了被墙的网络 → 透传 451 + 自产消息提示运维:

```
HTTP 451 Unavailable For Legal Reasons
(对应 schema) "Upstream Grazie endpoint is geo-blocked from this server. Configure upstream_proxy."
```

### 3.8 上游 429(quota 超)

透传 429,加 `retry-after` 头(如果上游有的话)。

```
HTTP 429
(透传上游 body)
```

---

## 4. 透传错误的实现

```pseudo
upstream_resp = upstream_client.send(...)
IF upstream_resp.status >= 400:
    response.status = upstream_resp.status
    FOR h IN ALLOWED_RESPONSE_HEADERS:
        IF h IN upstream_resp.headers:
            response.headers[h] = upstream_resp.headers[h]
    response.write(upstream_resp.body)        # 字节级透传,不解析
    RETURN
```

不要 try/except 把上游错误重新包装——客户端 SDK 期望看到 vendor 原生错误格式。

---

## 5. 重试策略(可选)

server 内部对**幂等**调用(只有 GET / 上游 5xx 网络错误)做有限重试:

```
重试条件:
  - 上游 connection error / read timeout (而不是 HTTP 错)
  - 上游返回 502/503/504 但没流式输出(看 Content-Length 或还没 first byte)
  - 上游返回 429 with Retry-After

不重试:
  - 已经开始流式输出(避免双消息)
  - 上游返回 4xx 业务错误(透传给客户端,自己重试也不会过)
  - POST 流式请求(消息不幂等,重试可能产生双副本)
```

简单实现:**不重试**,把所有错误都透传给客户端,客户端自己判断要不要重试。
这是默认推荐的做法。

---

## 6. 日志规范

每个错误打一行结构化日志:

```
{
  "ts": "2026-05-07T18:00:00Z",
  "level": "error",
  "endpoint": "/v1/messages",
  "client_token_fp": "a1b2c3d4",       # sha256 前 8 字节
  "model": "claude-opus-4-7",
  "upstream_status": 429,
  "upstream_message": "...",
  "duration_ms": 3120
}
```

**绝对不要打 client_token 全文**。

---

## 7. error helper 伪代码

```pseudo
ENUM ErrorVendor: ANTHROPIC, OPENAI, GOOGLE

FUNCTION make_error(vendor, http_status, error_type, message, *, param=None, code=None):
    IF vendor == ANTHROPIC:
        RETURN (http_status, {"type":"error","error":{"type":error_type,"message":message}})
    IF vendor == OPENAI:
        body = {"error":{"message":message, "type":error_type}}
        IF param: body["error"]["param"] = param
        IF code:  body["error"]["code"]  = code
        RETURN (http_status, body)
    IF vendor == GOOGLE:
        google_status = HTTP_TO_GOOGLE_STATUS[http_status]
        RETURN (http_status, {"error":{"code":http_status,"message":message,"status":google_status}})

CONST HTTP_TO_GOOGLE_STATUS = {
    400: "INVALID_ARGUMENT",
    401: "UNAUTHENTICATED",
    403: "PERMISSION_DENIED",
    404: "NOT_FOUND",
    429: "RESOURCE_EXHAUSTED",
    500: "INTERNAL",
    502: "INTERNAL",
    503: "UNAVAILABLE",
    504: "DEADLINE_EXCEEDED",
    451: "PERMISSION_DENIED",
}
```

每个 endpoint handler 拿到自己的 vendor enum 调 `make_error(...)`。

---

## 8. 测试 checklist

- [ ] 不带 token → 401 + 对应 schema
- [ ] 假 token (iss 不对) → 401 → 标记 DEAD → 再次请求 401
- [ ] 各 endpoint 用错 vendor 的模型 → 400 + 对应 vendor schema
- [ ] body 不是 JSON → 400 + schema
- [ ] 上游 451 → 透传 451 + 提示
- [ ] 上游 429 → 透传 429 + retry-after
- [ ] 上游 connection refused → 502 + 不重试 / 重试
- [ ] 流式响应中途上游断 → 客户端看到不完整流(server 关连接,不要伪造结尾事件)

---

## 接下来

- [11-configuration.md](11-configuration.md)
- [12-deployment.md](12-deployment.md)
