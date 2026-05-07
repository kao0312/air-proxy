# 05 — Endpoint: OpenAI (`/v1/chat/completions` + `/v1/responses`)

实现 OpenAI 两个 API 协议的透传。

---

## 暴露给客户端的接口

```
POST /v1/chat/completions      # OpenAI Chat Completions(老接口,主流模型)
POST /v1/responses              # OpenAI Responses API(新接口,GPT-5 / o-series / codex)
```

**协议:OpenAI 官方原样**。请求/响应结构 = `https://platform.openai.com/docs/api-reference` 文档完全一致。

不解析、不转换、不重写。

---

## 客户端用法

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://your-air-proxy:8080/v1",     # 注意带 /v1
    api_key="<grazie-jwt>",                       # JWT 当 api_key
)

# Chat Completions (传统)
resp = client.chat.completions.create(
    model="gpt-4.1",
    messages=[{"role": "user", "content": "hi"}],
)

# Responses API (新)
resp = client.responses.create(
    model="gpt-5",
    input="hi",
)
```

curl:

```bash
curl http://your-air-proxy:8080/v1/chat/completions \
  -H "Authorization: Bearer <grazie-jwt>" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4.1","messages":[{"role":"user","content":"hi"}]}'
```

---

## 上游路径映射

| 本地 | 上游 |
|---|---|
| `POST /v1/chat/completions` | `POST <upstream_host>/user/v5/llm/openai/v1/chat/completions` |
| `POST /v1/responses` | `POST <upstream_host>/user/v5/llm/openai/v1/responses` |

---

## OPENAI_CHAT_ALLOWLIST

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

# Date snapshots (also accepted)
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

---

## OPENAI_RESPONSES_ALLOWLIST

= `OPENAI_CHAT_ALLOWLIST` 的全部 **加上**:

```
gpt-5-codex
gpt-5.1-codex
gpt-5.1-codex-mini
gpt-5.1-codex-max
gpt-5.2-codex
gpt-5.3-codex
gpt-5.3-codex-spark-preview
```

---

## 处理流程(两个 endpoint 一致)

```
1. 收 POST /v1/chat/completions 或 /v1/responses
2. 取 client_token (03-jwt-and-cache §2)
3. 解 JSON,读 body["model"]
4. 校验 model 在对应 allowlist (chat → OPENAI_CHAT, responses → OPENAI_RESPONSES)
   不在 → 400 OpenAI 风格 error
5. resolve_latest_jwt(client_token)
6. 转发字节级 body 到上游,headers 同 03 §11
7. 流式/非流式同 04 §"流式判断"
```

---

## OpenAI 协议要点(server 不需要做,但要透传不出错)

### Chat Completions

- 请求关键字段:`model`、`messages`、`temperature`、`max_tokens`(老模型)、
  `max_completion_tokens`(GPT-5+)、`tools`、`tool_choice`、`stream`、`response_format`、
  `seed`、`logprobs`、`stop`、`n`、`top_p`、`frequency_penalty`、`presence_penalty`、`logit_bias`、`user`
- 响应关键字段:`id`、`object="chat.completion"`、`created`、`model`、
  `choices: [{message: {role,content,tool_calls},finish_reason,index}]`、`usage`、`system_fingerprint`

> GPT-5 系列要 `max_completion_tokens` 不是 `max_tokens`。客户端写错就上游 400。

### Responses

- 请求关键字段:`model`、`input`(string 或数组)、`instructions`、`tools`、`max_output_tokens`、
  `stream`、`text`、`reasoning`、`metadata`、`previous_response_id`、`tool_choice`
- 响应关键字段:`id`、`object="response"`、`status`、`model`、
  `output: [{type, content, ...}]`、`reasoning`、`usage`、`previous_response_id`
- 流式 SSE 事件:`response.created` / `response.output_text.delta` / `response.completed` /
  `response.failed` / `response.reasoning_summary_text.delta` 等

server 一律 byte-level 透传,不需要识别这些字段。

---

## Tool calling

Chat 用 `tools` + `tool_choice`,Responses 用同样字段但内嵌 server-side tools(web_search 等)。
**server 不要试图代理 / 改写 tool 定义**。原样转发。

---

## 错误响应(OpenAI 风格)

server 自己产生的错误体格式:

```json
{
  "error": {
    "message": "...",
    "type": "invalid_request_error" | "authentication_error" | "rate_limit_error" | "api_error",
    "param": "<可选>",
    "code": "<可选>"
  }
}
```

详见 [10-error-handling.md](10-error-handling.md)。

---

## 测试 checklist

- [ ] `gpt-4.1` chat 非流式
- [ ] `gpt-4.1` chat 流式(SSE,`data: [DONE]` 结尾)
- [ ] `gpt-5` 用 `max_completion_tokens` 走 chat,200
- [ ] `gpt-5` 用 `max_tokens` 走 chat,400(上游错)
- [ ] `gpt-5-codex` 走 responses,200
- [ ] `gpt-5-codex` 走 chat,400(model_not_allowed,因为 codex 不在 chat allowlist)
- [ ] `claude-opus-4-7` 走 chat,400(不在 OpenAI allowlist)
- [ ] tool_calling
- [ ] vision input(`messages[].content` 含 image_url)

---

## 接下来

- [06-endpoint-google.md](06-endpoint-google.md)
- [07-endpoint-xai.md](07-endpoint-xai.md)
- [09-streaming.md](09-streaming.md)
