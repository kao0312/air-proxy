# 04 — Endpoint: `/v1/messages` (Anthropic)

实现 Anthropic Messages API 透传。

---

## 暴露给客户端的接口

```
POST /v1/messages
POST /v1/messages/count_tokens
```

**协议:Anthropic Messages API 原样**。请求体/响应体格式 = `https://api.anthropic.com/v1/messages` 文档完全一致。

不解析、不转换、不重写。**只检查 model allowlist 然后透传**。

---

## 客户端用法(Anthropic SDK)

```python
from anthropic import Anthropic

client = Anthropic(
    base_url="http://your-air-proxy:8080",        # 不要带 /v1
    api_key="<grazie-jwt>",                       # 服务自己处理 cache,用户用 JWT
)
resp = client.messages.create(
    model="claude-opus-4-7",
    max_tokens=1024,
    messages=[{"role": "user", "content": "hi"}],
)
```

> Anthropic SDK 默认把 API key 放在 `x-api-key` header,这正好是 server 接受的格式之一。

如果客户端用 curl:

```bash
curl http://your-air-proxy:8080/v1/messages \
  -H 'Content-Type: application/json' \
  -H 'x-api-key: <grazie-jwt>' \
  -H 'anthropic-version: 2023-06-01' \
  -d '{
    "model": "claude-opus-4-7",
    "max_tokens": 1024,
    "messages": [{"role": "user", "content": "hi"}]
  }'
```

---

## 上游路径映射

| 本地 | 上游 |
|---|---|
| `POST /v1/messages` | `POST <upstream_host>/user/v5/llm/anthropic/v1/messages` |
| `POST /v1/messages/count_tokens` | `POST <upstream_host>/user/v5/llm/anthropic/v1/messages/count_tokens` |

---

## 处理流程

```
1. 收 POST /v1/messages 或 /v1/messages/count_tokens
2. 取 client_token 见 03-jwt-and-cache §2
3. 解 JSON,读 body["model"](必须存在,否则 400)
4. 校验 model in ANTHROPIC_ALLOWLIST,不在 → 400(见 10-error-handling.md "model_not_allowed")
5. resolve_latest_jwt(client_token) 见 03 §4
6. 转发 (字节级 body):
     URL:     <upstream_host>/user/v5/llm/anthropic/v1/messages[/count_tokens]
     Method:  POST
     Headers: Grazie-Authenticate-JWT: <latest_jwt>
              Grazie-Agent: ...
              User-Agent: ...
              Content-Type: application/json
              Accept: <client 的 Accept,通常是 text/event-stream 或 application/json>
     Body:    raw bytes (不要重新序列化!)
7. 回客户端:
     - 如果 body["stream"] 是 true → 透 SSE(见 09-streaming.md)
     - 否则 → 整个 body copy 回去
8. 错误处理见 10-error-handling.md
```

---

## ANTHROPIC_ALLOWLIST(硬编码常量)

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

代码组织上建议放在一个共享的 `models_registry`(见 [08-endpoint-models.md](08-endpoint-models.md))。

---

## Model 校验逻辑

```pseudo
parsed = json.parse(body)            # 注意:解析后请保留原 raw bytes 用于转发,或重新序列化
model = parsed.get("model")
IF model IS NONE:
    RETURN 400 anthropic_error("invalid_request_error", "missing model field")
IF model NOT IN ANTHROPIC_ALLOWLIST:
    RETURN 400 anthropic_error("invalid_request_error",
                                f"unsupported model {model}. Allowed: {list}")
```

> ⚠️ **不要**做"自动选模型"——如果用户用了 `claude-3-5-sonnet`(老 ID 不在列表),
> 直接拒绝,不要悄悄改成 `claude-sonnet-4-20250514`。透明性高于贴心。

---

## 重要细节

### 1. body 转发要用原始字节

```python
# ❌ 错:重新序列化会改字段顺序、丢失精度
body = await request.json()
upstream_body = json.dumps(body)

# ✅ 对:直接转发原始字节
raw = await request.body()
upstream_body = raw
# 在校验 model 前先 parse 一份,但转发的还是 raw
```

理由:Anthropic 协议中 `content` blocks 顺序、`tool_use` 的 `input` 字段、特殊数字精度等
经过 round-trip 可能改动。透传最稳。

### 2. 流式判断

请求体 `"stream": true` 时是 SSE。两种检测方式:

```pseudo
# 方式 A:看请求体 (推荐,不必依赖客户端 Accept)
is_stream = parsed.get("stream") IS true

# 方式 B:看 Accept header
is_stream = "text/event-stream" IN req.headers.get("accept", "")
```

server 通常不需要分支处理——上游会按请求体决定响应类型,
我们 unconditional 流式转发就行(见 09-streaming.md "全流式策略")。

### 3. anthropic-version header

Anthropic SDK 会发 `anthropic-version: 2023-06-01`。**透传**到上游(放在 upstream request headers)。
不需要 server 校验。

### 4. Tool use / vision / etc.

Anthropic 协议里的 `tools`、`tool_choice`、image content blocks、`thinking` 块等,server **完全透传**,
什么都不用做。上游会处理。

### 5. count_tokens

请求体不带 `max_tokens`,响应体是 `{"input_tokens": <int>}`。无流式。
逻辑跟 messages 一样,只是上游 URL 换。可以共享同一个 forwarder 实现,只参数化路径。

---

## 响应示例(透传)

非流式:

```http
HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "msg_0134oxByxmjxbbuwgBY1Bf1d",
  "type": "message",
  "role": "assistant",
  "model": "claude-sonnet-4-6",
  "content": [{"type": "text", "text": "Hello!"}],
  "stop_reason": "end_turn",
  "usage": {"input_tokens": 12, "output_tokens": 4, ...}
}
```

流式(SSE):

```
event: message_start
data: {"type":"message_start","message":{"id":"...","type":"message",...}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}

event: message_stop
data: {"type":"message_stop"}
```

server 全部按 chunk 透传,**绝对不要尝试解析**这些事件。

---

## 错误响应(透传 vendor 风格)

| 上游状态 | 响应体格式 |
|---|---|
| 400/422 | `{"type":"error","error":{"type":"invalid_request_error","message":"..."}}` |
| 401 | `{"type":"error","error":{"type":"authentication_error","message":"..."}}` |
| 429 | `{"type":"error","error":{"type":"rate_limit_error","message":"..."}}` |
| 5xx | `{"type":"error","error":{"type":"api_error","message":"..."}}` |

server 自己返回的 401(token 缺失/DEAD)也要用上面格式才符合 Anthropic SDK 的预期。
详见 [10-error-handling.md](10-error-handling.md)。

---

## 测试 checklist

- [ ] curl 调一次非流式,200 + 合理 JSON
- [ ] curl 调一次流式,SSE 流出
- [ ] 用未知 model `claude-foo`,400 + Anthropic 风格 error
- [ ] 用 GPT 模型 `gpt-5`,400(model 不在 ANTHROPIC_ALLOWLIST)
- [ ] 不带 token,401
- [ ] 带过期 JWT 但 cache 有 latest,200
- [ ] 上游故意挂(改成错 host),500/502 + 透传 error
- [ ] count_tokens 工作正常

---

## 接下来

- OpenAI: [05-endpoint-openai.md](05-endpoint-openai.md)
- Google: [06-endpoint-google.md](06-endpoint-google.md)
- xAI: [07-endpoint-xai.md](07-endpoint-xai.md)
- SSE 细节: [09-streaming.md](09-streaming.md)
